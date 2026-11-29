import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { root } from '../process.mjs';
import { validateBackendSelection } from './minimal-demo-data.mjs';
import { application, demoNamespaces } from './minimal-demo-network.mjs';
import { documents, validateSchemas } from './render.mjs';
import { toolsLock } from './toolchain.mjs';
import { workloadDatabaseEnv } from './workload-database.mjs';

const ingestRouteKeys = [
  'FLEETIQ_TCP_TENANT_ID',
  'FLEETIQ_TCP_CHANNEL_ID',
  'FLEETIQ_TCP_PACKAGE_ID',
  'FLEETIQ_TCP_PACKAGE_VERSION',
  'FLEETIQ_TCP_IDENTIFIER_AUTHORITY',
];

const configMapEnv = (name, configMap, optional = {}) => ({
  name,
  valueFrom: { configMapKeyRef: { name: configMap, key: name, ...optional } },
});

const resourcesByRole = {
  'ingest-tcp': ['100m', '256Mi', '1', '512Mi'],
  'replay-worker': ['100m', '256Mi', '1', '512Mi'],
  'semantic-worker': ['50m', '128Mi', '1', '256Mi'],
  'project-current': ['50m', '128Mi', '1', '256Mi'],
  'analytics-worker': ['50m', '64Mi', '250m', '128Mi'],
  'notification-worker': ['25m', '64Mi', '250m', '128Mi'],
  alertmanager: ['25m', '64Mi', '250m', '128Mi'],
  'archive-worker': ['50m', '128Mi', '1', '256Mi'],
};

const phases = [
  ['runtimeSchemas', 'workers', 1, 0],
  ['maintenanceSchemas', 'workers-maintenance', 0, 0],
  ['archivePublicationSchemas', 'workers-archive-publication', 1, 1],
  ['archiveMaintenanceSchemas', 'workers-archive-maintenance', 1, 0],
];

const archiveConfiguration = ['TENANT_ID', 'ENDPOINT', 'BUCKET', 'REGION'];
const archiveCredentials = ['ACCESS_KEY', 'SECRET_KEY'];
const routerPort = { name: 'router', containerPort: 9093, protocol: 'TCP' };
const routerService = 'fleetiq-alertmanager';

function assertRouter(container, pod) {
  const { images } = JSON.parse(
    readFileSync(resolve(root, 'local/artifacts.lock.json'), 'utf8'),
  );
  assert.equal(container.image, images.alertmanager);
  assert.equal(container.command, undefined);
  assert.equal(container.env, undefined);
  assert.deepEqual(container.args, [
    '--config.file=/etc/alertmanager/alertmanager.yml',
    '--storage.path=/alertmanager',
    '--cluster.listen-address=',
    '--web.listen-address=0.0.0.0:9093',
  ]);
  assert.deepEqual(container.ports, [routerPort]);
  const ready = {
    httpGet: { path: '/-/ready', port: 'router' },
    periodSeconds: 5,
    timeoutSeconds: 3,
  };
  assert.deepEqual(container.startupProbe, { ...ready, failureThreshold: 24 });
  assert.deepEqual(container.readinessProbe, ready);
  assert.deepEqual(container.livenessProbe, {
    httpGet: { path: '/-/healthy', port: 'router' },
    periodSeconds: 10,
    timeoutSeconds: 3,
  });
  assert.deepEqual(pod.volumes, [
    {
      name: 'configuration',
      projected: {
        defaultMode: 288,
        sources: [
          {
            secret: {
              name: routerService,
              items: [{ key: 'alertmanager.yml', path: 'alertmanager.yml' }],
            },
          },
          {
            configMap: {
              name: 'fleetiq-alertmanager-receiver-ca',
              items: [{ key: 'ca.crt', path: 'receiver/ca.crt' }],
            },
          },
        ],
      },
    },
    { name: 'router-data', emptyDir: { sizeLimit: '128Mi' } },
  ]);
  assert.deepEqual(container.volumeMounts, [
    { name: 'configuration', mountPath: '/etc/alertmanager', readOnly: true },
    { name: 'router-data', mountPath: '/alertmanager' },
  ]);
}

export function checkMinimalDemoWorkers(tools, consumer) {
  const namespace = demoNamespaces(consumer).apps;
  const environment = resolve(root, 'environments/minimal-demo');
  const backendPath = resolve(environment, 'backend.json');
  const { backend } = validateBackendSelection(
    JSON.parse(readFileSync(backendPath, 'utf8')),
  );
  const [{ workloadDatabase }] = documents(
    readFileSync(resolve(environment, 'runtime.yaml'), 'utf8'),
  );
  const render = (operation) => {
    const manifests = documents(
      tools.helm([
        'template',
        'fleetiq',
        resolve(root, 'charts/fleetiq-minimal-demo-operations'),
        '--namespace',
        namespace,
        '--kube-version',
        toolsLock.kubernetes,
        '--set',
        `operation=${operation}`,
        '--set-file',
        `backend=${backendPath}`,
      ]),
    );
    for (const { kind, metadata } of manifests) {
      assert(
        !Object.hasOwn(metadata.annotations ?? {}, 'helm.sh/hook'),
        `No Helm hooks on demo worker resources: ${kind} ${metadata.name}`,
      );
    }
    return manifests;
  };
  const runtime = render('workers');
  assert.equal(
    runtime.length,
    Object.keys(resourcesByRole).length * 2 + 1,
    'Unexpected demo worker inventory',
  );
  for (const [
    role,
    [cpuRequest, memoryRequest, cpuLimit, memoryLimit],
  ] of Object.entries(resourcesByRole)) {
    const router = role === 'alertmanager';
    const labels = application(role);
    const name = labels['app.kubernetes.io/name'];
    const deployment = runtime.find(
      (item) => item.kind === 'Deployment' && item.metadata.name === name,
    );
    const account = runtime.find(
      (item) => item.kind === 'ServiceAccount' && item.metadata.name === name,
    );
    assert(deployment && account, 'Each demo writer requires a controller and account');
    assert.equal(account.automountServiceAccountToken, false);
    assert.equal(account.metadata.namespace, namespace);
    assert.equal(deployment.metadata.namespace, namespace);
    const { spec } = deployment;
    assert.equal(spec.replicas, role === 'archive-worker' ? 0 : 1);
    assert.deepEqual(spec.strategy, { type: 'Recreate' });
    assert.equal(spec.progressDeadlineSeconds, 300);
    assert.deepEqual(spec.selector, { matchLabels: labels });
    assert.deepEqual(spec.template.metadata.labels, labels);
    const pod = spec.template.spec;
    assert.equal(pod.automountServiceAccountToken, false);
    assert.equal(pod.serviceAccountName, name);
    assert(
      !pod.hostNetwork && !pod.hostPID && !pod.hostIPC,
      `Host namespaces are forbidden for demo worker ${name}`,
    );
    assert.equal(pod.terminationGracePeriodSeconds, 60);
    assert.deepEqual(pod.nodeSelector, {
      'k8s-infrastructure.io/consumer': consumer,
      'k8s-infrastructure.io/role': 'worker',
    });
    assert.deepEqual(pod.securityContext, {
      runAsNonRoot: true,
      runAsUser: 10001,
      runAsGroup: 10001,
      ...(router ? { fsGroup: 10001 } : {}),
      seccompProfile: { type: 'RuntimeDefault' },
    });
    assert.equal(pod.initContainers, undefined);
    assert.equal(
      pod.ephemeralContainers,
      undefined,
      `Ephemeral containers are forbidden for demo worker ${name}`,
    );
    assert.equal(pod.containers.length, 1);
    const [container] = pod.containers;
    assert.equal(container.name, role);
    assert.equal(container.imagePullPolicy, 'Never');
    assert.deepEqual(container.securityContext, {
      allowPrivilegeEscalation: false,
      readOnlyRootFilesystem: true,
      capabilities: { drop: ['ALL'] },
    });
    assert.deepEqual(container.resources, {
      requests: { cpu: cpuRequest, memory: memoryRequest },
      limits: { cpu: cpuLimit, memory: memoryLimit },
    });
    assert.equal(pod.enableServiceLinks, false);
    assert.equal(pod.overhead, undefined);
    assert.equal(pod.runtimeClassName, undefined);
    assert.equal(container.envFrom, undefined);
    assert.equal(container.lifecycle, undefined, `No lifecycle handlers for ${name}`);
    if (router) {
      assertRouter(container, pod);
      continue;
    }
    assert.deepEqual(container.command, ['/usr/local/bin/fleetiq-server']);
    assert.deepEqual(container.args, [role]);
    assert.equal(container.image, backend.reference);
    for (const probe of ['startupProbe', 'readinessProbe', 'livenessProbe'])
      assert.equal(container[probe], undefined);
    if (role !== 'ingest-tcp') assert.equal(container.ports, undefined);
    const expectedEnv = [workloadDatabaseEnv(workloadDatabase.workloads, role)];
    if (role === 'ingest-tcp') {
      expectedEnv.push(
        configMapEnv('FLEETIQ_TCP_BIND_ADDRESS', 'fleetiq-ingest-tcp-network'),
        { name: 'FLEETIQ_TCP_IDENTITY_POLICY', value: 'registered-identifiers' },
        ...ingestRouteKeys.map((key) =>
          configMapEnv(
            key,
            'fleetiq-ingest-tcp-route',
            key === 'FLEETIQ_TCP_IDENTIFIER_AUTHORITY' ? { optional: true } : {},
          ),
        ),
      );
    }
    if (role === 'notification-worker') {
      expectedEnv.push({
        name: 'FLEETIQ_ALERTMANAGER_URL',
        value: 'http://fleetiq-alertmanager:9093/api/v2/alerts',
      });
    }
    if (role === 'archive-worker') {
      expectedEnv.push(
        ...archiveConfiguration.map((suffix) =>
          configMapEnv(`FLEETIQ_ARCHIVE_${suffix}`, 'fleetiq-archive-worker'),
        ),
        ...archiveCredentials.map((suffix) => {
          const name = `FLEETIQ_ARCHIVE_${suffix}`;
          return {
            name,
            valueFrom: { secretKeyRef: { name: 'fleetiq-archive-worker', key: name } },
          };
        }),
      );
    }
    assert.deepEqual(container.env, expectedEnv);
    assert.deepEqual(pod.volumes, [
      {
        name: 'database-ca',
        configMap: {
          name: 'workload-database-ca',
          items: [{ key: 'ca.crt', path: 'ca.crt' }],
        },
      },
    ]);
    assert.deepEqual(container.volumeMounts, [
      { name: 'database-ca', mountPath: '/etc/fleetiq/database', readOnly: true },
    ]);
  }
  const service = runtime.find(
    (item) => item.kind === 'Service' && item.metadata.name === routerService,
  );
  assert.equal(service.metadata.namespace, namespace);
  assert.deepEqual(service.spec, {
    type: 'ClusterIP',
    selector: application('alertmanager'),
    ports: [{ name: 'router', port: 9093, targetPort: 'router', protocol: 'TCP' }],
  });

  return Object.fromEntries(
    phases.map(([key, phase, normal, archive]) => {
      const manifests = phase === 'workers' ? runtime : render(phase);
      const expected = structuredClone(runtime);
      for (const item of expected.filter(({ kind }) => kind === 'Deployment')) {
        item.spec.replicas =
          item.metadata.name === 'fleetiq-archive-worker' ? archive : normal;
      }
      assert.deepEqual(
        manifests,
        expected,
        `Unexpected worker inventory or replicas in ${phase}`,
      );
      return [key, validateSchemas(tools, manifests)];
    }),
  );
}
