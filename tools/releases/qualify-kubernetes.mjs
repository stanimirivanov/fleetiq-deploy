import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import {
  lstatSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { parseArgs } from 'node:util';
import { manifestTools, toolsLock } from '../manifests/toolchain.mjs';
import { root, run } from '../process.mjs';
import { digest } from './contracts.mjs';

const context = 'kind-fleetiq-oci-local';
const namespace = 'oci-qualification';
const chart = join(root, 'charts/fleetiq-oci-qualification-draft');
const charts = ['charts/fleetiq-runtime', 'charts/fleetiq-data'];
const uid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/u;
const sha = /^sha256:[a-f0-9]{64}$/u;
const checks = ['emptyCatalog', 'archives', 'renders', 'missing', 'overwrite', 'retag'];

function json(bytes) {
  try {
    return JSON.parse(bytes);
  } catch {
    throw new Error('OCI qualification received malformed JSON');
  }
}

function keysMatch(value, expected) {
  return (
    value &&
    typeof value === 'object' &&
    Object.keys(value).length === expected.length &&
    expected.every((key) => Object.hasOwn(value, key))
  );
}

export function verifierResult(pod, revision, inputDigest, manifestDigest) {
  const verifier = pod.status?.containerStatuses?.find(
    ({ name }) => name === 'verifier',
  );
  const registry = pod.status?.initContainerStatuses?.find(
    ({ name }) => name === 'registry',
  );
  const terminated = verifier?.state?.terminated;
  assert(
    pod.status?.phase === 'Succeeded' &&
      terminated?.exitCode === 0 &&
      verifier.restartCount === 0 &&
      registry?.restartCount === 0 &&
      (verifier.imageID === manifestDigest ||
        verifier.imageID?.endsWith(`@${manifestDigest}`)),
    'OCI Pod did not complete with the pinned verifier and a fresh registry',
  );
  assert(
    typeof terminated.message === 'string' &&
      Buffer.byteLength(terminated.message) <= 4096,
    'OCI verifier result is missing or oversized',
  );
  const result = json(terminated.message);
  assert(
    keysMatch(result, ['revision', 'inputDigest', 'checks', 'artifacts']) &&
      result.revision === revision &&
      result.inputDigest === inputDigest &&
      keysMatch(result.checks, checks) &&
      checks.every((name) => result.checks[name] === true) &&
      keysMatch(result.artifacts, ['runtime', 'data', 'envelope']) &&
      Object.values(result.artifacts).every(
        (artifact) =>
          keysMatch(artifact, ['archive', 'oci']) &&
          typeof artifact.archive === 'string' &&
          sha.test(artifact.archive) &&
          typeof artifact.oci === 'string' &&
          sha.test(artifact.oci),
      ),
    'OCI verifier result differs from the expected inputs or checks',
  );
  return result;
}

function inputs(revision, qualification) {
  assert(
    run('git', ['status', '--porcelain', '--untracked-files=all']) === '' &&
      run('git', ['ls-files', '--others', '-z', '--', ...charts]) === '',
    'OCI qualification needs a clean reviewed checkout and chart directories',
  );
  const tracked = run('git', [
    'ls-tree',
    '-r',
    '--name-only',
    '-z',
    revision,
    '--',
    ...charts,
  ])
    .split('\0')
    .filter(Boolean);
  const paths = [...tracked, 'tools/manifests/tools.lock.json'];
  for (const overlay of ['local-preview', 'qualified-local-preview']) {
    for (const role of ['runtime', 'data'])
      paths.push(`environments/${overlay}/${role}.yaml`);
  }
  const files = Object.fromEntries(
    paths.sort().map((path) => {
      const file = resolve(root, path);
      assert(lstatSync(file).isFile(), 'OCI package input must be a plain file');
      const bytes = readFileSync(file);
      const value = bytes.toString('utf8');
      assert(Buffer.from(value).equals(bytes), 'OCI package input must be UTF-8');
      return [path, value];
    }),
  );
  const bundle = Buffer.from(JSON.stringify({ revision, qualification, files }));
  assert(
    bundle.length <= 768 * 1024,
    'Reviewed package inputs exceed the ConfigMap budget',
  );
  return bundle;
}

async function waitFor(milliseconds, failure, read) {
  const deadline = performance.now() + milliseconds;
  do {
    const result = read();
    if (result) return result;
    await delay(500);
  } while (performance.now() < deadline);
  throw new Error(failure);
}

export async function qualifyLocalPackages(args, revision, qualification, evidence) {
  const { values } = parseArgs({
    args,
    options: {
      kubeconfig: { type: 'string' },
      'cluster-uid': { type: 'string' },
      'namespace-uid': { type: 'string' },
      'verifier-image': { type: 'string' },
    },
  });
  const {
    kubeconfig,
    'cluster-uid': clusterUid,
    'namespace-uid': namespaceUid,
    'verifier-image': image,
  } = values;
  const { manifestDigest } = json(
    readFileSync(join(chart, 'verifier-image.json'), 'utf8'),
  );
  assert(
    kubeconfig &&
      kubeconfig === resolve(kubeconfig) &&
      uid.test(clusterUid ?? '') &&
      uid.test(namespaceUid ?? '') &&
      /^[a-zA-Z0-9._:/-]+@sha256:[a-f0-9]{64}$/u.test(image ?? '') &&
      image.endsWith(`@${manifestDigest}`),
    'Select a private absolute kubeconfig, reviewed cluster and namespace UIDs, and the pinned verifier image',
  );
  const config = lstatSync(kubeconfig);
  assert(
    config.isFile() &&
      realpathSync(kubeconfig) === kubeconfig &&
      config.nlink === 1 &&
      config.uid === process.getuid() &&
      (config.mode & 0o077) === 0,
    'OCI qualification needs an owned private kubeconfig',
  );
  const client = json(
    run('kubectl', ['version', '--client', '-o', 'json'], { timeout: 4000 }),
  );
  const kubectlVersion = `v${toolsLock.kubernetes}`;
  assert(
    client.clientVersion?.gitVersion === kubectlVersion,
    'Use the exact pinned kubectl client',
  );

  const bundle = inputs(revision, qualification);
  const inputDigest = digest(bundle);
  const helm = manifestTools().helm;
  const name = `oci-${randomUUID()}`;
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-oci-'));
  const started = performance.now();
  let jobUid;
  const kube = (args, input) =>
    run(
      'kubectl',
      [
        '--kubeconfig',
        kubeconfig,
        '--context',
        context,
        '--namespace',
        namespace,
        '--cache-dir',
        directory,
        '--request-timeout=7s',
        ...args,
      ],
      { input, timeout: 8000 },
    );
  const get = (resource, resourceName) => {
    const output = kube([
      'get',
      resource,
      resourceName,
      '--ignore-not-found',
      '-o',
      'json',
    ]);
    return output ? json(output) : undefined;
  };
  const checkTarget = () => {
    const live = get('namespace', namespace)?.metadata;
    assert(
      get('namespace', 'kube-system')?.metadata.uid === clusterUid &&
        live?.uid === namespaceUid &&
        live.labels?.['pod-security.kubernetes.io/enforce'] === 'restricted',
      'OCI qualification target identity or Restricted namespace differs from the handoff',
    );
  };
  const render = (flags) =>
    helm([
      'template',
      name,
      chart,
      '--namespace',
      namespace,
      '--set-string',
      `runName=${name}`,
      '--set-string',
      `inputDigest=${inputDigest}`,
      ...flags,
    ]);
  const create = (manifest) =>
    json(kube(['create', '--validate=strict', '-f', '-', '-o', 'json'], manifest));
  const pods = () =>
    json(
      kube([
        'get',
        'pods',
        '-l',
        `batch.kubernetes.io/controller-uid=${jobUid}`,
        '-o',
        'json',
      ]),
    ).items;
  const configMapName = `${name}-inputs`;
  Object.assign(evidence, {
    context,
    namespace,
    clusterUid,
    namespaceUid,
    kubectlVersion,
    name,
    inputDigest,
    qualificationDigest: digest(Buffer.from(JSON.stringify(qualification))),
    verifierManifest: manifestDigest,
  });
  try {
    checkTarget();
    const version = json(kube(['version', '-o', 'json']));
    assert(
      version.serverVersion?.gitVersion === kubectlVersion,
      'Local Kubernetes server differs from the reviewed pin',
    );
    const bundleFile = join(directory, 'reviewed.json');
    writeFileSync(bundleFile, bundle, { mode: 0o600 });
    const manifest = render(['--set-string', `verifierImage=${image}`]);
    evidence.cleanup = 'unconfirmed';
    const job = create(manifest);
    assert(
      job.metadata?.name === name &&
        job.metadata.namespace === namespace &&
        uid.test(job.metadata.uid ?? '') &&
        job.metadata.annotations?.['fleetiq.io/qualification-input'] === inputDigest,
      'OCI Job creation response does not identify the reviewed request',
    );
    jobUid = job.metadata.uid;
    evidence.jobUid = jobUid;
    checkTarget();
    const configMap = create(
      render([
        '--set-string',
        `jobUID=${jobUid}`,
        '--set-file',
        `reviewedBundle=${bundleFile}`,
      ]),
    );
    const owner = configMap.metadata?.ownerReferences?.[0];
    assert(
      configMap.immutable === true &&
        configMap.metadata?.name === configMapName &&
        configMap.metadata.namespace === namespace &&
        uid.test(configMap.metadata.uid ?? '') &&
        owner?.kind === 'Job' &&
        owner.name === name &&
        owner.uid === jobUid,
      'OCI ConfigMap is not immutable and owned by the expected Job',
    );
    evidence.configMapUid = configMap.metadata.uid;
    const condition = await waitFor(
      320_000,
      'OCI Job did not reach a terminal condition',
      () => {
        const live = get('job', name);
        assert(live?.metadata?.uid === jobUid, 'OCI Job disappeared or was replaced');
        return live.status?.conditions?.find(
          ({ type, status }) =>
            (type === 'Complete' || type === 'Failed') && status === 'True',
        );
      },
    );
    evidence.jobCondition = condition.type;
    if (
      ['BackoffLimitExceeded', 'DeadlineExceeded', 'CompletionsReached'].includes(
        condition.reason,
      )
    )
      evidence.jobReason = condition.reason;
    const attempts = pods();
    const [pod] = attempts;
    if (condition.type === 'Failed' && attempts.length === 0)
      throw new Error('OCI Job failed before an owned Pod could be observed');
    assert(
      attempts.length === 1 &&
        pod.metadata?.namespace === namespace &&
        uid.test(pod.metadata.uid ?? '') &&
        pod.metadata.ownerReferences?.some(
          (owner) =>
            owner.kind === 'Job' &&
            owner.controller === true &&
            owner.name === name &&
            owner.uid === jobUid,
        ),
      'OCI result must come from exactly one Pod owned by the expected Job',
    );
    evidence.podUid = pod.metadata.uid;
    if (condition.type === 'Failed') {
      const status = pod.status?.containerStatuses?.find(
        ({ name }) => name === 'verifier',
      );
      const exitCode = status?.state?.terminated?.exitCode;
      if (Number.isInteger(exitCode) && exitCode >= 0 && exitCode <= 255)
        evidence.verifierExitCode = exitCode;
      throw new Error('OCI Job failed; see the candidate receipt');
    }
    evidence.result = verifierResult(pod, revision, inputDigest, manifestDigest);
  } finally {
    try {
      if (jobUid) {
        checkTarget();
        kube(
          [
            'delete',
            `--raw=/apis/batch/v1/namespaces/${namespace}/jobs/${name}`,
            '-f',
            '-',
          ],
          JSON.stringify({
            apiVersion: 'v1',
            kind: 'DeleteOptions',
            preconditions: { uid: jobUid },
            propagationPolicy: 'Foreground',
          }),
        );
        await waitFor(
          75_000,
          'OCI Job, Pod or ConfigMap cleanup is unconfirmed',
          () =>
            !get('job', name) &&
            !get('configmap', configMapName) &&
            pods().length === 0,
        );
        evidence.cleanup = 'confirmed';
      }
    } finally {
      rmSync(directory, { recursive: true, force: true });
      evidence.elapsedMilliseconds = Math.round(performance.now() - started);
    }
  }
}
