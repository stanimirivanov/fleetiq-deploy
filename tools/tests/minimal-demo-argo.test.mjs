import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

const renderer = new URL('../manifests/minimal-demo-argo.mjs', import.meta.url);
const consumer = 'qual-fleet';
const ownerLabel = 'app.kubernetes.io/managed-by';
const consumerLabel = 'k8s-infrastructure.io/consumer';

function temporaryDirectory(t) {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-minimal-demo-argo-test-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  return directory;
}

function render(selection, asset) {
  const result = spawnSync(process.execPath, [renderer.pathname, selection, asset], {
    encoding: 'utf8',
    timeout: 10_000,
  });
  assert.equal(result.status, 0, result.stderr);
  return JSON.parse(result.stdout);
}

test('renders the exact reviewed apps and releases namespaces and provider allowlist', (t) => {
  const selection = join(temporaryDirectory(t), 'selection.json');
  writeFileSync(
    selection,
    JSON.stringify({ consumer, approvedTemplate: 'reviewed-release' }),
    {
      mode: 0o600,
    },
  );
  assert.deepEqual(render(selection, 'namespaces'), {
    apiVersion: 'v1',
    kind: 'List',
    items: [
      {
        apiVersion: 'v1',
        kind: 'Namespace',
        metadata: {
          name: 'qual-fleet-apps',
          labels: {
            'app.kubernetes.io/part-of': 'fleetiq',
            [consumerLabel]: consumer,
            'pod-security.kubernetes.io/enforce': 'baseline',
            'pod-security.kubernetes.io/enforce-version': 'v1.35',
            [ownerLabel]: consumer,
          },
          annotations: {
            'argocd.argoproj.io/sync-options': 'Prune=false,Delete=false',
          },
        },
      },
      {
        apiVersion: 'v1',
        kind: 'Namespace',
        metadata: {
          name: 'qual-fleet-releases',
          labels: { [consumerLabel]: consumer, [ownerLabel]: consumer },
        },
      },
    ],
  });
  assert.deepEqual(render(selection, 'delegation'), {
    consumer,
    workloadNamespaces: ['qual-fleet-apps'],
    approvedTemplates: ['reviewed-release'],
  });
});

const reconciler = new URL(
  '../manifests/minimal-demo-argo-namespace.mjs',
  import.meta.url,
);
const workerUid = '00000000-0000-0000-0000-000000000001';
const clusterUid = '00000000-0000-0000-0000-000000000003';
const namespaceUid = '00000000-0000-0000-0000-000000000002';
const target = 'qual-fleet-local';
const operator = 'namespace-installer';

function reconcile(
  t,
  {
    namespace,
    expected,
    existing,
    staleWrite = false,
    execute = true,
    mockOperator = operator,
    workerUidOverride = workerUid,
    clusterUidOverride = clusterUid,
  },
) {
  const directory = temporaryDirectory(t);
  const request = join(directory, 'request.json');
  const kubeconfig = join(directory, 'kubeconfig');
  const fixture = join(directory, 'fixture.json');
  const calls = join(directory, 'calls');
  writeFileSync(
    request,
    JSON.stringify({
      consumer,
      namespace,
      workerUid: workerUidOverride,
      clusterUid: clusterUidOverride,
      operator,
      expected,
    }),
    {
      mode: 0o600,
    },
  );
  writeFileSync(kubeconfig, 'test configuration\n', { mode: 0o600 });
  writeFileSync(
    fixture,
    JSON.stringify({
      existing,
      namespace,
      workerUid,
      clusterUid,
      namespaceUid,
      operator: mockOperator,
      staleWrite,
    }),
  );
  writeFileSync(calls, '');
  writeFileSync(
    join(directory, 'kubectl'),
    `#!/usr/bin/env node
const fs = require('node:fs');
const { existing, namespace, workerUid, clusterUid, namespaceUid, operator, staleWrite } = JSON.parse(fs.readFileSync(process.env.ARGO_TEST_FIXTURE));
const args = process.argv.slice(2);
const functionIndex = args.findIndex((value) => ['version', 'config', 'auth', 'get', 'create', 'patch'].includes(value));
const command = args.slice(functionIndex);
const emit = (value) => console.log(JSON.stringify(value));
if (command[0] !== 'version' && (!args.includes(process.env.ARGO_TEST_KUBECONFIG) || !args.includes('kind-qual-fleet-local'))) process.exit(2);
if (command[0] === 'version') emit({ clientVersion: { gitVersion: 'v1.35.0' } });
if (command[0] === 'config') emit([{ server: 'https://127.0.0.1:3443', 'certificate-authority-data': 'dGVzdA==' }]);
if (command[0] === 'auth') emit({ status: { userInfo: { username: operator, groups: ['system:authenticated'] } } });
if (command[0] === 'get' && command[1] === 'node') emit({
  metadata: { name: 'qual-fleet-local-worker', uid: workerUid, labels: { 'k8s-infrastructure.io/consumer': 'qual-fleet', 'k8s-infrastructure.io/role': 'worker' } },
  status: { conditions: [{ type: 'Ready', status: 'True' }] },
});
if (command[0] === 'get' && command[1] === 'namespace') {
  if (command[2] === 'kube-system') {
    emit({ apiVersion: 'v1', kind: 'Namespace', metadata: { name: 'kube-system', uid: clusterUid }, status: { phase: 'Active' } });
    process.exit(0);
  }
  if (command[2] !== namespace) process.exit(2);
  if (existing) emit(existing);
}
if (command[0] === 'create') {
  const body = JSON.parse(fs.readFileSync(0));
  fs.appendFileSync(process.env.ARGO_TEST_CALLS, JSON.stringify({ command, body }) + '\\n');
  emit({ ...body, metadata: { ...body.metadata, uid: namespaceUid, resourceVersion: '61' }, status: { phase: 'Active' } });
}
if (command[0] === 'patch') {
  const body = JSON.parse(fs.readFileSync(0));
  fs.appendFileSync(process.env.ARGO_TEST_CALLS, JSON.stringify({ command, body }) + '\\n');
  if (staleWrite) process.exit(1);
  existing.metadata.labels['app.kubernetes.io/managed-by'] = 'qual-fleet';
  existing.metadata.resourceVersion = '62';
  emit(existing);
}
`,
    { mode: 0o700 },
  );
  const result = spawnSync(
    process.execPath,
    [
      reconciler.pathname,
      ...(execute ? ['--execute'] : []),
      '--confirm-target',
      target,
      '--kubeconfig',
      kubeconfig,
      '--request',
      request,
    ],
    {
      encoding: 'utf8',
      env: {
        ...process.env,
        PATH: [directory, process.env.PATH].join(':'),
        ARGO_TEST_FIXTURE: fixture,
        ARGO_TEST_KUBECONFIG: kubeconfig,
        ARGO_TEST_CALLS: calls,
      },
      timeout: 10_000,
    },
  );
  return {
    ...result,
    writes: readFileSync(calls, 'utf8')
      .trim()
      .split('\n')
      .filter(Boolean)
      .map(JSON.parse),
  };
}

test('creates only the explicitly approved absent releases namespace', (t) => {
  const result = reconcile(t, { namespace: 'qual-fleet-releases', expected: null });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(JSON.parse(result.stdout).outcome, 'created');
  assert.deepEqual(result.writes, [
    {
      command: ['create', '-f', '-', '-o', 'json'],
      body: {
        apiVersion: 'v1',
        kind: 'Namespace',
        metadata: {
          name: 'qual-fleet-releases',
          labels: { [consumerLabel]: consumer, [ownerLabel]: consumer },
        },
      },
    },
  ]);
});

function existingNamespace(namespace, owner, identity = {}, labels = {}) {
  return {
    apiVersion: 'v1',
    kind: 'Namespace',
    metadata: {
      name: namespace,
      uid: namespaceUid,
      resourceVersion: '61',
      ...identity,
      labels: {
        [consumerLabel]: consumer,
        ...(namespace.endsWith('-apps')
          ? {
              'app.kubernetes.io/part-of': 'fleetiq',
              'pod-security.kubernetes.io/enforce': 'baseline',
              'pod-security.kubernetes.io/enforce-version': 'v1.35',
            }
          : {}),
        ...(owner === null ? {} : { [ownerLabel]: owner }),
        ...labels,
      },
    },
    status: { phase: 'Active' },
  };
}

const approvedIdentity = {
  uid: namespaceUid,
  resourceVersion: '61',
  managedBy: consumer,
};

test('adds only the approved missing apps owner with atomic UID and version checks', (t) => {
  const namespace = 'qual-fleet-apps';
  const result = reconcile(t, {
    namespace,
    expected: { ...approvedIdentity, managedBy: null },
    existing: existingNamespace(namespace, null),
  });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(JSON.parse(result.stdout).outcome, 'labeled');
  assert.deepEqual(result.writes, [
    {
      command: [
        'patch',
        'namespace',
        namespace,
        '--type=json',
        '--patch-file=/dev/stdin',
        '-o',
        'json',
      ],
      body: [
        { op: 'test', path: '/metadata/uid', value: namespaceUid },
        { op: 'test', path: '/metadata/resourceVersion', value: '61' },
        {
          op: 'add',
          path: '/metadata/labels/app.kubernetes.io~1managed-by',
          value: consumer,
        },
      ],
    },
  ]);
});

test('confirms exact existing apps and releases identities without writes', async (t) => {
  for (const namespace of ['qual-fleet-apps', 'qual-fleet-releases']) {
    await t.test(namespace, (t) => {
      const result = reconcile(t, {
        namespace,
        expected: approvedIdentity,
        existing: existingNamespace(namespace, consumer),
      });
      assert.equal(result.status, 0, result.stderr);
      assert.deepEqual(JSON.parse(result.stdout), {
        outcome: 'matched',
        name: namespace,
        uid: namespaceUid,
        resourceVersion: '61',
      });
      assert.deepEqual(result.writes, []);
    });
  }
});

test('refuses unapproved or conflicting namespace observations without writes', async (t) => {
  const namespace = 'qual-fleet-apps';
  const releases = 'qual-fleet-releases';
  const missingOwner = { ...approvedIdentity, managedBy: null };
  for (const [description, options] of Object.entries({
    'foreign UID': {
      expected: approvedIdentity,
      existing: existingNamespace(namespace, consumer, { uid: workerUid }),
    },
    'foreign owner': {
      expected: missingOwner,
      existing: existingNamespace(namespace, 'another-consumer'),
    },
    'foreign releases owner': {
      namespace: releases,
      expected: approvedIdentity,
      existing: existingNamespace(releases, 'another-consumer'),
    },
    'foreign apps composition': {
      expected: missingOwner,
      existing: existingNamespace(
        namespace,
        null,
        {},
        { 'app.kubernetes.io/part-of': 'foreign-app' },
      ),
    },
    'inconsistent native Namespace name label': {
      expected: missingOwner,
      existing: existingNamespace(
        namespace,
        null,
        {},
        { 'kubernetes.io/metadata.name': 'another-namespace' },
      ),
    },
    'stale version at observation': {
      expected: missingOwner,
      existing: existingNamespace(namespace, null, { resourceVersion: '62' }),
    },
    'unexpectedly absent apps': { expected: missingOwner },
    'unapproved apps create': { expected: null },
    'unapproved releases adoption': {
      namespace: releases,
      expected: { ...approvedIdentity, managedBy: null },
      existing: existingNamespace(releases, null),
    },
    'unexpected existing releases': {
      namespace: releases,
      expected: null,
      existing: existingNamespace(releases, consumer),
    },
    'wrong authenticated installer': {
      namespace: releases,
      expected: null,
      mockOperator: 'routine-reconciler',
    },
    'wrong cluster incarnation': {
      namespace: releases,
      expected: null,
      clusterUidOverride: namespaceUid,
    },
    'wrong worker incarnation': {
      namespace: releases,
      expected: null,
      workerUidOverride: namespaceUid,
    },
    'execution not selected': { namespace: releases, expected: null, execute: false },
  })) {
    await t.test(description, (t) => {
      const result = reconcile(t, { namespace, ...options });
      assert.equal(result.status, 1);
      assert.equal(result.stdout, '');
      assert.deepEqual(result.writes, []);
    });
  }
});

test('stops after the server refuses a resource-version race without retrying', (t) => {
  const namespace = 'qual-fleet-apps';
  const result = reconcile(t, {
    namespace,
    expected: { ...approvedIdentity, managedBy: null },
    existing: existingNamespace(namespace, null),
    staleWrite: true,
  });
  assert.equal(result.status, 1);
  assert.equal(result.stdout, '');
  assert.equal(result.writes.length, 1);
  assert.equal(result.writes[0].command[0], 'patch');
});

test('refuses extra private network input without publishing it', (t) => {
  const selection = join(temporaryDirectory(t), 'selection.json');
  writeFileSync(
    selection,
    JSON.stringify({
      consumer,
      approvedTemplate: 'reviewed-release',
      issuerAddress: '172.18.0.4',
    }),
    { mode: 0o600 },
  );
  const result = spawnSync(
    process.execPath,
    [renderer.pathname, selection, 'delegation'],
    {
      encoding: 'utf8',
      timeout: 10_000,
    },
  );
  assert.equal(result.status, 1);
  assert.equal(result.stdout, '');
  assert.doesNotMatch(result.stderr, /172\.18\.0\.4/u);
});
