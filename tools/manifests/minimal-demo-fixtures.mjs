import assert from 'node:assert/strict';
import {
  application,
  attemptLabel,
  cnpgControlPort,
  demoNamespaces,
  demoProbeRoles,
  demoProbeRoutes,
  demoServiceRoutes,
  foreignProbePort,
  minimalDemoResources,
  simulatorAccount,
} from './minimal-demo-network.mjs';
import {
  isNeutralClockPhase,
  neutralClockFixtures,
} from './minimal-demo-neutral-clock.mjs';

import {
  neutralGatewayCandidatePhase,
  neutralGatewayFixtures,
  neutralGatewayPhase,
} from './minimal-demo-neutral-gateway.mjs';

import { fixtureLabel, networkProbePod } from './minimal-demo-probe-pod.mjs';

export { fixtureLabel };
export const foreignNamespace = (consumer) => `${consumer}-network-probe-foreign`;
const databasePrimary = { 'app.kubernetes.io/component': 'network-probe-primary' };

export function minimalDemoProbeFixtures(selection, phase, image) {
  assert(
    typeof image === 'string' && /^[a-zA-Z0-9/_.:-]+@sha256:[a-f0-9]{64}$/u.test(image),
    'Review and stage a Python image by immutable digest',
  );
  if (phase === neutralGatewayPhase || phase === neutralGatewayCandidatePhase)
    return neutralGatewayFixtures(selection, phase, image);
  if (isNeutralClockPhase(phase)) return neutralClockFixtures(selection, phase, image);
  minimalDemoResources(selection);
  const spaces = demoNamespaces(selection.consumer);
  const foreign = foreignNamespace(selection.consumer);
  const account = simulatorAccount(selection.simulatorAttempt);
  const pod = (options) =>
    networkProbePod(selection.consumer, image, { namespace: spaces.apps, ...options });
  const routes = demoServiceRoutes(spaces);
  const assignments = new Map([
    ['ingest-tcp', routes.ingestion],
    ['backend', routes.backend],
    ['alertmanager', routes.alertmanager],
    ['database', routes.database],
    ['receiver', routes.receiver],
    ['object-store', routes.objectStore],
  ]);
  function listenerPod(role, route, ports = [route.podPort]) {
    return pod({ role, labels: route.labels, namespace: route.namespace, ports });
  }
  const pods = demoProbeRoles(phase).map((role) => {
    if (['simulator', 'other', 'foreign'].includes(role))
      return pod({
        role,
        labels: { [attemptLabel]: selection.simulatorAttempt },
        namespace: role === 'foreign' ? foreign : spaces.apps,
        serviceAccountName: role === 'other' ? 'default' : account,
      });
    if (role === 'foreign-listener')
      return pod({ role, namespace: foreign, ports: [foreignProbePort] });
    if (role === 'database' || role === 'database-peer') {
      const db = routes.database;
      const labels =
        role === 'database-peer'
          ? { ...db.labels, 'app.kubernetes.io/name': 'fleetiq-network-probe-peer' }
          : { ...db.labels, ...databasePrimary };
      return listenerPod(role, { ...db, labels }, [db.podPort, cnpgControlPort]);
    }
    return pod({
      role,
      labels: application(role),
      ports: assignments.has(role) ? [assignments.get(role).podPort] : [],
    });
  });
  const extraListeners =
    phase === 'services' ? ['database', 'receiver', 'object-store'] : ['ingest-tcp'];
  for (const role of extraListeners) {
    const route = assignments.get(role);
    pods.push(listenerPod(role, route));
  }
  return [
    {
      apiVersion: 'v1',
      kind: 'Namespace',
      metadata: {
        name: foreign,
        labels: {
          ...fixtureLabel,
          'pod-security.kubernetes.io/enforce': 'restricted',
          'pod-security.kubernetes.io/enforce-version': 'v1.35',
        },
      },
    },
    {
      apiVersion: 'v1',
      kind: 'ServiceAccount',
      metadata: { name: account, namespace: foreign, labels: fixtureLabel },
      automountServiceAccountToken: false,
    },
    ...pods,
    ...Object.entries(demoProbeRoutes(phase, spaces))
      .filter(([role]) => role !== 'ingestion')
      .map(([, route]) => ({
        apiVersion: 'v1',
        kind: 'Service',
        metadata: {
          name: route.name,
          namespace: route.namespace,
          labels: fixtureLabel,
        },
        spec: {
          type: 'ClusterIP',
          ipFamilyPolicy: 'SingleStack',
          ipFamilies: ['IPv4'],
          selector: {
            ...route.labels,
            ...fixtureLabel,
            ...(phase === 'database' && route.name === routes.database.name
              ? databasePrimary
              : {}),
          },
          ports: [
            {
              name: 'tcp',
              protocol: 'TCP',
              port: route.servicePort,
              targetPort: route.podPort,
            },
          ],
        },
      })),
  ];
}
