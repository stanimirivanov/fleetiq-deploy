import assert from 'node:assert/strict';
import {
  ciliumPeer,
  ciliumPorts,
  demoNamespaces,
  gatewayPort,
  namespaceLabel,
  podSelector,
} from './minimal-demo-network.mjs';
import { fixtureLabel, networkProbePod } from './minimal-demo-probe-pod.mjs';

export const neutralGatewayPhase = 'gateway-neutral';
export const neutralGatewayCandidatePhase = 'gateway-neutral-candidate';
export const neutralGatewayHost = 'fleet.local.test';
export const neutralGatewayPath = '/.well-known/fleetiq-neutral-gateway';
export const neutralGatewayResponse = 'fleetiq neutral gateway fixture\n';
export const neutralBackendPort = 8080;
export const neutralRoles = ['neutral-client', 'neutral-peer', 'neutral-backend'];
const [client, peer, backend] = neutralRoles;
const name = (role) => `network-probe-${role}`;
const gatewayGroup = 'gateway.networking.k8s.io';
const gatewayApi = `${gatewayGroup}/v1`;
const identity = (role) => ({
  'app.kubernetes.io/name': name(role),
  'io.cilium.k8s.policy.serviceaccount': name(role),
});
const backendServer = [
  'from http.server import BaseHTTPRequestHandler, HTTPServer',
  'class Handler(BaseHTTPRequestHandler):',
  '    def do_GET(self):',
  `        if self.path != ${JSON.stringify(neutralGatewayPath)}:`,
  '            self.send_error(404)',
  '            return',
  `        body = ${JSON.stringify(neutralGatewayResponse)}.encode("ascii")`,
  '        self.send_response(200)',
  '        self.send_header("Content-Length", str(len(body)))',
  '        self.end_headers()',
  '        self.wfile.write(body)',
  '    def log_message(self, *_):',
  '        pass',
  `HTTPServer(('0.0.0.0', ${neutralBackendPort}), Handler).serve_forever()`,
].join('\n');

export function neutralGatewayFixtures(selection, phase, image) {
  assert(
    selection &&
      Object.keys(selection).sort().join() ===
        'consumer,gatewayCertificateName,publicPort' &&
      typeof selection.gatewayCertificateName === 'string' &&
      /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/u.test(
        selection.gatewayCertificateName,
      ) &&
      Number.isInteger(selection.publicPort) &&
      selection.publicPort >= 1024 &&
      selection.publicPort <= 65535,
    'Select the reviewed neutral Gateway consumer, TLS Secret name and public port',
  );
  const { consumer, gatewayCertificateName } = selection;
  const { apps } = demoNamespaces(consumer);
  const namespace = `${consumer}-gateway`;
  const backendName = name(backend);
  const gatewayName = name('neutral-https');
  function resource(apiVersion, kind, name, namespace, fields) {
    return {
      apiVersion,
      kind,
      metadata: { name, ...(namespace ? { namespace } : {}), labels: fixtureLabel },
      ...fields,
    };
  }
  function policy(role, rules) {
    return resource('cilium.io/v2', 'CiliumNetworkPolicy', name(role), apps, {
      spec: { endpointSelector: podSelector(identity(role)), ...rules },
    });
  }
  const listenerEgress = { toEntities: ['host'], toPorts: ciliumPorts(gatewayPort) };
  const backendEgress = {
    toEndpoints: [ciliumPeer(identity(backend), apps)],
    toPorts: ciliumPorts(neutralBackendPort),
  };
  if (phase === neutralGatewayCandidatePhase) {
    return [policy(client, { egress: [listenerEgress, backendEgress] })];
  }
  return [
    resource('v1', 'Namespace', namespace, null, {}),
    ...neutralRoles.map((role) =>
      resource('v1', 'ServiceAccount', name(role), apps, {
        automountServiceAccountToken: false,
      }),
    ),
    ...neutralRoles.map((role) =>
      networkProbePod(consumer, image, {
        role,
        namespace: apps,
        serviceAccountName: name(role),
        labels: { 'app.kubernetes.io/name': name(role) },
        ...(role === backend
          ? { ports: [neutralBackendPort], program: backendServer }
          : {}),
      }),
    ),
    resource('v1', 'Service', backendName, apps, {
      spec: {
        type: 'ClusterIP',
        ipFamilyPolicy: 'SingleStack',
        ipFamilies: ['IPv4'],
        selector: { ...fixtureLabel, 'app.kubernetes.io/name': backendName },
        ports: [
          {
            name: 'probe',
            protocol: 'TCP',
            port: neutralBackendPort,
            targetPort: neutralBackendPort,
          },
        ],
      },
    }),
    resource(gatewayApi, 'Gateway', gatewayName, namespace, {
      spec: {
        gatewayClassName: 'cilium',
        listeners: [
          {
            name: 'https',
            hostname: neutralGatewayHost,
            protocol: 'HTTPS',
            port: gatewayPort,
            tls: {
              mode: 'Terminate',
              certificateRefs: [
                { group: '', kind: 'Secret', name: gatewayCertificateName },
              ],
            },
            allowedRoutes: {
              namespaces: {
                from: 'Selector',
                selector: { matchLabels: { [namespaceLabel]: apps } },
              },
            },
          },
        ],
      },
    }),
    resource(gatewayApi, 'HTTPRoute', name('neutral-route'), apps, {
      spec: {
        parentRefs: [
          {
            group: gatewayGroup,
            kind: 'Gateway',
            namespace,
            name: gatewayName,
            sectionName: 'https',
          },
        ],
        hostnames: [neutralGatewayHost],
        rules: [
          {
            matches: [
              { method: 'GET', path: { type: 'Exact', value: neutralGatewayPath } },
            ],
            backendRefs: [
              {
                group: '',
                kind: 'Service',
                name: backendName,
                port: neutralBackendPort,
                weight: 1,
              },
            ],
          },
        ],
      },
    }),
    policy(client, { egress: [listenerEgress] }),
    policy(peer, { egress: [listenerEgress, backendEgress] }),
    policy(backend, {
      ingress: [
        { fromEntities: ['ingress'], toPorts: ciliumPorts(neutralBackendPort) },
        {
          fromEndpoints: [ciliumPeer(identity(peer), apps)],
          toPorts: ciliumPorts(neutralBackendPort),
        },
      ],
    }),
  ];
}
