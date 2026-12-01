import assert from 'node:assert/strict';
import test from 'node:test';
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
      assert.equal(remaining, 13000);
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
  assert.deepEqual(verdict, {
    elapsedMs: 2500,
    execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
    projection: { verdict: 'verified', reason: 'expected-snapshot-change' },
  });
});

test('a snapshot verified at the deadline leaves the projection unresolved', async () => {
  let time = 0;
  const verdict = await refreshCurrent({
    attemptId: 'original',
    baseline,
    now: () => time,
    observeJob: async () => ({ attemptId: 'original', terminal: true, exitCode: 0 }),
    readProperty: async (request) => ({
      ...request,
      get snapshot() {
        time = 15000;
        return snapshot;
      },
    }),
  });
  assert.deepEqual(verdict, {
    elapsedMs: 15000,
    execution: { verdict: 'exited-zero', reason: 'controlled-terminal-job' },
    projection: { verdict: 'unresolved', reason: 'property-timeout' },
  });
});
