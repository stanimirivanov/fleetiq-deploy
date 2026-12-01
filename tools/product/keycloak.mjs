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
  expectedSnapshot,
  matchesPropertyReply,
  refreshBudgetMs,
  refreshCurrent,
} from './keycloak-refresh.mjs';
import { queryLifecycleSql, seedLifecycleObservation } from './lifecycle.mjs';

const baselineTimeoutMs = 90000;
const advanceTimeoutMs = 120000;
const lateReplyTimeoutMs = 20000;
const browserLifetimeMs =
  baselineTimeoutMs + advanceTimeoutMs + 3 * refreshBudgetMs + lateReplyTimeoutMs;

function privateBrowser(child, discard) {
  const lines = createInterface({ input: child.output, crlfDelay: Infinity });
  let receive;
  lines.on('line', (line) => {
    let reply = null;
    try {
      if (line.length <= 2048) reply = JSON.parse(line);
    } catch {
      // Invalid data is unavailable. The private line stays out of diagnostics.
    }
    if (receive) receive(reply);
    else discard(reply);
  });
  lines.on('close', () => receive?.(null));
  child.input.on('error', () => receive?.(null));
  child.output.on('error', () => receive?.(null));
  return (request, timeoutMs, signal, holdReply = false) =>
    new Promise((resolve) => {
      if (signal.aborted || lines.closed) return resolve(null);
      assert(!receive, 'Private browser already has a pending request');
      const abort = () => receive?.(null);
      receive = (reply) => {
        signal.removeEventListener('abort', abort);
        receive = undefined;
        resolve(reply);
      };
      signal.addEventListener('abort', abort, { once: true });
      child.input.write(`${JSON.stringify({ ...request, timeoutMs, holdReply })}\n`);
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
  const child = startBrowser({ timeout: browserLifetimeMs });
  let exitCode;
  try {
    const late = Promise.withResolvers();
    const readProperty = privateBrowser(child, (reply) => {
      late.resolve({ reply, arrivedAt: performance.now() });
    });
    const before = { refreshId: randomUUID(), attemptId, property: propertyPath };
    const baseline = await readProperty(
      before,
      refreshBudgetMs,
      AbortSignal.timeout(baselineTimeoutMs),
    );
    assert(
      matchesPropertyReply(before, baseline),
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
      { timeout: advanceTimeoutMs },
    );
    const refresh = (read = readProperty) =>
      refreshCurrent({
        attemptId,
        baseline: baseline.snapshot,
        observeJob: async (signal) => {
          await delay(350, undefined, { signal });
          return { attemptId, terminal: true, exitCode: 0 };
        },
        readProperty: read,
      });
    const assertVerified = (verdict, message) => {
      assert(
        verdict.execution.verdict === 'exited-zero' &&
          verdict.projection.verdict === 'verified' &&
          verdict.elapsedMs <= refreshBudgetMs,
        message,
      );
    };

    stage('on-time-protected-refresh');
    result.refresh = await refresh();
    assertVerified(result.refresh, 'On-time controlled refresh did not qualify');

    stage('timeout-protected-refresh');
    let delayedRequest;
    const began = performance.now();
    result.lateRefresh = await refresh((request, timeoutMs, signal) => {
      delayedRequest = request;
      return readProperty(request, timeoutMs, signal, true);
    });
    assert(
      isDeepStrictEqual(result.lateRefresh.execution, result.refresh.execution) &&
        result.lateRefresh.projection.verdict === 'unresolved' &&
        result.lateRefresh.projection.reason === 'property-timeout' &&
        result.lateRefresh.elapsedMs <= refreshBudgetMs,
      'Deadline did not preserve execution and report an unresolved projection',
    );
    const reported = structuredClone(result.lateRefresh);

    stage('discard-late-protected-reply');
    const wait = new AbortController();
    try {
      const dropped = await Promise.race([
        late.promise,
        child.exited.then(() => null),
        delay(lateReplyTimeoutMs, null, { signal: wait.signal }),
      ]);
      assert(
        dropped &&
          dropped.arrivedAt - began > refreshBudgetMs &&
          delayedRequest &&
          matchesPropertyReply(delayedRequest, dropped.reply) &&
          isDeepStrictEqual(dropped.reply.snapshot, expectedSnapshot),
        'A matching protected reply was not discarded after the host deadline',
      );
      result.lateReply = {
        elapsedMs: Math.ceil(dropped.arrivedAt - began),
        verdict: 'discarded',
      };
    } finally {
      wait.abort();
    }

    stage('fresh-same-attempt-refresh');
    result.recoveryRefresh = await refresh((request, timeoutMs, signal) => {
      assert(
        request.refreshId !== delayedRequest.refreshId &&
          request.attemptId === delayedRequest.attemptId &&
          request.property === delayedRequest.property,
        'Recovery must request fresh evidence for the original attempt and property',
      );
      return readProperty(request, timeoutMs, signal);
    });
    assertVerified(
      result.recoveryRefresh,
      'Fresh same-attempt refresh did not qualify',
    );
    assert(
      isDeepStrictEqual(result.lateRefresh, reported),
      'Late reply changed a previously reported result',
    );
  } finally {
    try {
      exitCode = await child.shutdown();
    } catch {
      exitCode = null;
    }
  }
  assert.equal(exitCode, 0, 'Private browser runner did not exit cleanly');
}
