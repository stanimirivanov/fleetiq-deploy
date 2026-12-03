import assert from 'node:assert/strict';
import test from 'node:test';
import { minimalDemoProbeFixtures } from '../manifests/minimal-demo-fixtures.mjs';
import { qualifyMinimalNetwork } from '../manifests/minimal-demo-probe.mjs';

const uid = (index) => `00000000-0000-0000-0000-00000000000${index}`;
const bootId = uid(5);
const probeImage = `registry.invalid/probe@sha256:${'a'.repeat(64)}`;
const targetName = 'neutral-sandbox';
const namespace = 'neutral-apps';
const podName = 'network-probe-neutral-reader';
const source = { commit: 'a'.repeat(40), fingerprint: `sha256:${'b'.repeat(64)}` };
const handoff = {
  outcome: 'qualified',
  profile: 'kind-recovery-qualification',
  providerRevision: 'c'.repeat(40),
  context: `kind-${targetName}`,
  consumer: 'neutral',
  target: {
    registration: 'deploy/neutral',
    clusterName: targetName,
    kubeSystemUid: uid(1),
  },
};
const clock = {
  identity: () => ({ bootId, monotonicOffset: '0:0' }),
};
const entry = (sequence, dispatchTick, completionTick) => ({
  sequence,
  bootId,
  monotonicOffset: '0:0',
  dispatchTick: String(dispatchTick),
  completionTick: String(completionTick),
  status: 200,
});

test('neutral clock renders only exact-name Pod and log GET permission for its status account', () => {
  const name = 'network-probe-neutral-status';
  for (const phase of ['clock-neutral', 'clock-neutral-missing-sample']) {
    const fixtures = minimalDemoProbeFixtures(
      { consumer: 'neutral' },
      phase,
      probeImage,
    );
    assert.deepEqual(fixtures.map(({ kind }) => kind).sort(), [
      'Pod',
      'Role',
      'RoleBinding',
      'ServiceAccount',
    ]);
    const pod = fixtures.find(({ kind }) => kind === 'Pod');
    const account = fixtures.find(({ kind }) => kind === 'ServiceAccount');
    const role = fixtures.find(({ kind }) => kind === 'Role');
    const binding = fixtures.find(({ kind }) => kind === 'RoleBinding');
    assert.equal(pod.metadata.name, podName);
    assert.equal(pod.metadata.namespace, namespace);
    for (const resource of [account, role, binding]) {
      assert.equal(resource.metadata.name, name);
      assert.equal(resource.metadata.namespace, namespace);
    }
    assert.equal(account.automountServiceAccountToken, false);
    assert.deepEqual(role.rules, [
      {
        apiGroups: [''],
        resources: ['pods', 'pods/log'],
        resourceNames: [podName],
        verbs: ['get'],
      },
    ]);
    assert.deepEqual(binding.roleRef, {
      apiGroup: 'rbac.authorization.k8s.io',
      kind: 'Role',
      name,
    });
    assert.deepEqual(binding.subjects, [{ kind: 'ServiceAccount', name, namespace }]);
  }
});

function response(args) {
  if (args[1] === 'namespace' && args[2] === 'kube-system') {
    return JSON.stringify({
      metadata: { name: 'kube-system', uid: uid(1) },
      status: { phase: 'Active' },
    });
  }
  assert.deepEqual(args, ['get', 'node', `${targetName}-worker`, '-o', 'json']);
  return JSON.stringify({
    metadata: {
      name: `${targetName}-worker`,
      uid: uid(2),
      labels: {
        'k8s-infrastructure.io/consumer': 'neutral',
        'k8s-infrastructure.io/role': 'worker',
      },
    },
    status: {
      conditions: [{ type: 'Ready', status: 'True' }],
      addresses: [{ type: 'InternalIP', address: '172.18.0.4' }],
      nodeInfo: { bootID: bootId },
    },
  });
}

async function observe({
  phase = 'clock-neutral',
  snapshots = [[entry(1, 100, 110)], [entry(1, 100, 110), entry(2, 300, 310)]],
  replacementAt = null,
  expectedWorkerBoot = bootId,
  failLogs = false,
} = {}) {
  const request = {
    phase,
    target: { name: targetName, workerUid: uid(2) },
    probe: { podUid: uid(3), probeImage, imageId: `sha256:${'d'.repeat(64)}` },
  };
  const template = minimalDemoProbeFixtures(
    { consumer: 'neutral' },
    phase,
    probeImage,
  ).find(({ kind }) => kind === 'Pod');
  const calls = [];
  let logs = 0;
  let podReads = 0;
  let now = 150n;
  const kube = (args) => {
    if (args[1] === '--raw') {
      calls.push('logs');
      assert.deepEqual(args, [
        'get',
        '--raw',
        `/api/v1/namespaces/${namespace}/pods/${podName}/log?container=probe&tailLines=60&limitBytes=32768`,
      ]);
      if (failLogs) throw new Error('redacted private diagnostic');
      const snapshot = snapshots[Math.min(logs, snapshots.length - 1)];
      now += logs === 0 ? 50n : 150n;
      logs += 1;
      return snapshot.map((item) => JSON.stringify(item)).join('\n');
    }
    calls.push('pod');
    assert.deepEqual(args, [
      '--namespace',
      namespace,
      'get',
      'pod',
      podName,
      '-o',
      'json',
    ]);
    podReads += 1;
    return JSON.stringify({
      ...template,
      metadata: {
        ...template.metadata,
        uid: podReads >= replacementAt && replacementAt ? uid(4) : uid(3),
      },
      spec: { ...template.spec, nodeName: `${targetName}-worker` },
      status: {
        podIP: '10.244.1.8',
        conditions: [{ type: 'Ready', status: 'True' }],
        containerStatuses: [{ ready: true, imageID: request.probe.imageId }],
      },
    });
  };
  const witness = (args) => {
    const item = JSON.parse(response(args));
    if (item.status.nodeInfo) item.status.nodeInfo.bootID = expectedWorkerBoot;
    return JSON.stringify(item);
  };
  const receipt = await qualifyMinimalNetwork(request, {
    kube,
    witness,
    handoff,
    source,
    clock: { ...clock, tick: () => now },
    wait: () => {
      now += 1_000_000_000n;
    },
  });
  return { receipt, calls };
}

test('the existing network probe picks the first contiguous GET dispatched after the neutral terminal cutoff', async () => {
  const { receipt, calls } = await observe();
  assert.equal(receipt.outcome, 'passed');
  assert.equal(receipt.projection.state, 'qualified');
  assert.equal(receipt.cutoffTick, '200');
  assert.deepEqual(receipt.before, {
    sequence: 1,
    dispatchTick: '100',
    completionTick: '110',
    status: 200,
  });
  assert.deepEqual(receipt.after, {
    sequence: 2,
    dispatchTick: '300',
    completionTick: '310',
    status: 200,
  });
  assert.deepEqual(calls, ['pod', 'logs', 'pod', 'pod', 'logs', 'pod']);
});

test('the first eligible GET with a missing outcome stays unresolved even when a later GET completed', async () => {
  const before = entry(1, 100, 110);
  const missing = { ...entry(2, 220, 230), completionTick: null, status: null };
  const { receipt } = await observe({
    phase: 'clock-neutral-missing-sample',
    snapshots: [[before], [before, missing, entry(3, 300, 310)]],
  });
  assert.equal(receipt.outcome, 'failed');
  assert.deepEqual(receipt.projection, {
    state: 'unresolved',
    reason: 'sample-missing',
  });
  assert.deepEqual(receipt.after, {
    sequence: 2,
    dispatchTick: '220',
    completionTick: null,
    status: null,
  });
});

test('same-name reader replacement defeats logs even when the log content otherwise qualifies', async () => {
  const { receipt, calls } = await observe({ replacementAt: 3 });
  assert.deepEqual(receipt.projection, {
    state: 'unresolved',
    reason: 'reader-unverified',
  });
  assert.equal(receipt.after, undefined);
  assert.deepEqual(calls, ['pod', 'logs', 'pod', 'pod']);
  const inFlight = await observe({ replacementAt: 4 });
  assert.deepEqual(inFlight.receipt.projection, {
    state: 'unresolved',
    reason: 'reader-unverified',
  });
  assert.equal(inFlight.receipt.after, undefined);
  assert.deepEqual(inFlight.calls, ['pod', 'logs', 'pod', 'pod', 'logs', 'pod']);
});

test('a different worker boot or time namespace cannot qualify the host and Pod ticks', async () => {
  const worker = await observe({ expectedWorkerBoot: uid(6) });
  assert.deepEqual(worker.receipt.projection, {
    state: 'unresolved',
    reason: 'clock-unverified',
  });
  assert.deepEqual(worker.calls, []);
  const pod = await observe({
    snapshots: [[{ ...entry(1, 100, 110), monotonicOffset: '1:0' }]],
  });
  assert.deepEqual(pod.receipt.projection, {
    state: 'unresolved',
    reason: 'log-evidence-unverified',
  });
  assert.deepEqual(pod.calls, ['pod', 'logs', 'pod']);
});

test('denied or unavailable logs are never copied into the private receipt', async () => {
  const { receipt, calls } = await observe({ failLogs: true });
  assert.deepEqual(receipt.projection, {
    state: 'unresolved',
    reason: 'logs-unavailable',
  });
  assert.doesNotMatch(JSON.stringify(receipt), /private diagnostic/u);
  assert.deepEqual(calls, ['pod', 'logs', 'pod']);
});

test('a dispatch at the cutoff is ineligible and a gap after it leaves the verdict unresolved', async () => {
  const before = entry(1, 100, 110);
  const equal = entry(2, 200, 201);
  const { receipt } = await observe({
    snapshots: [[before], [before, equal, entry(4, 300, 310)]],
  });
  assert.deepEqual(receipt.projection, {
    state: 'unresolved',
    reason: 'log-evidence-unverified',
  });
  assert.equal(receipt.after, undefined);
  const available = await observe({
    snapshots: [[before], [before, equal, entry(3, 300, 310)]],
  });
  assert.equal(available.receipt.before.sequence, 2);
  assert.equal(available.receipt.after.sequence, 3);
});
