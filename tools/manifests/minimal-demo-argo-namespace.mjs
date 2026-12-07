import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { parseArgs } from 'node:util';
import { run } from '../process.mjs';
import {
  argoNamespaces,
  managedByLabel,
  privateArgoFile,
} from './minimal-demo-argo.mjs';
import { namespaceLabel } from './minimal-demo-network.mjs';
import {
  exactKeys,
  get,
  includesLabels,
  inspectWorkerNode,
  uid,
} from './minimal-demo-probe-runtime.mjs';
import { toolsLock } from './toolchain.mjs';

const resourceVersion = (value) =>
  typeof value === 'string' && value.length > 0 && value.length <= 128;

function checkNamespace(namespace, desired) {
  const metadata = namespace?.metadata;
  const name = desired.metadata.name;
  // Ownership is checked separately against the approved state. Kubernetes can
  // add its namespace-name label, and other metadata stays under its owner.
  const labels = { ...desired.metadata.labels };
  delete labels[managedByLabel];
  const observedNameLabel = metadata?.labels?.[namespaceLabel];
  assert(
    namespace?.apiVersion === 'v1' &&
      namespace.kind === 'Namespace' &&
      metadata?.name === name &&
      typeof metadata.uid === 'string' &&
      uid.test(metadata.uid) &&
      resourceVersion(metadata.resourceVersion) &&
      !metadata.deletionTimestamp &&
      namespace.status?.phase === 'Active' &&
      (observedNameLabel === undefined || observedNameLabel === name) &&
      includesLabels(metadata, labels),
    'Namespace identity or provider labels differ',
  );
  return metadata;
}

function reconcileNamespace(kube, desired, expected) {
  const name = desired.metadata.name;
  const observed = kube(['get', 'namespace', name, '--ignore-not-found', '-o', 'json']);
  if (expected === null) {
    assert(!observed, 'The approved absent releases namespace already exists');
    const created = JSON.parse(
      kube(['create', '-f', '-', '-o', 'json'], JSON.stringify(desired)),
    );
    const metadata = checkNamespace(created, desired);
    assert.equal(
      metadata.labels?.[managedByLabel],
      desired.metadata.labels[managedByLabel],
    );
    return {
      outcome: 'created',
      name,
      uid: metadata.uid,
      resourceVersion: metadata.resourceVersion,
    };
  }
  const existing = checkNamespace(JSON.parse(observed), desired);
  assert.equal(existing.uid, expected.uid);
  assert.equal(existing.resourceVersion, expected.resourceVersion);
  if (expected.managedBy !== null) {
    assert.equal(existing.labels?.[managedByLabel], expected.managedBy);
    return {
      outcome: 'matched',
      name,
      uid: existing.uid,
      resourceVersion: existing.resourceVersion,
    };
  }
  assert(
    !Object.hasOwn(existing.labels, managedByLabel),
    'Apps namespace already has an owner label',
  );
  // The server compares both observed identity and revision before writing any label.
  const patch = [
    { op: 'test', path: '/metadata/uid', value: expected.uid },
    { op: 'test', path: '/metadata/resourceVersion', value: expected.resourceVersion },
    {
      op: 'add',
      path: '/metadata/labels/app.kubernetes.io~1managed-by',
      value: desired.metadata.labels[managedByLabel],
    },
  ];
  const updated = JSON.parse(
    kube(
      [
        'patch',
        'namespace',
        name,
        '--type=json',
        '--patch-file=/dev/stdin',
        '-o',
        'json',
      ],
      JSON.stringify(patch),
    ),
  );
  const metadata = checkNamespace(updated, desired);
  assert.equal(metadata.uid, expected.uid);
  assert.equal(
    metadata.labels?.[managedByLabel],
    desired.metadata.labels[managedByLabel],
  );
  return {
    outcome: 'labeled',
    name,
    uid: metadata.uid,
    resourceVersion: metadata.resourceVersion,
  };
}

function checkAuthority(kube, operator) {
  // Read only the selected cluster coordinates. The user credential stays in kubeconfig.
  const [cluster] = JSON.parse(
    kube([
      'config',
      'view',
      '--minify',
      '--raw',
      '-o=jsonpath-as-json={.clusters[0].cluster}',
    ]),
  );
  const endpoint = new URL(cluster.server);
  assert(
    endpoint.protocol === 'https:' &&
      endpoint.hostname === '127.0.0.1' &&
      !endpoint.username &&
      !endpoint.password &&
      !cluster['insecure-skip-tls-verify'] &&
      !cluster['proxy-url'] &&
      typeof cluster['certificate-authority-data'] === 'string' &&
      cluster['certificate-authority-data'].length > 0,
    'Select the dedicated trusted kind API endpoint',
  );
  const { status } = JSON.parse(kube(['auth', 'whoami', '-o', 'json']));
  assert(
    status?.userInfo?.username === operator &&
      Array.isArray(status.userInfo.groups) &&
      status.userInfo.groups.includes('system:authenticated'),
    'The authenticated namespace installer differs from the approval',
  );
}

function main() {
  const { values } = parseArgs({
    options: {
      execute: { type: 'boolean' },
      'confirm-target': { type: 'string' },
      kubeconfig: { type: 'string' },
      request: { type: 'string' },
    },
  });
  assert(
    values.execute && values['confirm-target'],
    'Require explicit namespace execution and target confirmation',
  );
  const request = JSON.parse(
    readFileSync(privateArgoFile(values.request, 4_096), 'utf8'),
  );
  assert(
    exactKeys(request, 'clusterUid,consumer,expected,namespace,operator,workerUid'),
  );
  const { clusterUid, consumer, expected, namespace, operator, workerUid } = request;
  const target = `${consumer}-local`;
  const { apps, releases } = argoNamespaces(consumer);
  const isReleases = namespace === releases.metadata.name;
  assert(
    values['confirm-target'] === target &&
      (isReleases || namespace === apps.metadata.name) &&
      typeof clusterUid === 'string' &&
      uid.test(clusterUid) &&
      typeof workerUid === 'string' &&
      uid.test(workerUid) &&
      typeof operator === 'string' &&
      operator.length > 0 &&
      operator.length <= 256,
    'Use the exact reviewed namespace, target and installer',
  );
  assert(
    expected === null
      ? isReleases
      : exactKeys(expected, 'managedBy,resourceVersion,uid') &&
          typeof expected.uid === 'string' &&
          uid.test(expected.uid) &&
          resourceVersion(expected.resourceVersion) &&
          (expected.managedBy === consumer ||
            (!isReleases && expected.managedBy === null)),
    'Review the exact existing identity or the absent releases namespace',
  );
  const kubeconfig = privateArgoFile(values.kubeconfig, 1024 * 1024);
  const { clientVersion } = JSON.parse(
    run('kubectl', ['version', '--client', '-o', 'json'], { timeout: 4_000 }),
  );
  assert.equal(clientVersion?.gitVersion, `v${toolsLock.kubernetes}`);
  const cache = mkdtempSync(join(tmpdir(), 'fleetiq-minimal-argo-kube-'));
  let result;
  try {
    const kube = (args, input) =>
      run(
        'kubectl',
        [
          '--kubeconfig',
          kubeconfig,
          '--context',
          `kind-${target}`,
          '--cache-dir',
          cache,
          '--request-timeout=7s',
          ...args,
        ],
        { input, timeout: 8_000, maxBuffer: 256 * 1024 },
      );
    checkAuthority(kube, operator);
    const system = get(kube, 'namespace', 'kube-system');
    assert(
      system.apiVersion === 'v1' &&
        system.kind === 'Namespace' &&
        system.metadata?.name === 'kube-system' &&
        system.metadata.uid === clusterUid &&
        !system.metadata.deletionTimestamp &&
        system.status?.phase === 'Active',
      'Cluster incarnation differs from the approval',
    );
    inspectWorkerNode(kube, {
      target: { name: target, workerUid },
      selection: { consumer },
    });
    result = reconcileNamespace(kube, isReleases ? releases : apps, expected);
  } finally {
    rmSync(cache, { force: true, recursive: true });
  }
  console.log(JSON.stringify(result, null, 2));
}

try {
  main();
} catch {
  console.error(
    'Minimal-demo Argo namespace reconciliation failed. Recheck the approved installer, target, namespace identity and resource version before any retry.',
  );
  process.exitCode = 1;
}
