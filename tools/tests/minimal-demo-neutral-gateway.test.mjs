import assert from 'node:assert/strict';
import test from 'node:test';
import { rootCertificates } from 'node:tls';
import { minimalDemoProbeFixtures } from '../manifests/minimal-demo-fixtures.mjs';

import { qualifyMinimalNetwork } from '../manifests/minimal-demo-probe.mjs';

const selection = {
  consumer: 'qual-gateway-179',
  gatewayCertificateName: 'neutral-tls',
  publicPort: 18463,
};
const image = `registry.invalid/probe@sha256:${'a'.repeat(64)}`;

test('the neutral candidate changes only the client backend egress rule', () => {
  const baseline = minimalDemoProbeFixtures(selection, 'gateway-neutral', image);
  const candidate = minimalDemoProbeFixtures(
    selection,
    'gateway-neutral-candidate',
    image,
  );
  assert.equal(candidate.length, 1);
  const [policy] = candidate;
  assert.equal(policy.kind, 'CiliumNetworkPolicy');
  assert.equal(policy.metadata.namespace, 'qual-gateway-179-apps');
  assert.equal(policy.metadata.name, 'network-probe-neutral-client');
  const previous = baseline.find(
    ({ kind, metadata }) =>
      kind === 'CiliumNetworkPolicy' && metadata.name === policy.metadata.name,
  );
  const addition = policy.spec.egress.pop();
  assert.deepEqual(policy, previous);
  assert.deepEqual(addition, {
    toEndpoints: [
      {
        matchLabels: {
          'k8s:io.kubernetes.pod.namespace': 'qual-gateway-179-apps',
          'app.kubernetes.io/name': 'network-probe-neutral-backend',
          'io.cilium.k8s.policy.serviceaccount': 'network-probe-neutral-backend',
        },
        matchExpressions: [
          { key: 'k8s-infrastructure.io/demo-routine', operator: 'DoesNotExist' },
        ],
      },
    ],
    toPorts: [{ ports: [{ port: '8080', protocol: 'TCP' }] }],
  });
  const gateway = baseline.find(({ kind }) => kind === 'Gateway');
  assert.equal(gateway.metadata.namespace, 'qual-gateway-179-gateway');
  assert.deepEqual(
    gateway.spec.listeners.map(({ name, protocol, port, hostname }) => [
      name,
      protocol,
      port,
      hostname,
    ]),
    [['https', 'HTTPS', 8443, 'fleet.local.test']],
  );
  assert.ok(
    baseline
      .filter(({ kind }) => kind === 'Pod')
      .every(
        ({ spec }) => spec.automountServiceAccountToken === false && !spec.volumes,
      ),
  );
});

const source = { commit: 'a'.repeat(40), fingerprint: `sha256:${'b'.repeat(64)}` };
const u = (value) => `00000000-0000-0000-0000-${String(value).padStart(12, '0')}`;
const imageId = `sha256:${'b'.repeat(64)}`;
const apps = `${selection.consumer}-apps`;
const _gatewaySpace = `${selection.consumer}-gateway`;
const target = {
  name: 'fleetiq-gateway-179',
  clusterUid: u(1),
  appsUid: u(2),
  workerUid: u(3),
};
const worker = `${target.name}-worker`;
const consumerLabel = 'k8s-infrastructure.io/consumer';
const roleLabel = 'k8s-infrastructure.io/role';
const namespaceLabel = 'kubernetes.io/metadata.name';
const workerAddress = '172.18.0.4';
const serviceAddress = '10.0.0.7';
const backendAddress = '10.1.0.3';
const backendName = 'network-probe-neutral-backend';

function comparison(options = {}) {
  const calls = [];
  const selectionObjects = minimalDemoProbeFixtures(
    selection,
    'gateway-neutral',
    image,
  );
  const candidatePolicy = minimalDemoProbeFixtures(
    selection,
    'gateway-neutral-candidate',
    image,
  )[0];
  const indexes = new Map([
    ['Namespace', 'namespace'],
    ['Pod', 'pod'],
    ['Service', 'service'],
    ['ServiceAccount', 'serviceaccount'],
    ['Gateway', 'gateways.gateway.networking.k8s.io'],
    ['HTTPRoute', 'httproutes.gateway.networking.k8s.io'],
    ['CiliumNetworkPolicy', 'ciliumnetworkpolicies.cilium.io'],
  ]);
  const expected = {};
  const nodeReady = [{ type: 'Ready', status: 'True' }];
  const healthy = (...types) =>
    types.map((type) => ({ type, status: 'True', observedGeneration: 1 }));
  const probeNames = new Map();
  const items = selectionObjects.map((resource, index) => {
    const item = structuredClone(resource);
    const { metadata, kind } = item;
    metadata.uid = u(index + 11);
    if (kind === 'Pod') {
      const role = metadata.name.replace('network-probe-', '');
      const address =
        role === 'neutral-backend' ? backendAddress : `10.1.0.${10 + index}`;
      item.spec.nodeName = worker;
      item.status = {
        conditions: nodeReady,
        podIP: address,
        containerStatuses: [{ ready: true, imageID: imageId }],
      };
      expected[role] = {
        name: metadata.name,
        podUid: metadata.uid,
        probeImage: image,
        imageId,
      };
      probeNames.set(metadata.name, role);
    } else if (kind === 'Namespace') {
      metadata.labels[namespaceLabel] = metadata.name;
      item.status = { phase: 'Active' };
    } else if (kind === 'Gateway') {
      metadata.generation = 1;
      item.status = {
        conditions: healthy('Accepted', 'Programmed'),
        listeners: [
          {
            name: 'https',
            attachedRoutes: 1,
            conditions: healthy('Accepted', 'Programmed', 'ResolvedRefs'),
          },
        ],
      };
    } else if (kind === 'HTTPRoute') {
      metadata.generation = 1;
      item.status = {
        parents: [
          {
            controllerName: 'io.cilium/gateway-controller',
            parentRef: item.spec.parentRefs[0],
            conditions: healthy('Accepted', 'ResolvedRefs'),
          },
        ],
      };
    } else if (kind === 'Service') {
      Object.assign(item.spec, {
        clusterIP: serviceAddress,
        clusterIPs: [serviceAddress],
      });
    }
    return item;
  });
  const service = items.find(({ kind }) => kind === 'Service');
  const servers = [workerAddress, serviceAddress, backendAddress];
  let stage;
  function kube(args) {
    calls.push([...args]);
    const [scope, namespace, command, kind, name] =
      args[0] === '--namespace' ? args : ['--namespace', undefined, ...args];
    assert.equal(scope, '--namespace');
    if (command === 'auth') return 'yes';
    if (command === 'exec') {
      const role = probeNames.get(kind);
      assert.ok(['neutral-client', 'neutral-peer'].includes(role));
      const [op, address] = args.slice(12);
      assert.ok(servers.includes(address));
      if (op === 'https-neutral') {
        const status = role === 'neutral-peer' || stage === 'candidate' ? 200 : 403;
        return JSON.stringify({ status, envoy: true, fixture: status === 200 });
      }
      assert.equal(op, 'connect');
      return (role === 'neutral-peer' && !options.failedControl) ||
        (role === 'neutral-client' && options.directBypass)
        ? 'connected'
        : 'timeout';
    }
    assert.equal(command, 'get');
    if (stage === 'cleanup' && kind === 'gateways.gateway.networking.k8s.io')
      throw new Error('Forbidden after deleting the Gateway namespace and RoleBinding');
    const active =
      stage === 'cleanup'
        ? items.filter(
            ({ kind }) => options.gatewayNamespaceRemains && kind === 'Namespace',
          )
        : items;
    if (kind === 'namespace' && ['kube-system', apps].includes(name)) {
      return JSON.stringify({
        metadata: {
          name,
          uid:
            name === apps
              ? target.appsUid
              : options.wrongCluster
                ? u(300)
                : target.clusterUid,
          labels: {
            [namespaceLabel]: name,
            [consumerLabel]: selection.consumer,
            'pod-security.kubernetes.io/enforce': 'baseline',
            'pod-security.kubernetes.io/enforce-version': 'v1.35',
          },
        },
        status: { phase: 'Active' },
      });
    }
    if (kind === 'node')
      return JSON.stringify({
        metadata: {
          name: worker,
          uid: target.workerUid,
          labels: { [consumerLabel]: selection.consumer, [roleLabel]: 'worker' },
        },
        status: {
          addresses: [{ type: 'InternalIP', address: workerAddress }],
          conditions: nodeReady,
        },
      });
    if (kind === 'endpointslices.discovery.k8s.io')
      return JSON.stringify({
        items:
          stage === 'cleanup'
            ? []
            : [
                {
                  metadata: {
                    namespace: apps,
                    ownerReferences: [
                      { kind: 'Service', name: backendName, uid: service.metadata.uid },
                    ],
                  },
                  addressType: 'IPv4',
                  ports: [{ port: 8080, protocol: 'TCP' }],
                  endpoints: [
                    {
                      addresses: [backendAddress],
                      conditions: { ready: true },
                      targetRef: {
                        kind: 'Pod',
                        namespace: apps,
                        name: backendName,
                        uid: expected['neutral-backend'].podUid,
                      },
                    },
                  ],
                },
              ],
      });
    const types = kind === 'services' ? 'service' : kind;
    const matches = active
      .filter(
        ({ kind, metadata }) =>
          indexes.get(kind) === types && metadata.namespace === namespace,
      )
      .map((item) => {
        if (
          item.kind !== 'CiliumNetworkPolicy' ||
          item.metadata.name !== candidatePolicy.metadata.name
        )
          return item;
        if (!['interrupted', 'candidate'].includes(stage)) return item;
        const spec = structuredClone(candidatePolicy.spec);
        if (stage === 'candidate') {
          if (options.broadening === 'source') spec.endpointSelector.matchLabels = {};
          if (options.broadening === 'destination')
            spec.egress[1].toEndpoints[0].matchLabels = {};
          if (options.broadening === 'port')
            spec.egress[1].toPorts[0].ports[0].port = '8081';
        }
        return { ...item, spec };
      });
    if (name && !name.startsWith('-')) {
      const item = matches.find(({ metadata }) => metadata.name === name);
      return item ? JSON.stringify(item) : '';
    }
    return JSON.stringify({ items: matches });
  }
  const base = {
    phase: 'gateway-neutral',
    selection,
    target,
    probeImage: image,
    probes: expected,
    caCertificate: rootCertificates[0],
    provider: { revision: 'c'.repeat(40), cilium: '1.20.3', handoffDigest: imageId },
  };
  return {
    calls,
    run(nextStage, prior) {
      stage = nextStage;
      return qualifyMinimalNetwork(
        { ...base, stage, ...(prior ? { previous: prior } : {}) },
        { kube, source },
      );
    },
  };
}

test('passing neutral fixture cleanup still requires private worker listener retirement evidence', () => {
  const model = comparison();
  let previous;
  for (const stage of [
    'baseline',
    'interrupted',
    'recovery',
    'baseline',
    'candidate',
    'rollback',
    'cleanup',
  ]) {
    previous = model.run(stage, previous);
    assert.equal(previous.outcome, 'passed', JSON.stringify(previous));
    assert.equal(previous.stage, stage);
    if (stage === 'candidate')
      assert.deepEqual(previous.connections, {
        gatewayPeer: 200,
        gatewayClient: 200,
        directService: { before: 'connected', client: 'timeout', after: 'connected' },
        directPod: { before: 'connected', client: 'timeout', after: 'connected' },
      });
  }
  assert.equal(previous.comparisonPassed, true);
  assert.equal(previous.handoff, 'blocked');
  assert.equal(previous.target.clusterUid, target.clusterUid);
  assert.doesNotMatch(
    JSON.stringify(previous),
    /172\.18\.0\.4|10\.1\.0\.3|BEGIN CERTIFICATE/,
  );
  assert.ok(
    model.calls.every(
      (args) => args[0] === 'get' || ['get', 'auth', 'exec'].includes(args[2]),
    ),
  );
});

function repeatBaseline(model) {
  let previous;
  for (const stage of ['baseline', 'interrupted', 'recovery', 'baseline']) {
    previous = model.run(stage, previous);
    assert.equal(previous.outcome, 'passed', JSON.stringify(previous));
  }
  return previous;
}

test('neutral cleanup is blocked while the dedicated Gateway namespace remains', () => {
  const model = comparison({ gatewayNamespaceRemains: true });
  const candidate = model.run('candidate', repeatBaseline(model));
  const rollback = model.run('rollback', candidate);
  const cleanup = model.run('cleanup', rollback);
  assert.equal(cleanup.outcome, 'failed');
  assert.match(cleanup.reason, /fixture object remains/);
  assert.equal(cleanup.handoff, 'blocked');
});

test('rehearsal refuses unpaired denials and a successful direct client connection blocks handoff', () => {
  const options = {};
  const model = comparison(options);
  const initial = model.run('baseline');
  assert.match(model.run('candidate', initial).reason, /interruption recovery/);
  const baseline = repeatBaseline(model);
  options.directBypass = true;
  const failedCandidate = model.run('candidate', baseline);
  assert.equal(failedCandidate.outcome, 'failed');
  assert.match(failedCandidate.reason, /forbidden direct connection/);
  assert.deepEqual(failedCandidate.connections.directService, {
    before: 'connected',
    client: 'connected',
    after: 'connected',
  });
  assert.equal(failedCandidate.handoff, 'blocked');
  options.directBypass = false;
  const restored = model.run('rollback', failedCandidate);
  assert.equal(restored.outcome, 'passed', JSON.stringify(restored));
  const cleanup = model.run('cleanup', restored);
  assert.equal(cleanup.outcome, 'passed', JSON.stringify(cleanup));
  assert.equal(cleanup.handoff, 'blocked');

  options.failedControl = true;
  const control = model.run('baseline');
  assert.equal(control.outcome, 'failed');
  assert.match(control.reason, /positive peer/);
});

test('same-name resources on a replaced cluster and broader candidate policies fail before exec', () => {
  const wrongTarget = comparison({ wrongCluster: true });
  assert.match(
    wrongTarget.run('baseline').reason,
    /cluster or apps namespace incarnation/,
  );
  assert.ok(wrongTarget.calls.every((args) => !args.includes('exec')));

  for (const broadening of ['source', 'destination', 'port']) {
    const policy = comparison({ broadening });
    const baseline = repeatBaseline(policy);
    const count = policy.calls.length;
    const candidate = policy.run('candidate', baseline);
    assert.match(candidate.reason, /installed policy rules differ/);
    assert.ok(policy.calls.slice(count).every((args) => !args.includes('exec')));
  }
});
