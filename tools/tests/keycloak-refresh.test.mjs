import assert from 'node:assert/strict';
import { PassThrough } from 'node:stream';
import test from 'node:test';
import { qualifyKeycloakScenario } from '../product/keycloak.mjs';
import { refreshCurrent } from '../product/keycloak-refresh.mjs';

const baseline = {
  generation: '1',
  revision: '0',
  processedCount: '0',
  pending: true,
  winner: null,
};
const winner = {
  value: '222',
  eventAtMs: '2000',
  messageId: 'new',
  deviceAssetId: 'device',
  endpointId: 'main',
  signalId: 'voltage',
  packageId: 'vendor.fixture',
  packageVersion: '1',
  bindingId: 'voltage',
  bindingRevision: '1',
};
const snapshot = {
  generation: '2',
  revision: '1',
  processedCount: '2',
  pending: false,
  winner,
};

test('a fresh exact-property read reports projection and execution under one host budget', async () => {
  const property =
    '/api/v1/tenants/tenant-lifecycle/assets/asset/properties/electrical.voltage/versions/1/current';
  let time = 0;
  let observed = false;
  let browserBudget;
  const verdict = await refreshCurrent({
    attemptId: 'original',
    baseline,
    now: () => time,
    observeJob: async () => {
      time += 2000;
      observed = true;
      return { attemptId: 'original', terminal: true, exitCode: 0 };
    },
    readProperty: async (request, remaining) => {
      assert(observed);
      browserBudget = remaining;
      assert.equal(request.attemptId, 'original');
      assert.equal(request.property, property);
      assert(request.refreshId);
      time += 500;
      return {
        ...request,
        snapshot,
      };
    },
  });
  assert.equal(browserBudget, 12500);
  assert.deepEqual(verdict, {
    elapsedMs: 2500,
    execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
    projection: { verdict: 'verified', reason: 'expected-snapshot-change' },
  });
});

test('a snapshot verified at the evidence cutoff leaves the projection unresolved', async () => {
  let time = 0;
  const verdict = await refreshCurrent({
    attemptId: 'original',
    baseline,
    now: () => time,
    observeJob: async () => ({ attemptId: 'original', terminal: true, exitCode: 0 }),
    readProperty: async (request) => ({
      ...request,
      get snapshot() {
        time = 14500;
        return snapshot;
      },
    }),
  });
  assert.deepEqual(verdict, {
    elapsedMs: 14500,
    execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
    projection: { verdict: 'unresolved', reason: 'property-timeout' },
  });
});

test('a remaining fraction of a millisecond cannot start a protected read', async () => {
  let time = 0;
  let readStarted = false;
  const verdict = await refreshCurrent({
    attemptId: 'original',
    baseline,
    now: () => time,
    observeJob: async () => {
      time = 14499.5;
      return { attemptId: 'original', terminal: true, exitCode: 0 };
    },
    readProperty: async () => {
      readStarted = true;
      return null;
    },
  });
  assert.equal(readStarted, false);
  assert.deepEqual(verdict, {
    elapsedMs: 14500,
    execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
    projection: { verdict: 'unresolved', reason: 'property-timeout' },
  });
});

test('a pending read times out before 15 seconds and the same attempt recovers with a fresh reply', async (t) => {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'] });
  const refresh = (readProperty) =>
    refreshCurrent({
      attemptId: 'original',
      baseline,
      now: Date.now,
      observeJob: async () => {
        await new Promise((resolve) => setTimeout(resolve, 2000));
        return { attemptId: 'original', terminal: true, exitCode: 0 };
      },
      readProperty,
    });
  const started = Promise.withResolvers();
  const late = Promise.withResolvers();
  const first = refresh((request) => {
    started.resolve(request);
    return late.promise;
  });
  t.mock.timers.tick(2000);
  const request = await started.promise;
  let timeout;
  first.then((verdict) => {
    timeout = verdict;
  });

  t.mock.timers.tick(12499);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(timeout, undefined);

  t.mock.timers.tick(1);
  await new Promise((resolve) => setImmediate(resolve));
  assert(timeout, 'Host refresh did not report before the deadline');
  assert.deepEqual(timeout.execution, {
    verdict: 'exited-zero',
    reason: 'controlled-terminal-job',
  });
  assert.deepEqual(timeout.projection, {
    verdict: 'unresolved',
    reason: 'property-timeout',
  });
  assert.equal(timeout.elapsedMs, 14500);

  const reported = structuredClone(timeout);
  t.mock.timers.tick(501);
  late.resolve({ ...request, snapshot });
  const resumed = refresh(async (fresh) => {
    assert.notEqual(fresh.refreshId, request.refreshId);
    assert.equal(fresh.attemptId, request.attemptId);
    assert.equal(fresh.property, request.property);
    return { ...fresh, snapshot };
  });
  t.mock.timers.tick(2000);
  const recovery = await resumed;
  assert.deepEqual(timeout, reported);
  assert.deepEqual(recovery.execution, reported.execution);
  assert.deepEqual(recovery.projection, {
    verdict: 'verified',
    reason: 'expected-snapshot-change',
  });
});

for (const [label, mismatchedFields] of [
  ['a stale refresh', { refreshId: '4bfddc2a-f662-4583-a133-04f7ad845581' }],
  ['a different attempt', { attemptId: 'another-attempt' }],
  [
    'a different property version',
    {
      property:
        '/api/v1/tenants/tenant-lifecycle/assets/asset/properties/electrical.voltage/versions/2/current',
    },
  ],
]) {
  test(`a reply for ${label} preserves execution and leaves projection unresolved`, async () => {
    const verdict = await refreshCurrent({
      attemptId: 'original',
      baseline,
      now: () => 0,
      observeJob: async () => ({ attemptId: 'original', terminal: true, exitCode: 0 }),
      readProperty: async (request) => ({ ...request, ...mismatchedFields, snapshot }),
    });
    assert.deepEqual(verdict, {
      elapsedMs: 0,
      execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
      projection: { verdict: 'unresolved', reason: 'property-reply-mismatch' },
    });
  });
}

test('forced browser shutdown preserves the original qualification failure', async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const exited = Promise.withResolvers();
  input.once('data', () => output.write('null\n'));
  let browserLifetime;
  let shutDown = false;
  await assert.rejects(
    qualifyKeycloakScenario({
      compose: (args) => (args.includes('-Atc') ? '2' : ''),
      startBrowser: (options) => {
        browserLifetime = options?.timeout;
        return {
          input,
          output,
          exited: exited.promise,
          shutdown: () => {
            shutDown = true;
            input.end();
            output.end();
            exited.resolve(null);
            return exited.promise;
          },
        };
      },
      owned: () => {},
      stage: () => {},
      result: {},
    }),
    { message: 'Authorized browser baseline did not arrive' },
  );
  assert(shutDown);
  assert.equal(browserLifetime, 275000);
});
