import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { lstatSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { parseArgs } from 'node:util';
import { root, run } from '../process.mjs';
import {
  hostMonotonicClock,
  isNeutralClockPhase,
  neutralClockBudget,
  neutralClockStatusUsername,
} from './minimal-demo-neutral-clock.mjs';
import { neutralGatewayPhase } from './minimal-demo-neutral-gateway.mjs';
import {
  preflightProjectedReader,
  qualifyMinimalNetwork,
} from './minimal-demo-probe.mjs';

function privateFile(value, maxBytes) {
  assert(
    typeof value === 'string' && value === resolve(value),
    'Select an absolute private path',
  );
  const stat = lstatSync(value);
  assert(
    stat.isFile() &&
      realpathSync(value) === value &&
      stat.nlink === 1 &&
      stat.uid === process.getuid() &&
      (stat.mode & 0o077) === 0 &&
      stat.size > 0 &&
      stat.size <= maxBytes,
    'Use a bounded owned private file',
  );
  return value;
}

function sourceIdentity(timeout = 4_000) {
  const hash = createHash('sha256');
  for (const file of [
    'package.json',
    'tools/git-diagnostics.mjs',
    'tools/manifests/minimal-demo-fixtures.mjs',
    'tools/manifests/minimal-demo-neutral-clock.mjs',
    'tools/manifests/minimal-demo-neutral-gateway.mjs',
    'tools/manifests/minimal-demo-neutral-probe.mjs',
    'tools/manifests/minimal-demo-network.mjs',
    'tools/manifests/minimal-demo-probe-cli.mjs',
    'tools/manifests/minimal-demo-probe-pod.mjs',
    'tools/manifests/minimal-demo-probe-runtime.mjs',
    'tools/manifests/minimal-demo-probe.mjs',
    'tools/manifests/minimal-demo-render.mjs',
    'tools/manifests/tools.lock.json',
    'tools/pnpm-launchers.mjs',
    'tools/process.mjs',
  ]) {
    hash.update(file);
    hash.update('\0');
    hash.update(readFileSync(join(root, file)));
    hash.update('\0');
  }
  return {
    commit: run('git', ['rev-parse', 'HEAD'], { timeout }),
    fingerprint: `sha256:${hash.digest('hex')}`,
  };
}

function pinnedKubectl(timeout = 4_000) {
  const { kubernetes } = JSON.parse(
    readFileSync(join(root, 'tools/manifests/tools.lock.json'), 'utf8'),
  );
  const { clientVersion } = JSON.parse(
    run('kubectl', ['version', '--client', '-o', 'json'], { timeout }),
  );
  assert(clientVersion?.gitVersion === `v${kubernetes}`);
  return clientVersion.gitVersion;
}

function readPrivateJson(path, limit) {
  return JSON.parse(readFileSync(privateFile(path, limit), 'utf8'));
}

function clusterTls(kubeconfig, target, timeout) {
  // Read only the selected cluster coordinates, which contain no user credential.
  const [cluster] = JSON.parse(
    run(
      'kubectl',
      [
        '--kubeconfig',
        kubeconfig,
        '--context',
        `kind-${target}`,
        'config',
        'view',
        '--minify',
        '--raw',
        '-o=jsonpath-as-json={.clusters[0].cluster}',
      ],
      { timeout, maxBuffer: 128 * 1024 },
    ),
  );
  const endpoint = new URL(cluster.server);
  assert(
    endpoint.protocol === 'https:' &&
      endpoint.username === '' &&
      endpoint.password === '' &&
      !cluster['insecure-skip-tls-verify'] &&
      !cluster['proxy-url'] &&
      typeof cluster['certificate-authority-data'] === 'string' &&
      cluster['certificate-authority-data'].length > 0,
    'Select a verified Kubernetes API endpoint',
  );
  return cluster;
}

function authenticatedUsername(kube) {
  const { status } = JSON.parse(kube(['auth', 'whoami', '-o', 'json']));
  const user = status?.userInfo;
  assert(
    typeof user?.username === 'string' &&
      user.username.length > 0 &&
      Array.isArray(user.groups) &&
      user.groups.includes('system:authenticated'),
    'Kubernetes did not confirm an authenticated identity',
  );
  return user.username;
}

async function main() {
  const started = performance.now();
  const clockDeadline =
    hostMonotonicClock.tick() + BigInt(neutralClockBudget) * 1_000_000n;
  const { values } = parseArgs({
    options: {
      execute: { type: 'boolean' },
      'confirm-target': { type: 'string' },
      kubeconfig: { type: 'string' },
      request: { type: 'string' },
      'reader-attempt': { type: 'string' },
      'reader-account': { type: 'string' },
      'reader-witness': { type: 'string' },
      'registered-handoff': { type: 'string' },
      'clock-witness-kubeconfig': { type: 'string' },
    },
  });
  assert(
    values.execute && values['confirm-target'],
    'Installed probe needs explicit execution and target confirmation',
  );
  const projectedReader = Boolean(values['reader-attempt']);
  const networkRequest = projectedReader
    ? undefined
    : readPrivateJson(values.request, 32 * 1024);
  const neutralClock = isNeutralClockPhase(networkRequest?.phase);
  assert(
    projectedReader
      ? !values.request &&
          values['reader-account'] &&
          values['reader-witness'] &&
          values['registered-handoff'] &&
          !values['clock-witness-kubeconfig']
      : !values['reader-account'] &&
          !values['reader-witness'] &&
          (neutralClock
            ? values['registered-handoff'] && values['clock-witness-kubeconfig']
            : !values['registered-handoff'] && !values['clock-witness-kubeconfig']),
    'Choose one installed probe mode',
  );
  const request = projectedReader
    ? {
        attempt: values['reader-attempt'],
        witness: values['reader-witness'],
        clusterName: values['confirm-target'],
        account: JSON.parse(
          readFileSync(privateFile(values['reader-account'], 32 * 1024), 'utf8'),
        ),
        handoff: JSON.parse(
          readFileSync(privateFile(values['registered-handoff'], 256 * 1024), 'utf8'),
        ),
      }
    : networkRequest;
  const handoff = neutralClock
    ? readPrivateJson(values['registered-handoff'], 256 * 1024)
    : undefined;
  const targetName = values['confirm-target'];
  assert(
    /^[a-z0-9][a-z0-9-]{0,62}$/u.test(targetName) &&
      targetName ===
        (projectedReader
          ? request.handoff.target?.clusterName
          : request.target?.name) &&
      (!neutralClock || handoff.target?.clusterName === targetName),
    'Target confirmation differs',
  );
  const kubeconfig = privateFile(values.kubeconfig, 1024 * 1024);
  const witnessConfig = neutralClock
    ? privateFile(values['clock-witness-kubeconfig'], 1024 * 1024)
    : undefined;
  assert(
    !neutralClock || kubeconfig !== witnessConfig,
    'Use a separate witness kubeconfig',
  );
  const remainingTime = () =>
    Math.floor(
      (neutralClock ? neutralClockBudget : 300_000) - (performance.now() - started),
    );
  function stepTimeout() {
    if (!neutralClock) return 4_000;
    const remaining = remainingTime();
    assert(remaining > 0, 'Probe deadline expired');
    return Math.min(4_000, remaining);
  }
  const source = sourceIdentity(stepTimeout());
  let kubectlVersion;
  try {
    kubectlVersion = pinnedKubectl(stepTimeout());
  } catch {
    console.error('Select the exact pinned Kubernetes client on PATH.');
    process.exitCode = 1;
    return;
  }
  const cache = mkdtempSync(join(tmpdir(), 'fleetiq-minimal-network-kube-'));
  let receipt;
  try {
    const kubeFor = (configuration) => (args) => {
      const remaining = remainingTime();
      if (remaining <= 0) throw new Error('Probe deadline expired');
      return run(
        'kubectl',
        [
          '--kubeconfig',
          configuration,
          '--context',
          `kind-${targetName}`,
          '--cache-dir',
          cache,
          neutralClock
            ? `--request-timeout=${Math.min(7_000, remaining)}ms`
            : '--request-timeout=7s',
          ...args,
        ],
        {
          timeout: Math.min(8_000, remaining),
          ...(neutralClock ? { maxBuffer: 256 * 1024 } : {}),
        },
      );
    };
    const kube = kubeFor(kubeconfig);
    const witness = neutralClock ? kubeFor(witnessConfig) : undefined;
    if (neutralClock) {
      assert.deepEqual(
        clusterTls(kubeconfig, targetName, stepTimeout()),
        clusterTls(witnessConfig, targetName, stepTimeout()),
      );
      const expectedStatus = neutralClockStatusUsername(handoff.consumer);
      assert.equal(authenticatedUsername(kube), expectedStatus);
      assert.notEqual(authenticatedUsername(witness), expectedStatus);
    }
    receipt = projectedReader
      ? preflightProjectedReader(request, kube)
      : await qualifyMinimalNetwork(request, {
          kube,
          source,
          ...(neutralClock ? { handoff, witness, deadline: clockDeadline } : {}),
        });
    try {
      assert.deepEqual(sourceIdentity(stepTimeout()), source);
    } catch {
      if (projectedReader) throw new Error('Projected reader source changed');
      receipt.outcome = 'failed';
      receipt.reason = 'source identity changed or became unavailable during probe';
      if (neutralClock)
        receipt.projection = { state: 'unresolved', reason: 'source-unverified' };
    }
  } catch {
    receipt = projectedReader
      ? undefined
      : {
          format: neutralClock
            ? 'fleetiq-minimal-demo-neutral-clock.v1'
            : 'fleetiq-minimal-demo-network.v1',
          ...(neutralClock ? { phase: request.phase } : {}),
          source,
          checks: [],
          outcome: 'failed',
          reason: 'probe request could not be qualified',
        };
  } finally {
    const cleanup = { name: 'private-cache-cleanup', outcome: 'passed' };
    try {
      rmSync(cache, { recursive: true, force: true });
    } catch {
      cleanup.outcome = 'failed';
      if (projectedReader) {
        receipt = undefined;
      } else {
        receipt.outcome = 'failed';
        receipt.reason = 'private kubectl cache cleanup failed';
        if (neutralClock)
          receipt.projection = { state: 'unresolved', reason: 'cache-cleanup-failed' };
      }
    }
    if (!projectedReader) receipt.checks.push(cleanup);
  }
  if (projectedReader) {
    assert(
      receipt?.rebuildCurrentObserver?.tokenReview,
      'Projected reader preflight could not verify the registered target and reader account',
    );
    console.log(JSON.stringify(receipt, null, 2));
    return;
  }
  if (neutralClock && receipt.outcome !== 'passed' && !receipt.projection)
    receipt.projection = { state: 'unresolved', reason: 'probe-unavailable' };
  if (
    neutralClock &&
    remainingTime() <= 0 &&
    receipt.projection.state === 'qualified'
  ) {
    receipt.outcome = 'failed';
    receipt.projection = { state: 'unresolved', reason: 'deadline' };
  }
  if (request.phase === neutralGatewayPhase) {
    receipt.handoff =
      receipt.outcome === 'passed' &&
      receipt.stage === 'cleanup' &&
      receipt.comparisonPassed === true
        ? 'pending-listener-retirement'
        : 'blocked';
  }
  receipt.kubectlVersion = kubectlVersion;
  receipt.elapsedMilliseconds = Math.round(performance.now() - started);
  console.log(JSON.stringify(receipt, null, 2));
  if (receipt.outcome !== 'passed') process.exitCode = 1;
}

try {
  await main();
} catch {
  const projectedReader = process.argv.some(
    (arg) => arg === '--reader-attempt' || arg.startsWith('--reader-attempt='),
  );
  console.error(
    projectedReader
      ? 'Projected reader preflight refused the registered target or original account. Verify explicit target confirmation, metadata audit scope, private inputs and pinned tools.'
      : 'Minimal-demo network probe did not execute or produce a receipt. Verify explicit target confirmation, private inputs and pinned source.',
  );
  process.exitCode = 1;
}
