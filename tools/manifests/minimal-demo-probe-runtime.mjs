import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';
import { admittedIPv4, consumerLabel, routineLabel } from './minimal-demo-network.mjs';

export const uid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/u;
export const digest = /^sha256:[a-f0-9]{64}$/u;
export const hostname =
  /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/u;
export const objectName = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/u;
const imageDigest = (imageID) =>
  imageID
    ?.split('@')
    .at(-1)
    .replace(/^[a-z-]+:\/\//u, '');
export const image = /^[a-zA-Z0-9/_.:-]+@sha256:[a-f0-9]{64}$/u;
export const isPrivate = (address) =>
  admittedIPv4(address) && !address.startsWith('127.');
export const hash = (value) =>
  `sha256:${createHash('sha256').update(JSON.stringify(value)).digest('hex')}`;

export function requireCheck(condition, reason) {
  assert(condition, `Minimal-demo network probe: ${reason}`);
}

export const exactKeys = (object, keys) =>
  object && Object.keys(object).sort().join() === keys;
export const includesLabels = (metadata, labels) =>
  Object.entries(labels).every(([key, value]) => metadata.labels?.[key] === value);
export const ready = (item) =>
  item.status?.conditions?.some(
    ({ type, status }) => type === 'Ready' && status === 'True',
  );
export const same = (a, b, reason) => requireCheck(isDeepStrictEqual(a, b), reason);

const socketProgram = `import errno, hashlib, http.client, json, socket, ssl, sys
operation, address = sys.argv[1:3]
if operation == 'lookup':
    answers = socket.getaddrinfo(address, None, socket.AF_INET, socket.SOCK_STREAM)
    print(json.dumps(sorted(set(item[4][0] for item in answers))))
elif operation == 'https-neutral':
    port, hostname, public_port, ca, path, expected = sys.argv[3:]
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    context.load_verify_locations(cadata=ca)
    with socket.create_connection((address, int(port)), timeout=2) as transport:
        with context.wrap_socket(transport, server_hostname=hostname) as conn:
            request = 'GET ' + path + ' HTTP/1.1\\r\\nHost: ' + hostname + ':' + public_port + '\\r\\nConnection: close\\r\\n\\r\\n'
            conn.sendall(request.encode('ascii'))
            with http.client.HTTPResponse(conn) as reply:
                reply.begin()
                print(json.dumps({
                    'status': reply.status,
                    'envoy': reply.getheader('Server', '').lower() == 'envoy',
                    'fixture': reply.status == 200 and reply.read(4097) == expected.encode('ascii'),
                }))
elif operation == 'https-witness':
    port, hostname, certificate = sys.argv[3:6]
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    with socket.create_connection((address, int(port)), timeout=2) as transport:
        with context.wrap_socket(transport, server_hostname=hostname) as conn:
            fingerprint = 'sha256:' + hashlib.sha256(conn.getpeercert(binary_form=True)).hexdigest()
            if fingerprint != certificate:
                raise SystemExit('Unexpected issuer witness certificate')
            request = 'GET /.well-known/fleetiq-network-witness HTTP/1.1\\r\\nHost: ' + hostname + ':18443\\r\\nConnection: close\\r\\n\\r\\n'
            conn.sendall(request.encode('ascii'))
            with http.client.HTTPResponse(conn) as reply:
                reply.begin()
                body = reply.read(4097)
                if reply.status != 200 or not 0 < len(body) <= 4096:
                    raise SystemExit('Unexpected issuer witness response')
                print(json.dumps({'certificate': fingerprint, 'response': 'sha256:' + hashlib.sha256(body).hexdigest()}))
else:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as conn:
        conn.settimeout(2)
        try:
            conn.connect((address, int(sys.argv[3])))
            print('connected')
        except TimeoutError:
            print('timeout')
        except OSError as error:
            print('timeout' if error.errno == errno.ETIMEDOUT else 'unavailable')`;

export function probeConnectivity(kube) {
  function execute({ namespace, name }, operation, address, ...args) {
    return kube([
      '--namespace',
      namespace,
      'exec',
      name,
      '--container',
      'probe',
      '--',
      'python',
      '-I',
      '-B',
      '-c',
      socketProgram,
      operation,
      address,
      ...args,
    ]);
  }
  return {
    lookup: (source, name) => JSON.parse(execute(source, 'lookup', name)),
    connect: (source, { address, port }) =>
      execute(source, 'connect', address, String(port)),
    httpsNeutral: (
      source,
      { address, port },
      hostname,
      publicPort,
      certificate,
      path,
      expected,
    ) =>
      JSON.parse(
        execute(
          source,
          'https-neutral',
          address,
          String(port),
          hostname,
          String(publicPort),
          certificate,
          path,
          expected,
        ),
      ),
    httpsWitness: (source, { address, port }, hostname, certificate) =>
      JSON.parse(
        execute(source, 'https-witness', address, String(port), hostname, certificate),
      ),
  };
}

export function get(kube, resource, name, namespace) {
  return JSON.parse(
    kube([
      ...(namespace ? ['--namespace', namespace] : []),
      'get',
      resource,
      ...(name ? [name] : []),
      '-o',
      'json',
    ]),
  );
}

const workerMismatch = 'worker incarnation, placement or IPv4 identity differs';

export function inspectWorkerNode(kube, { target, selection }) {
  const name = `${target.name}-worker`;
  const worker = get(kube, 'node', name);
  requireCheck(
    worker.metadata.name === name &&
      worker.metadata.uid === target.workerUid &&
      !worker.metadata.deletionTimestamp &&
      ready(worker) &&
      includesLabels(worker.metadata, {
        [consumerLabel]: selection.consumer,
        'k8s-infrastructure.io/role': 'worker',
      }),
    workerMismatch,
  );
  return worker;
}

export function inspectWorker(kube, request) {
  const worker = inspectWorkerNode(kube, request);
  const addresses = worker.status?.addresses
    ?.filter(({ type }) => type === 'InternalIP')
    .map(({ address }) => address);
  requireCheck(addresses?.length === 1 && isPrivate(addresses[0]), workerMismatch);
  return addresses[0];
}

const normalizedPolicy = (spec) =>
  Object.fromEntries(
    Object.entries(spec ?? {}).filter(
      ([key, value]) =>
        !(
          ['ingress', 'egress'].includes(key) &&
          Array.isArray(value) &&
          value.length === 0
        ),
    ),
  );

export function inspectPolicyInventory(kube, desired, spaces) {
  const identities = {};
  const policyKinds = {
    NetworkPolicy: 'networkpolicies.networking.k8s.io',
    CiliumNetworkPolicy: 'ciliumnetworkpolicies.cilium.io',
  };
  same(
    get(kube, 'ciliumclusterwidenetworkpolicies.cilium.io').items.length,
    0,
    'unexpected cluster-wide Cilium policy on disposable target',
  );
  for (const space of spaces) {
    for (const [kind, name] of Object.entries(policyKinds)) {
      const expected = desired.filter(
        (item) => item.kind === kind && item.metadata.namespace === space,
      );
      const { items } = get(kube, name, null, space);
      same(items.length, expected.length, 'installed policy inventory differs');
      for (const item of expected) {
        const observed = items.find(
          (other) => other.metadata.name === item.metadata.name,
        );
        requireCheck(
          observed?.metadata.namespace === space &&
            !observed.metadata.deletionTimestamp &&
            !observed.specs,
          'required policy is missing or deleting',
        );
        same(
          normalizedPolicy(observed.spec),
          normalizedPolicy(item.spec),
          'installed policy rules differ',
        );
        identities[`${space}/${item.metadata.name}`] = observed.metadata.uid;
      }
    }
  }
  return identities;
}

export function inspectSources(
  kube,
  request,
  fixtures,
  readOnlyRoles = ['foreign-listener'],
) {
  const pods = new Map(
    fixtures
      .filter(({ kind }) => kind === 'Pod')
      .map((pod) => [pod.metadata.name, pod]),
  );
  const result = {};
  for (const [role, expected] of Object.entries(request.probes)) {
    const fixture = pods.get(expected.name);
    requireCheck(
      fixture?.metadata.name === `network-probe-${role}`,
      'probe name differs from the reviewed manifest',
    );
    const { namespace, labels } = fixture.metadata;
    const template = fixture.spec.containers[0];
    const pod = get(kube, 'pod', expected.name, namespace);
    const container = pod.spec?.containers?.[0];
    const status = pod.status?.containerStatuses?.[0];
    requireCheck(
      pod.metadata.name === expected.name &&
        pod.metadata.namespace === namespace &&
        pod.metadata.uid === expected.podUid &&
        !pod.metadata.deletionTimestamp &&
        isDeepStrictEqual(pod.metadata.labels, labels) &&
        !pod.spec.hostNetwork &&
        !pod.spec.hostPID &&
        !pod.spec.hostIPC &&
        pod.spec.automountServiceAccountToken === false &&
        pod.spec.serviceAccountName === fixture.spec.serviceAccountName &&
        pod.spec.dnsPolicy === fixture.spec.dnsPolicy &&
        !pod.spec.dnsConfig &&
        !pod.spec.hostAliases?.length &&
        pod.spec.restartPolicy === 'Never' &&
        pod.spec.activeDeadlineSeconds === fixture.spec.activeDeadlineSeconds &&
        pod.spec.nodeName === `${request.target.name}-worker` &&
        pod.spec.containers.length === 1 &&
        !pod.spec.initContainers?.length &&
        !pod.spec.ephemeralContainers?.length &&
        !pod.spec.volumes?.length &&
        container?.name === 'probe' &&
        container.image === expected.probeImage &&
        container.imagePullPolicy === template.imagePullPolicy &&
        !container.args?.length &&
        !container.env?.length &&
        !container.envFrom?.length &&
        !container.volumeMounts?.length &&
        isDeepStrictEqual(container.command, template.command) &&
        isDeepStrictEqual(container.resources, template.resources) &&
        isDeepStrictEqual(container.securityContext, template.securityContext) &&
        isDeepStrictEqual(pod.spec.securityContext, fixture.spec.securityContext) &&
        !container.ports?.some(({ hostPort }) => hostPort) &&
        ready(pod) &&
        isPrivate(pod.status?.podIP) &&
        status?.ready &&
        imageDigest(status.imageID) === expected.imageId,
      'probe Pod identity, isolation, readiness or running image differs',
    );
    if (!readOnlyRoles.includes(role))
      requireCheck(
        kube([
          '--namespace',
          namespace,
          'auth',
          'can-i',
          'create',
          `pods/${expected.name}`,
          '--subresource=exec',
        ]) === 'yes',
        'selected operator lacks exec authority on an exact probe Pod',
      );
    result[role] = { namespace, name: expected.name, address: pod.status.podIP };
  }
  return result;
}

export function inspectService(
  kube,
  { namespace, name, labels, servicePort, podPort, exact },
) {
  const service = get(kube, 'service', name, namespace);
  const spec = service.spec;
  requireCheck(
    service.metadata.name === name &&
      service.metadata.namespace === namespace &&
      !service.metadata.deletionTimestamp &&
      spec.type === 'ClusterIP' &&
      !spec.externalIPs?.length &&
      !spec.externalName &&
      !spec.loadBalancerIP &&
      !service.status?.loadBalancer?.ingress?.length &&
      spec.ipFamilyPolicy === 'SingleStack' &&
      isPrivate(spec.clusterIP) &&
      isDeepStrictEqual(spec.clusterIPs, [spec.clusterIP]) &&
      isDeepStrictEqual(spec.ipFamilies, ['IPv4']) &&
      !spec.publishNotReadyAddresses &&
      spec.ports.length === 1 &&
      spec.ports[0].port === servicePort &&
      spec.ports[0].protocol === 'TCP' &&
      !spec.ports[0].nodePort &&
      spec.ports[0].targetPort === podPort &&
      includesLabels({ labels: spec.selector }, labels),
    'private Service, selector or translated port differs',
  );
  if (exact) {
    same(
      spec.selector,
      exact.spec.selector,
      'exact ingestion Service selector differs',
    );
    same(spec.ports, exact.spec.ports, 'exact ingestion Service port differs');
    requireCheck(
      includesLabels(service.metadata, exact.metadata.labels),
      'ingestion Service is outside routine delegation',
    );
  }
  const { items } = JSON.parse(
    kube([
      '--namespace',
      namespace,
      'get',
      'endpointslices.discovery.k8s.io',
      '-l',
      `kubernetes.io/service-name=${name}`,
      '-o',
      'json',
    ]),
  );
  requireCheck(
    items.length > 0 && items.length <= 4,
    'expected bounded Service EndpointSlices',
  );
  const endpoints = [];
  for (const slice of items) {
    requireCheck(
      slice.metadata.namespace === namespace &&
        slice.addressType === 'IPv4' &&
        slice.metadata.ownerReferences?.some(
          (owner) =>
            owner.kind === 'Service' &&
            owner.uid === service.metadata.uid &&
            owner.name === name,
        ) &&
        slice.ports.length === 1 &&
        slice.ports[0].port === podPort &&
        slice.ports[0].protocol === 'TCP',
      'Service EndpointSlice owner, family or translated port differs',
    );
    for (const endpoint of slice.endpoints) {
      const ref = endpoint.targetRef;
      requireCheck(
        endpoint.conditions?.ready === true &&
          endpoint.conditions?.terminating !== true &&
          endpoint.addresses.length === 1 &&
          isPrivate(endpoint.addresses[0]) &&
          ref?.kind === 'Pod' &&
          ref.namespace === namespace &&
          objectName.test(ref.name) &&
          uid.test(ref.uid),
        'endpoint is foreign, unready or unbound',
      );
      requireCheck(endpoints.length < 4, 'too many Service endpoints');
      const pod = get(kube, 'pod', ref.name, namespace);
      requireCheck(
        pod.metadata.name === ref.name &&
          pod.metadata.uid === ref.uid &&
          pod.metadata.namespace === namespace &&
          !pod.metadata.deletionTimestamp &&
          includesLabels(pod.metadata, labels) &&
          includesLabels(pod.metadata, spec.selector) &&
          (!exact || !Object.hasOwn(pod.metadata.labels ?? {}, routineLabel)) &&
          pod.status?.podIP === endpoint.addresses[0] &&
          ready(pod) &&
          !pod.spec.hostNetwork &&
          ![
            ...pod.spec.containers,
            ...(pod.spec.initContainers ?? []),
            ...(pod.spec.ephemeralContainers ?? []),
          ].some((container) => container.ports?.some(({ hostPort }) => hostPort)),
        'endpoint Pod or host exposure differs',
      );
      const images = pod.status?.containerStatuses?.map(({ imageID }) =>
        imageDigest(imageID),
      );
      requireCheck(
        images?.length > 0 && images.every((id) => digest.test(id)),
        'endpoint image digest unavailable',
      );
      if (exact) {
        const { items: services } = get(kube, 'services', null, namespace);
        requireCheck(
          services
            .filter(
              (item) =>
                item.spec?.selector && includesLabels(pod.metadata, item.spec.selector),
            )
            .every((item) => item.metadata.uid === service.metadata.uid),
          'unexpected Service also selects the ingestion endpoint',
        );
      }
      endpoints.push({
        address: endpoint.addresses[0],
        port: podPort,
        uid: ref.uid,
        images,
      });
    }
  }
  requireCheck(
    endpoints.length > 0 &&
      new Set(endpoints.map(({ address }) => address)).size === endpoints.length,
    'expected distinct listening endpoint addresses',
  );
  return {
    service: { address: spec.clusterIP, port: servicePort, uid: service.metadata.uid },
    endpoints,
  };
}
