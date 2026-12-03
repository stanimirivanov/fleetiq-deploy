import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { setTimeout } from 'node:timers/promises';
import { isDeepStrictEqual } from 'node:util';
import { consumerLabel, demoNamespaces } from './minimal-demo-network.mjs';
import { fixtureLabel, networkProbePod } from './minimal-demo-probe-pod.mjs';
import {
  digest,
  get,
  hash,
  image,
  inspectSources,
  objectName,
  uid,
} from './minimal-demo-probe-runtime.mjs';

export const neutralClockPhases = ['clock-neutral', 'clock-neutral-missing-sample'];
export const isNeutralClockPhase = (phase) => neutralClockPhases.includes(phase);
export const neutralClockBudget = 15_000;
const budgetTicks = BigInt(neutralClockBudget) * 1_000_000n;
const tick = /^[1-9][0-9]{0,19}$/u;
const offset = /^-?(?:0|[1-9][0-9]{0,18}):(?:0|[1-9][0-9]{0,8})$/u;
const registration = /^[a-z0-9]+(?:-[a-z0-9]+)*\/[a-z0-9]+(?:-[a-z0-9]+)*$/u;
const revision = /^[a-f0-9]{40}$/u;
const role = 'neutral-reader';
const podName = `network-probe-${role}`;
const statusName = 'network-probe-neutral-status';
const rbac = 'rbac.authorization.k8s.io';

const neutralReader = `import http.client, http.server, itertools, json, pathlib, sys, threading, time

path = '/.well-known/fleetiq-neutral-clock'
class NeutralEndpoint(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200 if self.path == path else 404)
        self.send_header('Content-Length', '0')
        self.end_headers()

    def log_message(self, *_):
        pass

class LoopbackServer(http.server.HTTPServer):
    def handle_error(self, *_):
        pass

def run():
    boot_id = pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip()
    offsets = pathlib.Path('/proc/self/timens_offsets').read_text().splitlines()
    seconds, nanos = next(line.split()[1:] for line in offsets if line.split()[0] == 'monotonic')
    server = LoopbackServer(('127.0.0.1', 0), NeutralEndpoint)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    for sequence in itertools.count(1):
        conn = http.client.HTTPConnection('127.0.0.1', server.server_port, timeout=1)
        try:
            conn.connect()
            dispatch = time.clock_gettime_ns(time.CLOCK_MONOTONIC)
            conn.request('GET', path)
            with conn.getresponse() as response:
                response.read(1)
                status = response.status
        finally:
            conn.close()
        completion = time.clock_gettime_ns(time.CLOCK_MONOTONIC)
        missing = sys.argv[1] == 'missing' and sequence > 1
        print(json.dumps({
            'sequence': sequence,
            'bootId': boot_id,
            'monotonicOffset': f'{seconds}:{nanos}',
            'dispatchTick': str(dispatch),
            'completionTick': None if missing else str(completion),
            'status': None if missing else status,
        }), flush=True)
        time.sleep(0.75)

try:
    run()
except Exception:
    sys.exit(1)`;

function exactKeys(object, keys) {
  return object && Object.keys(object).sort().join() === keys;
}

export function neutralClockFixtures(selection, phase, probeImage) {
  assert(exactKeys(selection, 'consumer'), 'Select only the reviewed consumer');
  const { apps: namespace } = demoNamespaces(selection.consumer);
  const pod = networkProbePod(selection.consumer, probeImage, {
    role,
    namespace,
    program: neutralReader,
  });
  pod.spec.containers[0].command.push(
    phase === 'clock-neutral' ? 'complete' : 'missing',
  );
  const metadata = { name: statusName, namespace, labels: fixtureLabel };
  return [
    pod,
    {
      apiVersion: 'v1',
      kind: 'ServiceAccount',
      metadata,
      automountServiceAccountToken: false,
    },
    {
      apiVersion: `${rbac}/v1`,
      kind: 'Role',
      metadata,
      rules: [
        {
          apiGroups: [''],
          resources: ['pods', 'pods/log'],
          resourceNames: [podName],
          verbs: ['get'],
        },
      ],
    },
    {
      apiVersion: `${rbac}/v1`,
      kind: 'RoleBinding',
      metadata,
      roleRef: { apiGroup: rbac, kind: 'Role', name: statusName },
      subjects: [{ kind: 'ServiceAccount', name: statusName, namespace }],
    },
  ];
}

export const hostMonotonicClock = {
  identity() {
    assert.equal(process.platform, 'linux');
    const bootId = readFileSync('/proc/sys/kernel/random/boot_id', 'utf8').trim();
    const offsets = readFileSync('/proc/self/timens_offsets', 'utf8');
    const monotonic = /^monotonic[ \t]+(-?[0-9]+)[ \t]+([0-9]+)[ \t]*$/mu.exec(offsets);
    assert(monotonic);
    return { bootId, monotonicOffset: `${monotonic[1]}:${monotonic[2]}` };
  },
  // On Linux the pinned Node version uses libuv's precise CLOCK_MONOTONIC.
  tick: () => process.hrtime.bigint(),
};

function verifyTarget(witness, target, binding, consumer, clock) {
  const system = get(witness, 'namespace', 'kube-system');
  const workerName = `${target.name}-worker`;
  const worker = get(witness, 'node', workerName);
  assert(
    system.metadata?.name === 'kube-system' &&
      system.metadata.uid === binding.kubeSystemUid &&
      !system.metadata.deletionTimestamp &&
      system.status?.phase === 'Active' &&
      worker.metadata?.name === workerName &&
      worker.metadata.uid === target.workerUid &&
      !worker.metadata.deletionTimestamp &&
      worker.metadata.labels?.[consumerLabel] === consumer &&
      worker.metadata.labels?.['k8s-infrastructure.io/role'] === 'worker' &&
      worker.status?.conditions?.some(
        ({ type, status }) => type === 'Ready' && status === 'True',
      ),
  );
  return worker.status.nodeInfo?.bootID === clock.bootId;
}

function readSamples(logs, clock, observedTick) {
  assert(Buffer.byteLength(logs) <= 32_768);
  return logs === ''
    ? []
    : logs.split('\n').map((line, index, lines) => {
        const sample = JSON.parse(line);
        assert(
          exactKeys(
            sample,
            'bootId,completionTick,dispatchTick,monotonicOffset,sequence,status',
          ) &&
            Number.isSafeInteger(sample.sequence) &&
            sample.sequence > 0 &&
            sample.bootId === clock.bootId &&
            sample.monotonicOffset === clock.monotonicOffset &&
            typeof sample.dispatchTick === 'string' &&
            tick.test(sample.dispatchTick) &&
            BigInt(sample.dispatchTick) < observedTick &&
            ((sample.completionTick === null && sample.status === null) ||
              (typeof sample.completionTick === 'string' &&
                tick.test(sample.completionTick) &&
                BigInt(sample.dispatchTick) < BigInt(sample.completionTick) &&
                BigInt(sample.completionTick) < observedTick &&
                sample.status === 200)),
        );
        if (index > 0) {
          const previous = JSON.parse(lines[index - 1]);
          assert(
            sample.sequence === previous.sequence + 1 &&
              BigInt(sample.dispatchTick) >
                BigInt(previous.completionTick ?? previous.dispatchTick),
          );
        }
        const { sequence, dispatchTick, completionTick, status } = sample;
        return { sequence, dispatchTick, completionTick, status };
      });
}

export async function qualifyNeutralClock(
  request,
  {
    kube,
    witness,
    handoff,
    source,
    clock = hostMonotonicClock,
    wait = () => setTimeout(250),
    deadline = clock.tick() + budgetTicks,
  },
) {
  const receipt = {
    format: 'fleetiq-minimal-demo-neutral-clock.v1',
    phase: request.phase,
    checks: [],
    outcome: 'failed',
    projection: { state: 'unresolved', reason: 'invalid-input' },
  };
  let reason = 'invalid-input';
  const withinBudget = () => clock.tick() < deadline;
  function verifyBudget() {
    reason = 'deadline';
    assert(withinBudget());
  }
  try {
    const { target, probe } = request;
    const binding = handoff?.target;
    assert(
      exactKeys(request, 'phase,probe,target') &&
        exactKeys(target, 'name,workerUid') &&
        objectName.test(target.name) &&
        uid.test(target.workerUid) &&
        exactKeys(probe, 'imageId,podUid,probeImage') &&
        uid.test(probe.podUid) &&
        digest.test(probe.imageId) &&
        image.test(probe.probeImage) &&
        handoff.outcome === 'qualified' &&
        handoff.profile === 'kind-recovery-qualification' &&
        handoff.context === `kind-${target.name}` &&
        revision.test(handoff.providerRevision) &&
        registration.test(binding?.registration) &&
        binding.clusterName === target.name &&
        uid.test(binding.kubeSystemUid) &&
        revision.test(source?.commit) &&
        digest.test(source?.fingerprint),
    );
    const selection = { consumer: handoff.consumer };
    const fixtures = neutralClockFixtures(selection, request.phase, probe.probeImage);
    const namespace = fixtures[0].metadata.namespace;
    Object.assign(receipt, {
      source: { commit: source.commit, fingerprint: source.fingerprint },
      target: {
        registration: binding.registration,
        clusterName: binding.clusterName,
        clusterUid: binding.kubeSystemUid,
        workerUid: target.workerUid,
        handoffDigest: hash(handoff),
      },
      reader: {
        namespace,
        name: podName,
        podUid: probe.podUid,
        imageId: probe.imageId,
      },
      fixture: hash(fixtures),
    });
    function verifyReader() {
      reason = 'reader-unverified';
      inspectSources(
        kube,
        { target, probes: { [role]: { ...probe, name: podName } } },
        fixtures,
        [role],
      );
    }
    reason = 'clock-unverified';
    const identity = clock.identity();
    assert(uid.test(identity.bootId) && offset.test(identity.monotonicOffset));
    function verifyWitness() {
      verifyBudget();
      reason = 'target-unverified';
      const sharedBoot = verifyTarget(
        witness,
        target,
        binding,
        selection.consumer,
        identity,
      );
      reason = 'clock-unverified';
      assert(sharedBoot && isDeepStrictEqual(clock.identity(), identity));
    }
    verifyWitness();
    receipt.clock = identity;
    function observe() {
      verifyBudget();
      verifyReader();
      let output, observedTick;
      try {
        output = kube([
          'get',
          '--raw',
          `/api/v1/namespaces/${namespace}/pods/${podName}/log?container=probe&tailLines=60&limitBytes=32768`,
        ]);
        observedTick = clock.tick();
      } catch {
        reason = 'logs-unavailable';
      }
      const logFailure = reason === 'logs-unavailable';
      verifyReader();
      reason = 'logs-unavailable';
      assert(!logFailure);
      verifyBudget();
      reason = 'log-evidence-unverified';
      return readSamples(output, identity, observedTick);
    }

    // Only the neutral proof substitutes a verified reader observation for terminal-state verification.
    let initial = observe();
    while (!initial.length && withinBudget()) {
      await wait();
      initial = observe();
    }
    const cutoff = clock.tick();
    reason = 'sample-missing';
    const before = initial.at(-1);
    const baseline = initial.findLast(({ status }) => status === 200);
    assert(before && baseline);
    receipt.baseline = baseline;
    receipt.cutoffTick = String(cutoff);
    receipt.before = before;
    while (withinBudget()) {
      const samples = observe();
      reason = 'sample-missing';
      const anchor = samples.findIndex(({ sequence }) => sequence === before.sequence);
      assert(anchor >= 0);
      reason = 'log-evidence-unverified';
      assert(isDeepStrictEqual(samples[anchor], before));
      const eligibleIndex = samples.findIndex(
        ({ dispatchTick }) => BigInt(dispatchTick) > cutoff,
      );
      if (eligibleIndex > anchor) {
        const eligible = samples[eligibleIndex];
        receipt.before = samples[eligibleIndex - 1];
        receipt.after = eligible;
        reason = 'sample-missing';
        assert(eligible.status === 200);
        verifyWitness();
        verifyBudget();
        receipt.outcome = 'passed';
        receipt.projection = { state: 'qualified', reason: 'post-cutoff-neutral-get' };
        return receipt;
      }
      await wait();
    }
    reason = 'sample-missing';
  } catch {
    // Never return child diagnostics or unvalidated log bytes.
  }
  receipt.projection.reason = reason;
  return receipt;
}
