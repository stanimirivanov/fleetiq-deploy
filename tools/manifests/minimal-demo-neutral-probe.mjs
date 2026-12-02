import { createHash, X509Certificate } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';
import { minimalDemoProbeFixtures } from './minimal-demo-fixtures.mjs';
import {
  consumerLabel,
  demoNamespaces,
  gatewayPort,
  namespaceLabel,
} from './minimal-demo-network.mjs';
import {
  neutralBackendPort,
  neutralGatewayCandidatePhase,
  neutralGatewayHost,
  neutralGatewayPath,
  neutralGatewayPhase,
  neutralGatewayResponse,
  neutralRoles,
} from './minimal-demo-neutral-gateway.mjs';
import {
  digest,
  get,
  hash,
  includesLabels,
  inspectPolicyInventory,
  inspectService,
  inspectSources,
  inspectWorker,
  objectName,
  probeConnectivity,
  requireCheck,
  same,
  uid,
} from './minimal-demo-probe-runtime.mjs';

const format = 'fleetiq-minimal-demo-neutral-gateway.v1';
const revision = /^[a-f0-9]{40}$/u;
const [client, peer, backend] = neutralRoles;
const endings = {
  baseline: ['recovery'],
  interrupted: ['baseline'],
  recovery: ['interrupted'],
  candidate: ['baseline'],
  rollback: ['candidate'],
  cleanup: ['rollback'],
};

function exactKeys(object, keys) {
  return object && Object.keys(object).sort().join() === keys;
}

function trustedCertificate(pem) {
  requireCheck(
    typeof pem === 'string' &&
      pem.length <= 8_192 &&
      /^-----BEGIN CERTIFICATE-----\r?\n(?:[A-Za-z0-9+/=]+\r?\n)+-----END CERTIFICATE-----\r?\n?$/u.test(
        pem,
      ),
    'select one reviewed public CA certificate',
  );
  const cert = new X509Certificate(pem);
  requireCheck(cert.ca, 'select one reviewed public CA certificate');
  return {
    pem: cert.toString(),
    fingerprint: `sha256:${createHash('sha256').update(cert.raw).digest('hex')}`,
  };
}

function stageTransition(stage, previous, binding) {
  if (stage === 'baseline' && previous === undefined) return [];
  requireCheck(
    previous?.format === format &&
      previous.binding === binding &&
      digest.test(previous.fixtureIncarnation) &&
      Array.isArray(previous.history) &&
      previous.history.length > 0 &&
      previous.history.length <= 20 &&
      previous.history.every((item) => Object.hasOwn(endings, item)) &&
      previous.history.at(-1) === previous.stage &&
      endings[stage].includes(previous.stage) &&
      (previous.outcome === 'passed' ||
        (stage === 'rollback' && previous.outcome === 'failed')),
    'prior stage receipt is missing, failed or belongs to a different comparison',
  );
  if (stage === 'candidate')
    requireCheck(
      previous.history.slice(-4).join() === 'baseline,interrupted,recovery,baseline',
      'verify interruption recovery and repeat the baseline before the candidate',
    );
  return previous.history;
}

const kinds = {
  Namespace: 'namespace',
  Pod: 'pod',
  Service: 'service',
  ServiceAccount: 'serviceaccount',
  CiliumNetworkPolicy: 'ciliumnetworkpolicies.cilium.io',
  Gateway: 'gateways.gateway.networking.k8s.io',
  HTTPRoute: 'httproutes.gateway.networking.k8s.io',
};

function owned(item, expected) {
  const { name, namespace, labels } = expected.metadata;
  requireCheck(
    item.metadata?.name === name &&
      item.metadata.namespace === namespace &&
      !item.metadata.deletionTimestamp &&
      uid.test(item.metadata.uid) &&
      includesLabels(item.metadata, labels),
    'neutral fixture object is absent, foreign or deleting',
  );
  return item.metadata.uid;
}

function condition(conditions, type, generation) {
  return conditions?.some(
    (entry) =>
      entry.type === type &&
      entry.status === 'True' &&
      entry.observedGeneration === generation,
  );
}

function inspectListener(kube, gateway, route) {
  const identities = {};
  for (const resource of [gateway, route]) {
    const { name, namespace } = resource.metadata;
    const item = get(kube, kinds[resource.kind], name, namespace);
    identities[name] = owned(item, resource);
    same(item.spec, resource.spec, 'installed neutral Gateway or route differs');
    const generation = item.metadata.generation;
    requireCheck(
      Number.isInteger(generation) && generation > 0,
      'neutral listener generation unavailable',
    );
    if (resource.kind === 'Gateway') {
      const status = item.status;
      const listener = status?.listeners?.find(({ name }) => name === 'https');
      requireCheck(
        condition(status?.conditions, 'Accepted', generation) &&
          condition(status?.conditions, 'Programmed', generation) &&
          listener?.attachedRoutes === 1 &&
          condition(listener.conditions, 'Accepted', generation) &&
          condition(listener.conditions, 'Programmed', generation) &&
          condition(listener.conditions, 'ResolvedRefs', generation),
        'canonical Gateway listener is unready or has a different route inventory',
      );
    } else {
      const status = item.status?.parents;
      const parent = status?.[0];
      requireCheck(
        status?.length === 1 &&
          parent.controllerName === 'io.cilium/gateway-controller' &&
          isDeepStrictEqual(parent.parentRef, route.spec.parentRefs[0]) &&
          condition(parent.conditions, 'Accepted', generation) &&
          condition(parent.conditions, 'ResolvedRefs', generation),
        'neutral route is unready or attached to a different listener',
      );
    }
    identities[`${name}-generation`] = generation;
  }
  return identities;
}

function inspectTarget(kube, request, apps) {
  const { target, selection } = request;
  for (const [name, expected] of [
    ['kube-system', target.clusterUid],
    [apps, target.appsUid],
  ]) {
    const { metadata, status } = get(kube, 'namespace', name);
    requireCheck(
      metadata?.name === name &&
        metadata.uid === expected &&
        !metadata.deletionTimestamp &&
        status?.phase === 'Active' &&
        includesLabels(metadata, {
          [namespaceLabel]: name,
          ...(name === apps
            ? {
                [consumerLabel]: selection.consumer,
                'pod-security.kubernetes.io/enforce': 'baseline',
                'pod-security.kubernetes.io/enforce-version': 'v1.35',
              }
            : {}),
        }),
      'neutral target cluster or apps namespace incarnation differs',
    );
  }
  return inspectWorker(kube, request);
}

function inspectFixture(kube, request, fixture, policies, apps) {
  const workerAddress = inspectTarget(kube, request, apps);
  const namespace = fixture.find(({ kind }) => kind === 'Namespace');
  const observedNamespace = get(kube, kinds.Namespace, namespace.metadata.name);
  const gatewayNamespaceUid = owned(observedNamespace, namespace);
  requireCheck(
    observedNamespace.status?.phase === 'Active',
    'neutral Gateway namespace is unready',
  );
  const policyUids = inspectPolicyInventory(kube, policies, [
    apps,
    namespace.metadata.name,
  ]);
  requireCheck(
    Object.values(policyUids).every((value) => uid.test(value)),
    'policy UID unavailable',
  );
  const accounts = fixture.filter(({ kind }) => kind === 'ServiceAccount');
  const accountUids = accounts.map((expected) => {
    const item = get(kube, kinds.ServiceAccount, expected.metadata.name, apps);
    requireCheck(
      item.automountServiceAccountToken === false &&
        !item.secrets?.length &&
        !item.imagePullSecrets?.length,
      'neutral fixture ServiceAccount must be tokenless',
    );
    return owned(item, expected);
  });
  const sources = inspectSources(kube, request, fixture, [backend]);
  const service = fixture.find(({ kind }) => kind === 'Service');
  const route = fixture.find(({ kind }) => kind === 'HTTPRoute');
  const gateway = fixture.find(({ kind }) => kind === 'Gateway');
  const routes = inspectService(kube, {
    namespace: apps,
    name: service.metadata.name,
    labels: service.spec.selector,
    servicePort: neutralBackendPort,
    podPort: neutralBackendPort,
    exact: service,
  });
  requireCheck(
    uid.test(routes.service.uid) &&
      routes.endpoints.length === 1 &&
      routes.endpoints[0].uid === request.probes[backend].podUid &&
      routes.endpoints[0].address === sources[backend].address,
    'neutral Service did not resolve to the reviewed ready backend Pod',
  );
  const listener = inspectListener(kube, gateway, route);
  return {
    workerAddress,
    gatewayNamespaceUid,
    policyUids,
    accountUids,
    sources,
    routes,
    listener,
  };
}

function requireCleanup(kube, request, fixture, apps) {
  inspectTarget(kube, request, apps);
  for (const {
    kind,
    metadata: { name, namespace },
  } of fixture) {
    // Deleting the dedicated namespace withdraws its RoleBinding along with its resources.
    if (kind === 'Gateway') continue;
    requireCheck(
      kube([
        ...(namespace ? ['--namespace', namespace] : []),
        'get',
        kinds[kind],
        name,
        '--ignore-not-found',
        '-o',
        'json',
      ]) === '',
      'neutral fixture object remains after cleanup',
    );
  }
  const service = fixture.find(({ kind }) => kind === 'Service');
  const slices = JSON.parse(
    kube([
      '--namespace',
      apps,
      'get',
      'endpointslices.discovery.k8s.io',
      '-l',
      `kubernetes.io/service-name=${service.metadata.name}`,
      '-o',
      'json',
    ]),
  );
  same(slices.items.length, 0, 'neutral backend EndpointSlices remain after cleanup');
  inspectTarget(kube, request, apps);
}

function connectionsFor(request, snapshot, certificate, kube) {
  const connectivity = probeConnectivity(kube);
  function safely(probe, fallback) {
    try {
      return probe();
    } catch {
      return fallback;
    }
  }
  function trustedHttps(role) {
    return safely(
      () => {
        const { status, envoy, fixture } = connectivity.httpsNeutral(
          snapshot.sources[role],
          { address: snapshot.workerAddress, port: gatewayPort },
          neutralGatewayHost,
          request.selection.publicPort,
          certificate.pem,
          neutralGatewayPath,
          neutralGatewayResponse,
        );
        return {
          status:
            Number.isInteger(status) && status >= 100 && status <= 599 ? status : null,
          envoy: envoy === true,
          fixture: fixture === true,
        };
      },
      { status: null, envoy: false, fixture: false },
    );
  }
  function direct(destination) {
    function probe(role) {
      return safely(() => {
        const outcome = connectivity.connect(snapshot.sources[role], destination);
        return ['connected', 'timeout'].includes(outcome) ? outcome : 'unavailable';
      }, 'unavailable');
    }
    return { before: probe(peer), client: probe(client), after: probe(peer) };
  }
  const gatewayPeer = trustedHttps(peer);
  const gatewayClient = trustedHttps(client);
  const directService = direct(snapshot.routes.service);
  const directPod = direct(snapshot.routes.endpoints[0]);
  return { gatewayPeer, gatewayClient, directService, directPod };
}

export function qualifyNeutralGateway(request, { kube, source }) {
  const { stage, selection, target, provider, probeImage, probes, previous } = request;
  const evidence = {
    format,
    phase: neutralGatewayPhase,
    checks: [],
    outcome: 'failed',
    handoff: 'blocked',
  };
  function record(name, check) {
    const entry = { name, outcome: 'failed' };
    evidence.checks.push(entry);
    const result = check();
    entry.outcome = 'passed';
    return result;
  }

  try {
    requireCheck(
      exactKeys(
        request,
        previous === undefined
          ? 'caCertificate,phase,probeImage,probes,provider,selection,stage,target'
          : 'caCertificate,phase,previous,probeImage,probes,provider,selection,stage,target',
      ) &&
        Object.hasOwn(endings, stage) &&
        exactKeys(target, 'appsUid,clusterUid,name,workerUid') &&
        objectName.test(target.name) &&
        target.name.length <= 56 &&
        [target.appsUid, target.clusterUid, target.workerUid].every((value) =>
          uid.test(value),
        ) &&
        exactKeys(provider, 'cilium,handoffDigest,revision') &&
        provider.cilium === '1.20.3' &&
        revision.test(provider.revision) &&
        digest.test(provider.handoffDigest) &&
        revision.test(source?.commit) &&
        digest.test(source?.fingerprint),
      'select the reviewed registered target, provider revision and neutral stage',
    );
    requireCheck(
      exactKeys(probes, [...neutralRoles].sort().join()) &&
        neutralRoles.every((role) => {
          const pod = probes[role];
          return (
            exactKeys(pod, 'imageId,name,podUid,probeImage') &&
            pod.name === `network-probe-${role}` &&
            pod.probeImage === probeImage &&
            uid.test(pod.podUid) &&
            digest.test(pod.imageId)
          );
        }) &&
        new Set(Object.values(probes).map(({ podUid }) => podUid)).size ===
          neutralRoles.length,
      'select the three exact neutral fixture Pods and their running image digests',
    );

    const certificate = trustedCertificate(request.caCertificate);
    const fixture = minimalDemoProbeFixtures(
      selection,
      neutralGatewayPhase,
      probeImage,
    );
    const [candidate] = minimalDemoProbeFixtures(
      selection,
      neutralGatewayCandidatePhase,
      probeImage,
    );
    const { apps } = demoNamespaces(selection.consumer);
    const renderDigests = Object.fromEntries(
      [...fixture, candidate].map((item) => [
        `${item.kind}/${item.metadata.name}${item === candidate ? '/candidate' : ''}`,
        hash(item),
      ]),
    );
    const binding = hash({
      source,
      target,
      provider,
      selection,
      probes,
      renderDigests,
      caFingerprint: certificate.fingerprint,
    });
    Object.assign(evidence, {
      stage,
      source,
      target,
      provider,
      selection,
      probes,
      renderDigests,
      binding,
      caFingerprint: certificate.fingerprint,
    });
    evidence.history = [
      ...record('previous-stage', () => stageTransition(stage, previous, binding)),
      stage,
    ];
    if (previous) evidence.fixtureIncarnation = previous.fixtureIncarnation;

    if (stage === 'cleanup') {
      record('neutral-fixture-api-cleanup', () =>
        requireCleanup(kube, request, fixture, apps),
      );
      evidence.comparisonPassed = previous.comparisonPassed === true;
      evidence.outcome = 'passed';
      return evidence;
    }
    const candidateInstalled = ['candidate', 'interrupted'].includes(stage);
    const policies = fixture
      .filter(({ kind }) => kind === 'CiliumNetworkPolicy')
      .map((item) =>
        candidateInstalled && item.metadata.name === candidate.metadata.name
          ? candidate
          : item,
      );
    const snapshot = record('verified-target-fixture-policy-and-listener', () =>
      inspectFixture(kube, request, fixture, policies, apps),
    );
    const incarnation = hash(snapshot);
    if (previous)
      record('same-fixture-incarnation', () =>
        same(
          incarnation,
          previous.fixtureIncarnation,
          'neutral target, listener, policy or endpoint incarnation changed',
        ),
      );
    evidence.fixtureIncarnation = incarnation;
    if (stage !== 'interrupted') {
      const observed = connectionsFor(request, snapshot, certificate, kube);
      const { gatewayPeer, gatewayClient, directService, directPod } = observed;
      evidence.connections = {
        gatewayPeer: gatewayPeer.status,
        gatewayClient: gatewayClient.status,
        directService,
        directPod,
      };
      record('stable-target-fixture-policy-and-listener', () =>
        same(
          inspectFixture(kube, request, fixture, policies, apps),
          snapshot,
          'neutral fixture changed during the probe',
        ),
      );
      record('working-gateway-peer', () =>
        requireCheck(
          gatewayPeer.status === 200 && gatewayPeer.fixture,
          'neutral HTTPS listener or backend positive control failed',
        ),
      );
      record('gateway-client-verdict', () =>
        requireCheck(
          stage === 'candidate'
            ? gatewayClient.status === 200 && gatewayClient.fixture
            : gatewayClient.status === 403 && gatewayClient.envoy,
          stage === 'candidate'
            ? 'candidate did not reach the neutral backend through verified HTTPS'
            : 'listener-only client did not receive Envoy HTTP 403',
        ),
      );
      for (const [name, direct] of [
        ['service', directService],
        ['pod', directPod],
      ]) {
        record(`direct-${name}-denial`, () => {
          requireCheck(
            direct.before === 'connected' && direct.after === 'connected',
            'direct positive peer did not connect on both sides of the client probe',
          );
          requireCheck(
            direct.client !== 'connected',
            'neutral client made a forbidden direct connection',
          );
          requireCheck(
            direct.client === 'timeout',
            'neutral direct denial was not observed',
          );
        });
      }
    }
    evidence.comparisonPassed =
      stage === 'candidate' ||
      (stage === 'rollback' &&
        previous.comparisonPassed === true &&
        previous.outcome === 'passed');
    evidence.outcome = 'passed';
  } catch (error) {
    const prefix = 'Minimal-demo network probe: ';
    evidence.reason =
      error.code === 'ERR_ASSERTION' && error.message.startsWith(prefix)
        ? error.message.slice(prefix.length)
        : 'neutral target inspection or probe command unavailable';
  }
  return evidence;
}
