import assert from 'node:assert/strict';
import { isDeepStrictEqual } from 'node:util';
import {
  fixtureLabel,
  foreignNamespace,
  minimalDemoProbeFixtures,
} from './minimal-demo-fixtures.mjs';
import {
  additionalDatabaseRoles,
  admittedIPv4,
  cnpgControlPort,
  consumerLabel,
  demoNamespaces,
  demoProbePhases,
  demoProbeRoles,
  demoProbeRoutes,
  dns,
  foreignProbePort,
  gatewayPort,
  ingestionService,
  issuerPort,
  minimalDemoResources,
  namespaceLabel,
  postgresPort,
  routineLabel,
} from './minimal-demo-network.mjs';
import {
  isNeutralClockPhase,
  qualifyNeutralClock,
} from './minimal-demo-neutral-clock.mjs';

import { neutralGatewayPhase } from './minimal-demo-neutral-gateway.mjs';
import { qualifyNeutralGateway } from './minimal-demo-neutral-probe.mjs';
import {
  digest,
  get,
  hash,
  hostname,
  image,
  includesLabels,
  inspectPolicyInventory,
  inspectService,
  inspectSources,
  inspectWorker,
  isPrivate,
  objectName,
  probeConnectivity,
  requireCheck,
  same,
  uid,
} from './minimal-demo-probe-runtime.mjs';

const registeredKindTarget = /^[a-z0-9]+(?:-[a-z0-9]+)*\/[a-z0-9]+(?:-[a-z0-9]+)*$/u;

/** Only treat a timeout from a functioning source as denial, with a listening witness on both sides. */
function checkRoute(
  name,
  allowed,
  blocked,
  { service, endpoints, serviceKind = 'service', endpointKind = 'pod' },
  { connect },
  record,
) {
  for (const [index, destination] of [service, ...endpoints].entries()) {
    record(
      index === 0 ? `${name}-${serviceKind}` : `${name}-${endpointKind}-${index}`,
      () => {
        for (const source of allowed)
          requireCheck(
            connect(source, destination) === 'connected',
            'required connection failed',
          );
        for (const source of blocked)
          requireCheck(
            connect(source, destination) === 'timeout',
            'forbidden connection was not observed to time out',
          );
        if (blocked.length)
          requireCheck(
            connect(allowed[0], destination) === 'connected',
            'positive connection witness was lost',
          );
      },
    );
  }
}

export function checkIngestionRoute(sources, route, connectivity, record) {
  record('ingestion-dns', () => {
    const answers = connectivity.lookup(sources.simulator, ingestionService);
    requireCheck(
      answers.length > 0 &&
        answers.every(
          (address) => admittedIPv4(address) && address === route.service.address,
        ),
      'DNS must return only the admitted, observed ingestion ClusterIP',
    );
  });
  checkRoute(
    'ingestion',
    [sources.simulator],
    [sources.other, sources.foreign],
    route,
    connectivity,
    record,
  );
}

function validateRequest(request) {
  const { selection, target, phase, candidate, issuerHostname, issuerWitness, probes } =
    request;
  const entries = (value, keys) => value && Object.keys(value).sort().join() === keys;
  requireCheck(
    entries(
      request,
      phase === 'services'
        ? 'candidate,issuerHostname,issuerWitness,phase,probes,selection,target'
        : 'candidate,phase,probes,selection,target',
    ) &&
      entries(target, 'name,namespaceUids,workerUid') &&
      entries(target.namespaceUids, 'apps,data,foreign,support,system'),
    'unexpected request or target fields',
  );
  const desired = minimalDemoResources(selection);
  const spaces = demoNamespaces(selection.consumer);
  requireCheck(
    target?.name === `${selection.consumer}-local` &&
      uid.test(target.workerUid) &&
      ['apps', 'data', 'support', 'system', 'foreign'].every((name) =>
        uid.test(target.namespaceUids?.[name]),
      ),
    'select the exact target incarnation and all five namespace UIDs',
  );
  requireCheck(
    demoProbePhases.includes(phase) && digest.test(candidate),
    'select a reviewed candidate and supported probe phase',
  );
  requireCheck(
    phase !== 'services' ||
      (typeof issuerHostname === 'string' &&
        issuerHostname.length <= 253 &&
        hostname.test(issuerHostname) &&
        entries(issuerWitness, 'certificate,response') &&
        digest.test(issuerWitness.certificate) &&
        digest.test(issuerWitness.response)),
    'select the canonical issuer DNS hostname and reviewed HTTPS witness digests',
  );
  const required = demoProbeRoles(phase);
  same(
    Object.keys(probes ?? {}).sort(),
    required.toSorted(),
    'probe source inventory differs from the selected phase',
  );
  for (const probe of Object.values(probes)) {
    requireCheck(
      entries(probe, 'imageId,name,podUid,probeImage'),
      'unexpected probe fields',
    );
    const { name, podUid, probeImage, imageId } = probe;
    requireCheck(
      objectName.test(name) &&
        uid.test(podUid) &&
        image.test(probeImage) &&
        digest.test(imageId),
      'each probe needs an exact name, Pod UID, immutable image reference and observed image digest',
    );
  }
  same(
    new Set(Object.values(probes).map(({ podUid }) => podUid)).size,
    required.length,
    'probe Pod UIDs must be distinct',
  );
  const images = new Set(Object.values(probes).map(({ probeImage }) => probeImage));
  same(images.size, 1, 'select one immutable image reference for the fixture bundle');
  const fixtures = minimalDemoProbeFixtures(
    selection,
    phase,
    images.values().next().value,
  );
  return { desired, spaces, foreign: foreignNamespace(selection.consumer), fixtures };
}

function inspectTarget(kube, request, spaces, foreign) {
  const { target, selection } = request;
  const namespaces = { ...spaces, foreign, system: 'kube-system' };
  for (const [key, name] of Object.entries(namespaces)) {
    const observed = get(kube, 'namespace', name);
    requireCheck(
      observed.metadata.name === name &&
        observed.metadata.uid === target.namespaceUids[key] &&
        !observed.metadata.deletionTimestamp &&
        observed.status?.phase === 'Active' &&
        includesLabels(observed.metadata, { [namespaceLabel]: name }),
      'namespace incarnation or ownership differs',
    );
    if (key in spaces)
      requireCheck(
        includesLabels(observed.metadata, {
          [consumerLabel]: selection.consumer,
          'pod-security.kubernetes.io/enforce': 'baseline',
          'pod-security.kubernetes.io/enforce-version': 'v1.35',
        }),
        'workload namespace is outside the reviewed delegation',
      );
    if (key === 'foreign')
      requireCheck(
        !observed.metadata.labels?.[consumerLabel] &&
          includesLabels(observed.metadata, fixtureLabel),
        'foreign witness namespace is not the isolated, owned fixture',
      );
  }
  return inspectWorker(kube, request);
}

function inspectPolicy(kube, desired, spaces, foreign) {
  inspectPolicyInventory(kube, desired, [...Object.values(spaces), foreign]);
  const config = get(kube, 'configmap', 'fleetiq-ingest-tcp-network', spaces.apps);
  const expected = desired.find(({ kind }) => kind === 'ConfigMap');
  same(config.data, expected.data, 'installed ingestion Pod bind contract differs');
  requireCheck(
    config.metadata.namespace === spaces.apps &&
      config.metadata.name === expected.metadata.name &&
      !Object.hasOwn(config.metadata.labels ?? {}, routineLabel) &&
      !config.metadata.deletionTimestamp,
    'ingestion bind ConfigMap is not owned',
  );
}

function inspectRoutes(kube, spaces, desired, phase) {
  return Object.fromEntries(
    Object.entries(demoProbeRoutes(phase, spaces)).map(([role, route]) => [
      role,
      inspectService(kube, {
        ...route,
        ...(role === 'ingestion'
          ? { exact: desired.find(({ kind }) => kind === 'Service') }
          : {}),
      }),
    ]),
  );
}

function inspectDns(kube) {
  const { metadata, spec } = get(kube, 'service', 'kube-dns', 'kube-system');
  requireCheck(
    metadata?.name === 'kube-dns' &&
      metadata.namespace === 'kube-system' &&
      uid.test(metadata.uid) &&
      !metadata.deletionTimestamp &&
      includesLabels({ labels: spec?.selector }, dns) &&
      spec.type === 'ClusterIP' &&
      isPrivate(spec.clusterIP) &&
      isDeepStrictEqual(spec.clusterIPs, [spec.clusterIP]) &&
      isDeepStrictEqual(spec.ipFamilies, ['IPv4']) &&
      spec.ports?.some(({ port, protocol }) => port === 53 && protocol === 'TCP'),
    'CoreDNS TCP Service identity differs',
  );
  return { address: spec.clusterIP, port: 53, uid: metadata.uid };
}

function checkCoreDns(sources, destination, { connect }, record) {
  record('coredns-tcp', () => {
    for (const [role, source] of Object.entries(sources)) {
      if (['other', 'foreign', 'foreign-listener'].includes(role)) continue;
      requireCheck(
        connect(source, destination) === 'connected',
        'CoreDNS TCP route failed',
      );
    }
  });
}

function checkSimulatorEgress(sources, { connect }, record) {
  record('simulator-egress-foreign-pod', () => {
    const destination = {
      address: sources['foreign-listener'].address,
      port: foreignProbePort,
    };
    const witness = () =>
      requireCheck(
        connect(sources.foreign, destination) === 'connected',
        'independent foreign listener unavailable',
      );
    witness();
    requireCheck(
      connect(sources.simulator, destination) === 'timeout',
      'simulator egress against permissive foreign ingress did not time out',
    );
    witness();
  });
}

function checkDatabase(sources, route, connectivity, record) {
  checkRoute(
    'postgres-additional-clients',
    additionalDatabaseRoles.map((role) => sources[role]),
    [sources.simulator, sources.foreign],
    route,
    connectivity,
    record,
  );
  const pair = [sources.database, sources['database-peer']];
  for (const [name, port] of [
    ['postgres', postgresPort],
    ['control', cnpgControlPort],
  ]) {
    record(`cnpg-peer-${name}`, () => {
      for (const [source, destination] of [pair, pair.toReversed()]) {
        requireCheck(
          connectivity.connect(source, { address: destination.address, port }) ===
            'connected',
          'same-cluster CNPG peer route failed',
        );
      }
    });
  }
}

function checkServices(
  sources,
  routes,
  { workerAddress, selection, issuerHostname, issuerWitness },
  connectivity,
  record,
) {
  const { backend, edge, simulator, alertmanager, foreign, other } = sources;
  for (const [name, allowed, blocked, route] of [
    ['backend', [edge], [simulator, foreign], routes.backend],
    [
      'postgres',
      [
        sources['ingest-tcp'],
        backend,
        sources['archive-worker'],
        sources['notification-worker'],
      ],
      [simulator, edge, foreign],
      routes.database,
    ],
    [
      'router',
      [sources['notification-worker']],
      [simulator, foreign],
      routes.alertmanager,
    ],
    [
      'receiver',
      [alertmanager],
      [sources['notification-worker'], simulator, foreign],
      routes.receiver,
    ],
    [
      'object-store',
      [backend, sources['archive-worker']],
      [alertmanager, simulator, foreign],
      routes.objectStore,
    ],
  ])
    checkRoute(name, allowed, blocked, route, connectivity, record);
  record('issuer-canonical-dns', () => {
    const answers = connectivity.lookup(backend, issuerHostname);
    requireCheck(
      answers.length > 0 &&
        answers.every((address) => address === selection.issuerAddress),
      'issuer DNS differs from the reviewed private destination',
    );
  });
  checkRoute(
    'issuer-gateway',
    [backend],
    [sources['ingest-tcp'], simulator, other],
    {
      service: { address: selection.issuerAddress, port: issuerPort },
      endpoints: [{ address: workerAddress, port: gatewayPort }],
      serviceKind: 'canonical',
      endpointKind: 'worker',
    },
    {
      connect: (source, destination) => {
        if (source !== backend) return connectivity.connect(source, destination);
        let observed;
        try {
          observed = connectivity.httpsWitness(
            source,
            destination,
            issuerHostname,
            issuerWitness.certificate,
          );
        } catch {
          requireCheck(false, 'reviewed issuer HTTPS witness unavailable');
        }
        same(observed, issuerWitness, 'reviewed issuer HTTPS witness differs');
        return 'connected';
      },
    },
    record,
  );
}

const requiredFollowOn = [
  {
    name: 'gateway-ingress-edge-and-issuer',
    owner: 'fleetiq-deploy#103',
    outcome: 'pending',
  },
  {
    name: 'cnpg-operator-and-apiserver',
    owner: 'k8s-infrastructure',
    outcome: 'pending',
  },
];

/** Produce only the opt-in Helm overlay after checking recorded and live identities. */
export function preflightProjectedReader(
  { handoff, account, clusterName, attempt, witness },
  kube,
) {
  const { target } = handoff;
  assert(
    handoff.outcome === 'qualified' &&
      handoff.profile === 'kind-recovery-qualification' &&
      /^[a-f0-9]{40}$/u.test(handoff.providerRevision) &&
      handoff.capabilities?.audit &&
      typeof target?.registration === 'string' &&
      registeredKindTarget.test(target.registration) &&
      clusterName === target.clusterName &&
      handoff.context === `kind-${clusterName}` &&
      uid.test(target.kubeSystemUid),
    'Select the verified registered audit handoff for this cluster',
  );
  assert(/^attempt-[0-9]{2}$/u.test(attempt), 'Select the exact reader attempt');
  const { apps } = demoNamespaces(handoff.consumer);
  const name = `fleetiq-projection-reader-${attempt}`;
  const metadataUsers = handoff.capabilities.audit.scope?.metadataUsers;
  const audited = [
    `system:node:${clusterName}-worker`,
    `system:serviceaccount:${apps}:${name}`,
    `system:serviceaccount:${apps}:fleetiq-rebuild-current-observer`,
  ];
  assert(
    Array.isArray(metadataUsers) &&
      typeof witness === 'string' &&
      /^[A-Za-z0-9][A-Za-z0-9@._:+/-]{0,252}$/u.test(witness) &&
      witness !== 'system:anonymous' &&
      !audited.includes(witness) &&
      [...audited, witness].every((principal) => metadataUsers.includes(principal)),
    'Registered metadata audit scope must include the worker kubelet, selected reader, reviewer and independent witness',
  );
  function isReaderIdentity(resource) {
    return (
      resource?.apiVersion === 'v1' &&
      resource.kind === 'ServiceAccount' &&
      resource.metadata?.name === name &&
      resource.metadata.namespace === apps &&
      !resource.metadata.deletionTimestamp &&
      uid.test(resource.metadata.uid) &&
      resource.automountServiceAccountToken === false &&
      !resource.secrets?.length
    );
  }
  assert(
    isReaderIdentity(account),
    'Expected the original staged reader account record',
  );
  function verifyCluster() {
    const { metadata } = get(kube, 'namespace', 'kube-system');
    assert(
      metadata?.name === 'kube-system' &&
        !metadata.deletionTimestamp &&
        metadata.uid === target.kubeSystemUid,
      'Registered cluster incarnation changed',
    );
  }
  verifyCluster();
  const appsNamespace = get(kube, 'namespace', apps);
  assert(
    appsNamespace.metadata?.name === apps &&
      !appsNamespace.metadata.deletionTimestamp &&
      appsNamespace.metadata.labels?.[consumerLabel] === handoff.consumer &&
      appsNamespace.status?.phase === 'Active',
    'Reader namespace does not match the reviewed provider delegation',
  );
  const live = get(kube, 'serviceaccount', name, apps);
  assert(
    isReaderIdentity(live) && live.metadata.uid === account.metadata.uid,
    'Reader account incarnation changed',
  );
  verifyCluster();
  return {
    rebuildCurrentObserver: {
      tokenReview: {
        clusterUid: target.kubeSystemUid,
        serviceAccountUid: live.metadata.uid,
      },
    },
  };
}

/** The caller supplies a time-limited, explicitly configured kubectl adapter. */
export function qualifyMinimalNetwork(request, adapters) {
  if (isNeutralClockPhase(request?.phase))
    return qualifyNeutralClock(request, adapters);
  const { kube, source } = adapters;
  if (request?.phase === neutralGatewayPhase)
    return qualifyNeutralGateway(request, { kube, source });
  const { desired, spaces, foreign, fixtures } = validateRequest(request);
  requireCheck(
    source && /^[a-f0-9]{40}$/u.test(source.commit) && digest.test(source.fingerprint),
    'source identity unavailable',
  );
  const evidence = {
    format: 'fleetiq-minimal-demo-network.v1',
    source: { commit: source.commit, fingerprint: source.fingerprint },
    candidate: request.candidate,
    target: {
      name: request.target.name,
      namespaceUids: request.target.namespaceUids,
      workerUid: request.target.workerUid,
    },
    phase: request.phase,
    requiredFollowOn,
    ...(request.issuerWitness ? { issuerWitness: request.issuerWitness } : {}),
    networkArtifact: hash(desired),
    fixtureArtifact: hash(fixtures),
    fixtures: Object.fromEntries(
      Object.entries(request.probes).map(([role, { podUid, probeImage, imageId }]) => [
        role,
        { podUid, probeImage, imageId },
      ]),
    ),
    checks: [],
    outcome: 'failed',
  };
  function record(name, check) {
    const entry = { name, outcome: 'failed' };
    evidence.checks.push(entry);
    const result = check();
    entry.outcome = 'passed';
    return result;
  }
  try {
    const workerAddress = record('target', () =>
      inspectTarget(kube, request, spaces, foreign),
    );
    record('policy-and-bind', () => inspectPolicy(kube, desired, spaces, foreign));
    const sources = record('probe-identities', () =>
      inspectSources(kube, request, fixtures),
    );
    const dnsService = record('coredns-service', () => inspectDns(kube));
    const routes = record('service-endpoints-and-privacy', () =>
      inspectRoutes(kube, spaces, desired, request.phase),
    );
    evidence.routes = Object.fromEntries(
      Object.entries(routes).map(([key, { service, endpoints }]) => [
        key,
        {
          serviceUid: service.uid,
          podImages: endpoints.map(({ uid: podUid, images }) => ({ podUid, images })),
        },
      ]),
    );
    const connectivity = probeConnectivity(kube);
    checkIngestionRoute(sources, routes.ingestion, connectivity, record);
    checkSimulatorEgress(sources, connectivity, record);
    checkCoreDns(sources, dnsService, connectivity, record);
    if (request.phase === 'database')
      checkDatabase(sources, routes.database, connectivity, record);
    if (request.phase === 'services')
      checkServices(
        sources,
        routes,
        { workerAddress, ...request },
        connectivity,
        record,
      );
    record('stable-target-policy-and-endpoints', () => {
      same(
        inspectTarget(kube, request, spaces, foreign),
        workerAddress,
        'target changed during probe',
      );
      inspectPolicy(kube, desired, spaces, foreign);
      same(inspectSources(kube, request, fixtures), sources, 'probe addresses changed');
      same(inspectDns(kube), dnsService, 'CoreDNS Service changed');
      same(
        inspectRoutes(kube, spaces, desired, request.phase),
        routes,
        'endpoints changed during probe',
      );
    });
    evidence.outcome = 'passed';
  } catch (error) {
    // Static reasons from local assertions are safe. API/exec/parser diagnostics may be private.
    const prefix = 'Minimal-demo network probe: ';
    evidence.reason =
      error.code === 'ERR_ASSERTION' && error.message.startsWith(prefix)
        ? error.message.slice(prefix.length)
        : 'target inspection or probe command unavailable';
  }
  return evidence;
}
