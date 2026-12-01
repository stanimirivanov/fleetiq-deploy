import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { createInterface } from 'node:readline';
import { setTimeout as delay } from 'node:timers/promises';
import { isDeepStrictEqual } from 'node:util';
import {
  keycloakSubject,
  propertyPath,
  reviewedProperty,
} from '../../local/qualification/product/keycloak-contract.mjs';
import {
  expectedBaseline,
  refreshBudgetMs,
  refreshCurrent,
} from './keycloak-refresh.mjs';
import { queryLifecycleSql, seedLifecycleObservation } from './lifecycle.mjs';

function privateBrowser(child) {
  const lines = createInterface({ input: child.output, crlfDelay: Infinity });
  let receive;
  lines.on('line', (line) => receive?.(line));
  lines.on('close', () => receive?.(null));
  child.input.on('error', () => receive?.(null));
  child.output.on('error', () => receive?.(null));
  return (request, timeoutMs, signal) =>
    new Promise((resolve) => {
      if (signal.aborted || lines.closed) return resolve(null);
      assert(!receive, 'Private browser already has a pending request');
      const abort = () => receive?.(null);
      receive = (line) => {
        signal.removeEventListener('abort', abort);
        receive = undefined;
        try {
          resolve(line && line.length <= 2048 ? JSON.parse(line) : null);
        } catch {
          resolve(null);
        }
      };
      signal.addEventListener('abort', abort, { once: true });
      child.input.write(`${JSON.stringify({ ...request, timeoutMs })}\n`);
    });
}

async function prepareSnapshots(compose, owned) {
  seedLifecycleObservation(compose, false);
  seedLifecycleObservation(compose, true);
  owned();
  compose(['up', '-d', '--no-deps', 'semantic']);
  const deadline = performance.now() + 90000;
  for (;;) {
    const count = queryLifecycleSql(
      compose,
      "SELECT count(*) FROM history.asset_property_changes WHERE tenant_id='tenant-lifecycle'",
    );
    if (count === '2') break;
    assert(performance.now() < deadline, 'Synthetic observations were not interpreted');
    await delay(500);
  }
  owned();
  compose(['stop', 'semantic']);
}

/** Qualification driver for one authorized Playwright page and one controlled attempt. */
export async function qualifyKeycloakScenario({
  compose,
  startBrowser,
  owned,
  stage,
  result,
}) {
  stage('prepare-published-backend-launcher');
  compose(['run', '--rm', '--no-deps', '-T', 'release-launcher']);
  owned();
  stage('start-keycloak');
  compose(['up', '-d', '--no-deps', 'issuer']);
  stage('verify-canonical-https-discovery');
  compose(
    [
      'run',
      '--rm',
      '--no-deps',
      '-T',
      'browser',
      'local/qualification/product/keycloak-discovery.mjs',
    ],
    { timeout: 135000 },
  );
  owned();
  stage('initialize-disposable-schema');
  compose(['up', '-d', '--wait', '--wait-timeout', '120', 'postgres'], {
    timeout: 180000,
  });
  owned();
  compose(['run', '--rm', '--no-deps', '-T', 'backend', 'migrate'], {
    timeout: 120000,
  });
  owned();
  stage('start-trusted-services');
  compose(
    ['up', '-d', '--wait', '--wait-timeout', '240', 'postgres', 'backend', 'edge'],
    { timeout: 300000 },
  );
  owned();
  stage('bootstrap-fixture-actor-and-property');
  compose([
    'run',
    '--rm',
    '--no-deps',
    '-T',
    '-e',
    'FLEETIQ_BOOTSTRAP_ACTOR_ID=operator-a',
    '-e',
    'FLEETIQ_BOOTSTRAP_AUTHORITY_ID=qualification-oidc',
    '-e',
    `FLEETIQ_BOOTSTRAP_EXTERNAL_SUBJECT=${keycloakSubject}`,
    'backend',
    'bootstrap-platform-operator',
    '--check-schema',
  ]);
  owned();
  await prepareSnapshots(compose, owned);
  stage('authorized-browser-baseline');
  const attemptId = randomUUID();
  const child = startBrowser();
  const readProperty = privateBrowser(child);
  try {
    const before = { refreshId: randomUUID(), attemptId, property: propertyPath };
    const baseline = await readProperty(
      before,
      refreshBudgetMs,
      AbortSignal.timeout(90000),
    );
    assert(
      baseline && Object.keys(before).every((key) => baseline[key] === before[key]),
      'Authorized browser baseline did not arrive',
    );
    assert(
      isDeepStrictEqual(baseline.snapshot, expectedBaseline),
      'Protected baseline did not match the reviewed fixture',
    );

    stage('advance-disposable-projection');
    // Prepare the expected product state outside the read-only timed refresh.
    owned();
    compose(
      [
        'run',
        '--rm',
        '--no-deps',
        '-T',
        '-e',
        `FLEETIQ_PROJECTION_REBUILD_TENANT=${reviewedProperty.tenant}`,
        'backend',
        'rebuild-current',
      ],
      { timeout: 120000 },
    );
    stage('on-time-protected-refresh');
    result.refresh = await refreshCurrent({
      attemptId,
      baseline: baseline.snapshot,
      observeJob: async (signal) => {
        await delay(350, undefined, { signal });
        return { attemptId, terminal: true, exitCode: 0 };
      },
      readProperty,
    });
    assert(
      result.refresh.execution.verdict === 'exited-zero' &&
        result.refresh.projection.verdict === 'verified' &&
        result.refresh.elapsedMs <= refreshBudgetMs,
      'On-time controlled refresh did not qualify',
    );
  } finally {
    assert.equal(
      await child.shutdown(),
      0,
      'Private browser runner did not exit cleanly',
    );
  }
}
