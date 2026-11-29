import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { checkMinimalDemoWorkers } from '../manifests/minimal-demo-workers.mjs';
import { documents } from '../manifests/render.mjs';
import { manifestTools, toolsLock } from '../manifests/toolchain.mjs';

const tools = manifestTools();
const selection = 'environments/minimal-demo/backend.json';
const image = JSON.parse(readFileSync(selection, 'utf8')).backend.reference;
const render = (operation) =>
  documents(
    tools.helm([
      'template',
      'fleetiq',
      'charts/fleetiq-minimal-demo-operations',
      '--namespace',
      'qual-fleet-apps',
      '--kube-version',
      toolsLock.kubernetes,
      '--set',
      `operation=${operation}`,
      '--set-file',
      `backend=${selection}`,
    ]),
  );

test('demo separately starts and fences the ingestion, replay, semantic and current database writers', () => {
  for (const [phase, replicas] of [
    ['workers', 1],
    ['workers-maintenance', 0],
  ]) {
    const names = [
      'fleetiq-ingest-tcp',
      'fleetiq-project-current',
      'fleetiq-replay-worker',
      'fleetiq-semantic-worker',
    ];
    const manifests = render(phase).filter(({ metadata }) =>
      names.includes(metadata.name),
    );
    for (const kind of ['Deployment', 'ServiceAccount']) {
      assert.deepEqual(
        manifests
          .filter((item) => item.kind === kind)
          .map((item) => item.metadata.name)
          .sort(),
        names,
      );
    }
    assert.equal(manifests.length, 8);
    for (const deploy of manifests.filter(({ kind }) => kind === 'Deployment')) {
      const {
        metadata: { name, namespace },
        spec,
      } = deploy;
      const command = name.slice('fleetiq-'.length);
      const pod = spec.template.spec;
      assert.equal(namespace, 'qual-fleet-apps');
      assert.deepEqual(spec.strategy, { type: 'Recreate' });
      assert.equal(spec.replicas, replicas);
      assert.deepEqual(spec.selector.matchLabels, { 'app.kubernetes.io/name': name });
      assert.deepEqual(spec.template.metadata.labels, spec.selector.matchLabels);
      assert.equal(pod.serviceAccountName, name);
      assert.equal(pod.automountServiceAccountToken, false);
      assert.equal(pod.terminationGracePeriodSeconds, 60);
      assert.deepEqual(pod.nodeSelector, {
        'k8s-infrastructure.io/consumer': 'qual-fleet',
        'k8s-infrastructure.io/role': 'worker',
      });
      assert.equal(pod.initContainers, undefined);
      assert.equal(pod.containers.length, 1);
      const [container] = pod.containers;
      assert.equal(container.image, image);
      assert.equal(container.imagePullPolicy, 'Never');
      assert.deepEqual(container.command, ['/usr/local/bin/fleetiq-server']);
      assert.deepEqual(container.args, [command]);
      const boundedProcessing = ['semantic-worker', 'project-current'].includes(
        command,
      );
      assert.deepEqual(container.resources, {
        requests: boundedProcessing
          ? { cpu: '50m', memory: '128Mi' }
          : { cpu: '100m', memory: '256Mi' },
        limits: { cpu: '1', memory: boundedProcessing ? '256Mi' : '512Mi' },
      });
      assert.deepEqual(container.env[0], {
        name: 'DATABASE_URL',
        valueFrom: { secretKeyRef: { name: `fleetiq-db-${command}-url`, key: 'url' } },
      });
      assert.equal(container.startupProbe, undefined);
      assert.equal(container.readinessProbe, undefined);
      assert.equal(container.livenessProbe, undefined);
      assert.equal(pod.volumes[0].configMap.name, 'workload-database-ca');
      assert.deepEqual(container.volumeMounts[0], {
        name: 'database-ca',
        mountPath: '/etc/fleetiq/database',
        readOnly: true,
      });
      if (command === 'ingest-tcp') {
        assert.deepEqual(container.env[1], {
          name: 'FLEETIQ_TCP_BIND_ADDRESS',
          valueFrom: {
            configMapKeyRef: {
              name: 'fleetiq-ingest-tcp-network',
              key: 'FLEETIQ_TCP_BIND_ADDRESS',
            },
          },
        });
        assert.deepEqual(container.env[2], {
          name: 'FLEETIQ_TCP_IDENTITY_POLICY',
          value: 'registered-identifiers',
        });
        assert.deepEqual(
          container.env.slice(3).map(({ name, valueFrom }) => {
            assert.equal(valueFrom.configMapKeyRef.name, 'fleetiq-ingest-tcp-route');
            assert.equal(valueFrom.configMapKeyRef.key, name);
            assert.equal(
              Boolean(valueFrom.configMapKeyRef.optional),
              name === 'FLEETIQ_TCP_IDENTIFIER_AUTHORITY',
            );
            return name;
          }),
          [
            'FLEETIQ_TCP_TENANT_ID',
            'FLEETIQ_TCP_CHANNEL_ID',
            'FLEETIQ_TCP_PACKAGE_ID',
            'FLEETIQ_TCP_PACKAGE_VERSION',
            'FLEETIQ_TCP_IDENTIFIER_AUTHORITY',
          ],
        );
      } else {
        assert.equal(container.ports, undefined);
        assert.equal(container.env.length, 1);
      }
    }
  }
});

test('candidate starts analytics and delivery with scoped database credentials and the private router', () => {
  const manifests = render('workers');
  const deployment = (role) =>
    manifests.find(
      ({ kind, metadata }) =>
        kind === 'Deployment' && metadata.name === `fleetiq-${role}`,
    );
  for (const [role, cpu] of [
    ['analytics-worker', '50m'],
    ['notification-worker', '25m'],
  ]) {
    const { spec } = deployment(role);
    assert.equal(spec.replicas, 1);
    assert.deepEqual(spec.strategy, { type: 'Recreate' });
    const [container] = spec.template.spec.containers;
    assert.deepEqual(container.args, [role]);
    assert.deepEqual(container.resources, {
      requests: { cpu, memory: '64Mi' },
      limits: { cpu: '250m', memory: '128Mi' },
    });
    assert.deepEqual(container.env[0], {
      name: 'DATABASE_URL',
      valueFrom: { secretKeyRef: { name: `fleetiq-db-${role}-url`, key: 'url' } },
    });
    assert.equal(container.readinessProbe, undefined);
  }
  assert.deepEqual(
    deployment('notification-worker').spec.template.spec.containers[0].env[1],
    {
      name: 'FLEETIQ_ALERTMANAGER_URL',
      value: 'http://fleetiq-alertmanager:9093/api/v2/alerts',
    },
  );
  const { spec: router } = deployment('alertmanager');
  assert.equal(router.replicas, 1);
  assert.deepEqual(router.strategy, { type: 'Recreate' });
  assert.deepEqual(router.template.spec.containers[0].resources, {
    requests: { cpu: '25m', memory: '64Mi' },
    limits: { cpu: '250m', memory: '128Mi' },
  });
  assert.deepEqual(router.template.spec.volumes, [
    {
      name: 'configuration',
      projected: {
        defaultMode: 288,
        sources: [
          {
            secret: {
              name: 'fleetiq-alertmanager',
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
  const service = manifests.find(
    ({ kind, metadata }) =>
      kind === 'Service' && metadata.name === 'fleetiq-alertmanager',
  );
  assert.equal(service.spec.type, 'ClusterIP');
  assert.deepEqual(service.spec.selector, router.selector.matchLabels);
  assert.deepEqual(service.spec.ports, [
    { name: 'router', port: 9093, targetPort: 'router', protocol: 'TCP' },
  ]);
});

test('candidate runs tenant-scoped archive publication only during its publication phase', () => {
  for (const [phase, normal, archive] of [
    ['workers-archive-publication', 1, 1],
    ['workers-archive-maintenance', 1, 0],
    ['workers', 1, 0],
    ['workers-maintenance', 0, 0],
  ]) {
    const roles = render(phase).filter(({ kind }) => kind === 'Deployment');
    assert.equal(roles.length, 8);
    for (const { metadata, spec } of roles) {
      if (metadata.name !== 'fleetiq-archive-worker') {
        assert.equal(spec.replicas, normal, `${metadata.name} in ${phase}`);
        continue;
      }
      assert.equal(spec.replicas, archive);
      assert.deepEqual(spec.strategy, { type: 'Recreate' });
      const [container] = spec.template.spec.containers;
      assert.deepEqual(container.args, ['archive-worker']);
      assert.deepEqual(container.resources, {
        requests: { cpu: '50m', memory: '128Mi' },
        limits: { cpu: '1', memory: '256Mi' },
      });
      assert.deepEqual(container.env, [
        {
          name: 'DATABASE_URL',
          valueFrom: {
            secretKeyRef: { name: 'fleetiq-db-archive-worker-url', key: 'url' },
          },
        },
        ...['TENANT_ID', 'ENDPOINT', 'BUCKET', 'REGION'].map((suffix) => ({
          name: `FLEETIQ_ARCHIVE_${suffix}`,
          valueFrom: {
            configMapKeyRef: {
              name: 'fleetiq-archive-worker',
              key: `FLEETIQ_ARCHIVE_${suffix}`,
            },
          },
        })),
        ...['ACCESS_KEY', 'SECRET_KEY'].map((suffix) => ({
          name: `FLEETIQ_ARCHIVE_${suffix}`,
          valueFrom: {
            secretKeyRef: {
              name: 'fleetiq-archive-worker',
              key: `FLEETIQ_ARCHIVE_${suffix}`,
            },
          },
        })),
      ]);
    }
  }
});

test('qualification validates all four native renders and refuses unsafe phase overlap', () => {
  assert.deepEqual(checkMinimalDemoWorkers(tools, 'qual-fleet'), {
    runtimeSchemas: 17,
    maintenanceSchemas: 17,
    archivePublicationSchemas: 17,
    archiveMaintenanceSchemas: 17,
  });
  for (const [phase, wrongPhase] of [
    ['workers-maintenance', 'workers'],
    ['workers-archive-maintenance', 'workers-archive-publication'],
  ]) {
    const activeWriter = {
      ...tools,
      helm(args) {
        return tools.helm(
          args.map((arg) =>
            arg === `operation=${phase}` ? `operation=${wrongPhase}` : arg,
          ),
        );
      },
    };
    assert.throws(
      () => checkMinimalDemoWorkers(activeWriter, 'qual-fleet'),
      new RegExp(phase, 'u'),
    );
  }
});

test('worker qualification rejects Helm hooks in the native worker inventory', () => {
  for (const kind of ['Deployment', 'ServiceAccount', 'Service']) {
    const hooked = {
      ...tools,
      helm(args) {
        const rendered = documents(tools.helm(args));
        const router = rendered.find(
          (item) => item.kind === kind && item.metadata.name === 'fleetiq-alertmanager',
        );
        router.metadata.annotations = { 'helm.sh/hook': 'post-install' };
        return rendered.map((resource) => JSON.stringify(resource)).join('\n---\n');
      },
    };
    assert.throws(
      () => checkMinimalDemoWorkers(hooked, 'qual-fleet'),
      /No Helm hooks/u,
      kind,
    );
  }
});

test('worker qualification rejects host namespaces and lifecycle commands on lifecycle workers', () => {
  for (const [role, field, value, reason] of [
    ['alertmanager', 'hostNetwork', true, /Host namespaces/u],
    ['analytics-worker', 'hostPID', true, /Host namespaces/u],
    ['notification-worker', 'hostIPC', true, /Host namespaces/u],
    [
      'archive-worker',
      'ephemeralContainers',
      [{ name: 'debug', image }],
      /Ephemeral containers/u,
    ],
    [
      'notification-worker',
      'lifecycle',
      { postStart: { exec: { command: ['/bin/true'] } } },
      /No lifecycle handlers/u,
    ],
  ]) {
    const weakened = {
      ...tools,
      helm(args) {
        const rendered = documents(tools.helm(args));
        const deployment = rendered.find(
          (item) =>
            item.kind === 'Deployment' && item.metadata.name === `fleetiq-${role}`,
        );
        const pod = deployment.spec.template.spec;
        const target = field === 'lifecycle' ? pod.containers[0] : pod;
        target[field] = value;
        return rendered.map((resource) => JSON.stringify(resource)).join('\n---\n');
      },
    };
    assert.throws(() => checkMinimalDemoWorkers(weakened, 'qual-fleet'), reason, field);
  }
});

test('worker qualification rejects weakened runtime, security and database inputs', () => {
  for (const [description, mutate] of [
    [
      'command',
      (pod) => {
        pod.containers[0].command = ['/bin/alternate'];
      },
    ],
    [
      'Secret',
      (pod) => {
        pod.containers[0].env[0].valueFrom.secretKeyRef.name = 'fleetiq-db-serve-url';
      },
    ],
    [
      'extra env',
      (pod) => {
        pod.containers[0].env.push({ name: 'PGSSLMODE', value: 'disable' });
      },
    ],
    [
      'envFrom',
      (pod) => {
        pod.containers[0].envFrom = [{ secretRef: { name: 'alternate-env' } }];
      },
    ],
    [
      'CA key',
      (pod) => {
        pod.volumes[0].configMap.items[0].key = 'wrong.crt';
      },
    ],
    [
      'CA path',
      (pod) => {
        pod.volumes[0].configMap.items[0].path = 'wrong.crt';
      },
    ],
    [
      'CA mount',
      (pod) => {
        pod.containers[0].volumeMounts[0].readOnly = false;
      },
    ],
    [
      'writable root filesystem',
      (pod) => {
        pod.containers[0].securityContext.readOnlyRootFilesystem = false;
      },
    ],
    [
      'root user',
      (pod) => {
        pod.securityContext.runAsNonRoot = false;
        pod.securityContext.runAsUser = 0;
      },
    ],
    [
      'container user override',
      (pod) => {
        pod.containers[0].securityContext.runAsNonRoot = false;
        pod.containers[0].securityContext.runAsUser = 0;
      },
    ],
    [
      'unconfined seccomp',
      (pod) => {
        pod.securityContext.seccompProfile.type = 'Unconfined';
      },
    ],
    [
      'privilege escalation',
      (pod) => {
        pod.containers[0].securityContext.allowPrivilegeEscalation = true;
      },
    ],
    [
      'added capability',
      (pod) => {
        pod.containers[0].securityContext.capabilities.add = ['NET_RAW'];
      },
    ],
    [
      'weakened resource request',
      (pod) => {
        pod.containers[0].resources.requests.cpu = '10m';
      },
    ],
    [
      'missing resource limit',
      (pod) => {
        delete pod.containers[0].resources.limits.memory;
      },
    ],
  ]) {
    const weakened = {
      ...tools,
      helm(args) {
        const rendered = documents(tools.helm(args));
        for (const { spec } of rendered.filter(
          ({ kind, metadata }) =>
            kind === 'Deployment' &&
            ['fleetiq-semantic-worker', 'fleetiq-project-current'].includes(
              metadata.name,
            ),
        ))
          mutate(spec.template.spec);
        return rendered.map((resource) => JSON.stringify(resource)).join('\n---\n');
      },
    };
    assert.throws(
      () => checkMinimalDemoWorkers(weakened, 'qual-fleet'),
      {
        name: 'AssertionError',
      },
      description,
    );
  }
});
