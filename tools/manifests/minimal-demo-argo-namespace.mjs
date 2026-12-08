import assert from 'node:assert/strict';
import {
  closeSync,
  constants,
  fstatSync,
  lstatSync,
  mkdtempSync,
  openSync,
  readFileSync,
  readSync,
  realpathSync,
  rmSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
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

const partOfLabel = 'app.kubernetes.io/part-of';
const retentionAnnotation = 'argocd.argoproj.io/sync-options';

const resourceVersion = (value) =>
  typeof value === 'string' && value.length > 0 && value.length <= 128;

function readProviderKubeconfig(stateRoot, target) {
  assert(
    typeof stateRoot === 'string' &&
      resolve(stateRoot) === stateRoot &&
      realpathSync(stateRoot) === stateRoot,
    'Use the canonical provider state root',
  );
  const directory = join(stateRoot, '.local');
  for (const path of [stateRoot, directory]) {
    const stat = lstatSync(path);
    assert(
      stat.isDirectory() && stat.uid === process.getuid() && (stat.mode & 0o077) === 0,
      'Use private owned provider state directories',
    );
  }
  const kubeconfig = join(directory, `${target}.kubeconfig`);
  const source = openSync(
    kubeconfig,
    constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
  );
  try {
    const stat = fstatSync(source);
    assert(
      stat.isFile() &&
        stat.uid === process.getuid() &&
        stat.nlink === 1 &&
        realpathSync(`/proc/self/fd/${source}`) === kubeconfig &&
        (stat.mode & 0o077) === 0 &&
        stat.size > 0 &&
        stat.size <= 1024 * 1024,
      'Use the private bounded provider kubeconfig',
    );
    const bytes = Buffer.alloc(stat.size + 1);
    assert.equal(readSync(source, bytes), stat.size, 'Kubeconfig size changed');
    return bytes.subarray(0, stat.size);
  } finally {
    closeSync(source);
  }
}

function checkNamespace(namespace, desired, providerBaseline = false) {
  const metadata = namespace?.metadata;
  const name = desired.metadata.name;
  // Ownership is checked separately against the approved state. Kubernetes can
  // add its namespace-name label, and other metadata stays under its owner.
  const labels = { ...desired.metadata.labels };
  delete labels[managedByLabel];
  if (providerBaseline) delete labels[partOfLabel];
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
  if (providerBaseline) {
    assert(
      !Object.hasOwn(metadata.labels, partOfLabel) &&
        !Object.hasOwn(metadata.annotations ?? {}, retentionAnnotation),
      'Provider baseline apps namespace already has FleetIQ composition or retention metadata',
    );
  } else {
    assert(
      Object.entries(desired.metadata.annotations ?? {}).every(
        ([key, value]) => metadata.annotations?.[key] === value,
      ),
      'Namespace retention annotations differ',
    );
  }
  return metadata;
}

function reconcileNamespace(kube, desired, expected, scratch) {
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
  const providerBaseline = expected.providerBaseline === true;
  const existing = checkNamespace(JSON.parse(observed), desired, providerBaseline);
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
  // The server compares both observed identity and revision before writing metadata.
  const patch = [
    { op: 'test', path: '/metadata/uid', value: expected.uid },
    { op: 'test', path: '/metadata/resourceVersion', value: expected.resourceVersion },
    {
      op: 'add',
      path: '/metadata/labels/app.kubernetes.io~1managed-by',
      value: desired.metadata.labels[managedByLabel],
    },
  ];
  if (providerBaseline) {
    patch.push(
      {
        op: 'add',
        path: '/metadata/labels/app.kubernetes.io~1part-of',
        value: desired.metadata.labels[partOfLabel],
      },
      existing.annotations == null
        ? {
            op: 'add',
            path: '/metadata/annotations',
            value: {
              [retentionAnnotation]: desired.metadata.annotations[retentionAnnotation],
            },
          }
        : {
            op: 'add',
            path: '/metadata/annotations/argocd.argoproj.io~1sync-options',
            value: desired.metadata.annotations[retentionAnnotation],
          },
    );
  }
  const patchFile = join(scratch, 'namespace-patch.json');
  writeFileSync(patchFile, JSON.stringify(patch), { flag: 'wx', mode: 0o600 });
  const updated = JSON.parse(
    kube([
      'patch',
      'namespace',
      name,
      '--type=json',
      `--patch-file=${patchFile}`,
      '-o',
      'json',
    ]),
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
      endpoint.port &&
      endpoint.pathname === '/' &&
      !endpoint.search &&
      !endpoint.hash &&
      !cluster['insecure-skip-tls-verify'] &&
      !cluster['certificate-authority'] &&
      !cluster['tls-server-name'] &&
      !cluster['proxy-url'] &&
      typeof cluster['certificate-authority-data'] === 'string' &&
      cluster['certificate-authority-data'].length > 0,
    'Select the dedicated trusted kind API endpoint',
  );
  // These fields can change the authenticated user outside the acquired config.
  const externalAuth = [
    'client-certificate',
    'client-key',
    'tokenFile',
    'exec.command',
    'auth-provider.name',
    'as',
    'as-uid',
    'as-groups',
    'as-user-extra',
  ]
    .map((field) => `{.users[0].user.${field}}`)
    .join('');
  assert.equal(
    kube(['config', 'view', '--minify', '--raw', `-o=jsonpath=${externalAuth}`]),
    '',
    'Use self-contained direct installer credentials',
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
  const { tokens, values } = parseArgs({
    tokens: true,
    options: {
      execute: { type: 'boolean' },
      'confirm-target': { type: 'string' },
      request: { type: 'string' },
      'state-root': { type: 'string' },
    },
  });
  assert.equal(new Set(tokens.map(({ name }) => name)).size, tokens.length);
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
  const providerBaseline = expected?.providerBaseline === true;
  assert(
    expected === null
      ? isReleases
      : exactKeys(
          expected,
          providerBaseline
            ? 'managedBy,providerBaseline,resourceVersion,uid'
            : 'managedBy,resourceVersion,uid',
        ) &&
          (!providerBaseline || (!isReleases && expected.managedBy === null)) &&
          typeof expected.uid === 'string' &&
          uid.test(expected.uid) &&
          resourceVersion(expected.resourceVersion) &&
          (expected.managedBy === consumer ||
            (!isReleases && expected.managedBy === null)),
    'Review the exact existing identity or the absent releases namespace',
  );
  const env = { ...process.env, KUBECTL_KUBERC: 'false' };
  const { clientVersion } = JSON.parse(
    run('kubectl', ['version', '--client', '-o', 'json'], { env, timeout: 4_000 }),
  );
  assert.equal(clientVersion?.gitVersion, `v${toolsLock.kubernetes}`);
  const cache = mkdtempSync(join(tmpdir(), 'fleetiq-minimal-argo-kube-'));
  let result;
  let descriptor;
  try {
    // Keep an anonymous regular file so each kubectl invocation sees the same
    // bytes even when another process rewrites or replaces the provider path.
    const snapshot = join(cache, 'kubeconfig');
    descriptor = openSync(snapshot, 'wx+', 0o600);
    unlinkSync(snapshot);
    const bytes = readProviderKubeconfig(values['state-root'], target);
    try {
      writeFileSync(descriptor, bytes);
    } finally {
      bytes.fill(0);
    }
    const kube = (args, input) =>
      run(
        'kubectl',
        [
          '--kubeconfig',
          '/proc/self/fd/3',
          '--context',
          `kind-${target}`,
          '--cache-dir',
          cache,
          '--request-timeout=7s',
          ...args,
        ],
        {
          env,
          input,
          stdio: ['pipe', 'pipe', 'pipe', descriptor],
          timeout: 8_000,
          maxBuffer: 256 * 1024,
        },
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
    result = reconcileNamespace(kube, isReleases ? releases : apps, expected, cache);
  } finally {
    if (descriptor !== undefined) closeSync(descriptor);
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
