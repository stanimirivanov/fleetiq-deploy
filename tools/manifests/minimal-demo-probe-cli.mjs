import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { lstatSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { parseArgs } from 'node:util';
import { root, run } from '../process.mjs';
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

function sourceIdentity() {
  const hash = createHash('sha256');
  for (const file of [
    'package.json',
    'tools/git-diagnostics.mjs',
    'tools/manifests/minimal-demo-fixtures.mjs',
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
    commit: run('git', ['rev-parse', 'HEAD'], { timeout: 4_000 }),
    fingerprint: `sha256:${hash.digest('hex')}`,
  };
}

function pinnedKubectl() {
  const { kubernetes } = JSON.parse(
    readFileSync(join(root, 'tools/manifests/tools.lock.json'), 'utf8'),
  );
  const { clientVersion } = JSON.parse(
    run('kubectl', ['version', '--client', '-o', 'json'], { timeout: 4_000 }),
  );
  assert(clientVersion?.gitVersion === `v${kubernetes}`);
  return clientVersion.gitVersion;
}

function main() {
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
    },
  });
  assert(
    values.execute && values['confirm-target'],
    'Installed probe needs explicit execution and target confirmation',
  );
  const projectedReader = Boolean(values['reader-attempt']);
  assert(
    projectedReader
      ? !values.request &&
          values['reader-account'] &&
          values['reader-witness'] &&
          values['registered-handoff']
      : !values['reader-account'] &&
          !values['reader-witness'] &&
          !values['registered-handoff'],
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
    : JSON.parse(readFileSync(privateFile(values.request, 32 * 1024), 'utf8'));
  const targetName = values['confirm-target'];
  assert(
    /^[a-z0-9][a-z0-9-]{0,62}$/u.test(targetName) &&
      targetName ===
        (projectedReader ? request.handoff.target?.clusterName : request.target?.name),
    'Target confirmation differs',
  );
  const kubeconfig = privateFile(values.kubeconfig, 1024 * 1024);
  const source = sourceIdentity();
  let kubectlVersion;
  try {
    kubectlVersion = pinnedKubectl();
  } catch {
    console.error('Select the exact pinned Kubernetes client on PATH.');
    process.exitCode = 1;
    return;
  }
  const cache = mkdtempSync(join(tmpdir(), 'fleetiq-minimal-network-kube-'));
  const started = performance.now();
  let receipt;
  try {
    const kube = (args) => {
      const remaining = Math.floor(300_000 - (performance.now() - started));
      if (remaining <= 0) throw new Error('Probe deadline expired');
      return run(
        'kubectl',
        [
          '--kubeconfig',
          kubeconfig,
          '--context',
          `kind-${targetName}`,
          '--cache-dir',
          cache,
          '--request-timeout=7s',
          ...args,
        ],
        { timeout: Math.min(8_000, remaining) },
      );
    };
    receipt = projectedReader
      ? preflightProjectedReader(request, kube)
      : qualifyMinimalNetwork(request, { kube, source });
    try {
      assert.deepEqual(sourceIdentity(), source);
    } catch {
      if (projectedReader) throw new Error('Projected reader source changed');
      receipt.outcome = 'failed';
      receipt.reason = 'source identity changed or became unavailable during probe';
    }
  } catch {
    receipt = projectedReader
      ? undefined
      : {
          format: 'fleetiq-minimal-demo-network.v1',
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
  main();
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
