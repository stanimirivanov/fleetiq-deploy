import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { stringify } from 'yaml';
import { root } from '../process.mjs';
import { documents, validateSchemas } from './render.mjs';
import { sha256, toolsLock } from './toolchain.mjs';

const file = (...parts) => resolve(root, ...parts);

function renderProjectedRuntime(tools, apps, flags = [], scope = {}) {
  const observer = {
    tenant: 'pilot:tenant',
    asset: 'asset-1',
    property: 'temperature',
    version: 2,
    ...scope,
    tokenReview: {
      clusterUid: '5bea20f1-c9e2-459b-9980-dd3c0021bcce',
      serviceAccountUid: 'ac94f079-4ac8-4086-b4e7-cf747d124c85',
    },
  };
  return documents(
    tools.helm([
      'template',
      'fleetiq',
      file('charts/fleetiq-runtime'),
      '--namespace',
      apps,
      '--kube-version',
      toolsLock.kubernetes,
      '-f',
      file('environments/local-preview/runtime.yaml'),
      '-f',
      file('environments/qualified-local-preview/runtime.yaml'),
      '-f',
      file('environments/minimal-demo/runtime.yaml'),
      '--set',
      'maintenance=true,network.oidcCidrs={172.18.0.4/32}',
      '--set-json',
      `rebuildCurrentObserver=${JSON.stringify(observer)}`,
      ...flags,
    ]),
  );
}

export function checkProjectionObserver(tools, apps) {
  const resources = renderProjectedRuntime(tools, apps);
  const gatewayNamespace = apps.replace(/-apps$/u, '-gateway');
  const gateways = resources.filter(({ kind }) => kind === 'Gateway');
  assert.equal(gateways.length, 1);
  assert.deepEqual(gateways[0].metadata, {
    namespace: gatewayNamespace,
    name: 'fleetiq',
  });
  assert.deepEqual(gateways[0].spec, {
    gatewayClassName: 'cilium',
    listeners: [
      {
        name: 'https',
        hostname: 'fleet.local.test',
        port: 8443,
        protocol: 'HTTPS',
        tls: {
          mode: 'Terminate',
          certificateRefs: [{ group: '', kind: 'Secret', name: 'fleet-tls' }],
        },
        allowedRoutes: {
          namespaces: {
            from: 'Selector',
            selector: { matchLabels: { 'kubernetes.io/metadata.name': apps } },
          },
        },
      },
    ],
  });
  const routes = resources.filter(({ kind }) => kind === 'HTTPRoute');
  assert.equal(routes.length, 1);
  assert.deepEqual(routes[0].metadata, { namespace: apps, name: 'fleetiq' });
  assert.deepEqual(routes[0].spec, {
    parentRefs: [
      {
        group: 'gateway.networking.k8s.io',
        kind: 'Gateway',
        namespace: gatewayNamespace,
        name: 'fleetiq',
        sectionName: 'https',
      },
    ],
    hostnames: ['fleet.local.test'],
    rules: [
      {
        matches: [
          {
            method: 'GET',
            path: {
              type: 'Exact',
              value:
                '/api/v1/tenants/pilot:tenant/assets/asset-1/properties/temperature/versions/2/current',
            },
          },
        ],
        backendRefs: [
          {
            group: '',
            kind: 'Service',
            name: 'fleetiq-rebuild-current-observer',
            port: 8080,
            weight: 1,
          },
        ],
      },
    ],
  });
  const network = resources.find(
    ({ kind, metadata }) =>
      kind === 'CiliumNetworkPolicy' &&
      metadata.name === 'fleetiq-rebuild-current-observer',
  );
  assert.deepEqual(network.spec.ingress, [
    {
      fromEntities: ['ingress'],
      toPorts: [{ ports: [{ port: '8080', protocol: 'TCP' }] }],
    },
  ]);
  assert.equal(network.spec.egress.length, 3);
  assert.deepEqual(network.spec.egress[2], {
    toEntities: ['kube-apiserver'],
    toPorts: [{ ports: [{ port: '6443', protocol: 'TCP' }] }],
  });
  for (const { metadata, spec } of resources.filter(
    ({ kind }) => kind === 'Deployment',
  )) {
    const {
      containers: [container],
      volumes,
    } = spec.template.spec;
    const review = Object.fromEntries(
      container.env
        .filter(({ name }) => name.startsWith('FLEETIQ_KUBERNETES_TOKEN_REVIEW_'))
        .map(({ name, value }) => [name, value]),
    );
    if (metadata.name !== 'fleetiq-rebuild-current-observer') {
      assert.deepEqual(review, {});
      continue;
    }
    assert.equal(
      container.image,
      'ghcr.io/stanimirivanov/fleetiq-platform@sha256:0767d6fa708a3bf84c6725c06e90c47f891d84606d3d708aa526f5f8377ec849',
    );
    assert.deepEqual(review, {
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_API_ORIGIN: 'https://kubernetes.default.svc',
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_CA_BUNDLE: '/etc/fleetiq/token-review/ca.crt',
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_REVIEWER_TOKEN_FILE:
        '/etc/fleetiq/token-review/token',
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_IDENTITY_AUTHORITY:
        'kubernetes:5bea20f1-c9e2-459b-9980-dd3c0021bcce',
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_SERVICE_ACCOUNT_UID:
        'ac94f079-4ac8-4086-b4e7-cf747d124c85',
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_AUDIENCE: 'fleetiq-projection-reader',
    });
    assert.equal(
      container.env.some(
        ({ name }) => name.includes('OIDC') || name === 'FLEETIQ_BROWSER_ORIGIN',
      ),
      false,
    );
    assert.deepEqual(
      volumes.find(({ name }) => name === 'token-review').projected.sources,
      [
        { serviceAccountToken: { expirationSeconds: 600, path: 'token' } },
        {
          configMap: {
            name: 'kube-root-ca.crt',
            items: [{ key: 'ca.crt', path: 'ca.crt' }],
          },
        },
      ],
    );
  }
  return { resources: resources.length, schemas: validateSchemas(tools, resources) };
}

function renderProjectionReader(tools, apps, projectionReader, flags = [], scope) {
  return renderProjectedRuntime(
    tools,
    apps,
    [
      '--show-only',
      'templates/projection-reader.yaml',
      '--set-json',
      `projectionReader=${JSON.stringify(projectionReader)}`,
      ...flags,
    ],
    scope,
  );
}

const readerAttempt = {
  phase: 'pod',
  attempt: 'attempt-01',
  audience: 'fleetiq-projection-reader',
  gatewayAddress: '172.18.0.4',
  observerServiceAddress: '10.96.40.2',
  observerPodAddress: '10.244.1.12',
};

const stalledGetAttempt = {
  ...readerAttempt,
  qualification: 'stalled-get',
};

const recoveryScope = {
  tenant: 'tenant-recovery-normal',
  asset: 'asset',
  property: 'electrical.voltage',
  version: 1,
};

const recoveryAttempt = {
  ...readerAttempt,
  qualification: 'recovery',
  readerImage: `registry.invalid/staged-python@sha256:${'a'.repeat(64)}`,
};

const copiedLabelAttempt = {
  phase: 'pod',
  attempt: 'attempt-04',
  gatewayAddress: readerAttempt.gatewayAddress,
  copiedLabelAttempt: readerAttempt.attempt,
};

export function checkProjectionReaderPod(tools, apps) {
  const name = 'fleetiq-projection-reader-attempt-01';
  const setup = renderProjectionReader(tools, apps, {
    phase: 'account',
    attempt: 'attempt-01',
  });
  assert.deepEqual(setup.map(({ kind }) => kind).sort(), [
    'CiliumNetworkPolicy',
    'ServiceAccount',
  ]);
  const account = setup.find(({ kind }) => kind === 'ServiceAccount');
  assert.equal(account.metadata.name, name);
  assert.equal(account.automountServiceAccountToken, false);
  const policy = setup.find(({ kind }) => kind === 'CiliumNetworkPolicy');
  const observer = 'fleetiq-rebuild-current-observer';
  const nonRoutine = [
    { key: 'k8s-infrastructure.io/demo-routine', operator: 'DoesNotExist' },
  ];
  assert.deepEqual(
    policy,
    {
      apiVersion: 'cilium.io/v2',
      kind: 'CiliumNetworkPolicy',
      metadata: { namespace: apps, name },
      spec: {
        endpointSelector: {
          matchLabels: {
            'app.kubernetes.io/name': name,
            'io.cilium.k8s.policy.serviceaccount': name,
          },
          matchExpressions: nonRoutine,
        },
        egress: [
          {
            toEntities: ['host'],
            toPorts: [{ ports: [{ port: '8443', protocol: 'TCP' }] }],
          },
          {
            toEndpoints: [
              {
                matchLabels: {
                  'k8s:io.kubernetes.pod.namespace': apps,
                  'app.kubernetes.io/name': observer,
                  'io.cilium.k8s.policy.serviceaccount': observer,
                },
                matchExpressions: nonRoutine,
              },
            ],
            toPorts: [{ ports: [{ port: '8080', protocol: 'TCP' }] }],
          },
        ],
      },
    },
    'Expected the exact reader egress policy',
  );
  const recoveryAccount = {
    phase: 'account',
    attempt: 'attempt-01',
    qualification: 'recovery',
  };
  assert.throws(
    () => renderProjectionReader(tools, apps, recoveryAccount),
    /helm template/u,
    'The status grant is limited to the scoped synthetic rehearsal',
  );
  const recoverySetup = renderProjectionReader(
    tools,
    apps,
    recoveryAccount,
    [],
    recoveryScope,
  );
  const statusName = `${name}-status`;
  const statusMetadata = { namespace: apps, name: statusName };
  assert.deepEqual(
    recoverySetup.filter(({ metadata }) => metadata.name === name),
    setup,
  );
  assert.deepEqual(
    recoverySetup.filter(({ metadata }) => metadata.name !== name),
    [
      {
        apiVersion: 'v1',
        kind: 'ServiceAccount',
        metadata: statusMetadata,
        automountServiceAccountToken: false,
      },
      {
        apiVersion: 'rbac.authorization.k8s.io/v1',
        kind: 'Role',
        metadata: statusMetadata,
        rules: [
          {
            apiGroups: [''],
            resources: ['pods', 'pods/log'],
            resourceNames: [name],
            verbs: ['get'],
          },
        ],
      },
      {
        apiVersion: 'rbac.authorization.k8s.io/v1',
        kind: 'RoleBinding',
        metadata: statusMetadata,
        roleRef: {
          apiGroup: 'rbac.authorization.k8s.io',
          kind: 'Role',
          name: statusName,
        },
        subjects: [{ kind: 'ServiceAccount', namespace: apps, name: statusName }],
      },
    ],
  );
  const [pod, ...unexpected] = renderProjectionReader(tools, apps, readerAttempt);
  assert.deepEqual(unexpected, []);
  const resources = [...setup, pod];
  assert.equal(pod.kind, 'Pod');
  assert.equal(pod.metadata.name, name);
  assert.equal(pod.metadata.ownerReferences, undefined);
  assert.equal(pod.spec.restartPolicy, 'Never');
  assert.equal(pod.spec.activeDeadlineSeconds, 600);
  assert.equal(pod.spec.automountServiceAccountToken, false);
  assert.equal(pod.spec.serviceAccountName, name);
  assert.equal(pod.spec.resources, undefined);
  assert.equal(pod.metadata.annotations, undefined);
  assert.equal(pod.metadata.finalizers, undefined);
  assert.deepEqual(pod.spec.volumes[0].projected.sources, [
    {
      serviceAccountToken: {
        audience: 'fleetiq-projection-reader',
        expirationSeconds: 600,
        path: 'token',
      },
    },
    {
      configMap: {
        name: 'fleetiq-projection-reader-gateway-ca',
        items: [{ key: 'ca.crt', path: 'ca.crt' }],
      },
    },
  ]);
  const [reader] = pod.spec.containers;
  assert.equal(pod.spec.containers.length, 1);
  assert.deepEqual(reader.resources, {
    requests: { cpu: '25m', memory: '16Mi' },
    limits: { cpu: '100m', memory: '32Mi' },
  });
  assert.equal(
    reader.image,
    'docker.io/curlimages/curl:8.23.0@sha256:a134550be58ab783810e613ae96fd253c38f7bdd16d9bf9be350700c7a29ac06',
  );
  const transportArgs = [
    '--disable',
    '--silent',
    '--noproxy',
    '*',
    '--proto',
    '=https',
  ];
  const gatewayArgs = [
    '--cacert',
    '/etc/fleetiq/projection-reader/ca.crt',
    '--connect-to',
    'fleet.local.test:18443:172.18.0.4:8443',
  ];
  const bearerArgs = [
    '--variable',
    'reader_token@/etc/fleetiq/projection-reader/token',
    '--expand-header',
    'Authorization: Bearer {{reader_token:trim}}',
  ];
  const url =
    'https://fleet.local.test:18443/api/v1/tenants/pilot:tenant/assets/asset-1/properties/temperature/versions/2/current';
  const writeOut =
    'http=%{http_code} connects=%{num_connects} tcp=%{time_connect} exit=%{exitcode}\\n';
  assert.deepEqual(reader.command, ['/bin/sh', '-ec']);
  assert.deepEqual(
    reader.args.slice(1),
    [
      'reader',
      'http://10.96.40.2:8080/',
      'http://10.244.1.12:8080/',
      ...transportArgs,
      '--max-time',
      '8',
      ...gatewayArgs,
      ...bearerArgs,
      '--output',
      '/dev/null',
      '--write-out',
      `gateway ${writeOut}`,
      url,
    ],
    'Expected the reviewed reader direct probes and exact credentialed Gateway request',
  );
  assert.equal(
    reader.args[0],
    [
      'probe_observer() {',
      "  curl --disable --silent --noproxy '*' --proto '=http' \\",
      '    --connect-timeout 2 --max-time 4 --output /dev/null \\',
      `    --write-out "$1 ${writeOut}" "$2" || :`,
      '}',
      'probe_observer observer-service "$1"',
      'probe_observer observer-pod "$2"',
      'shift 2',
      'curl "$@" || :',
      'exec sleep 600',
    ].join('\n'),
    'Expected the reviewed reader direct probes without credentials',
  );
  const [copied, ...extra] = renderProjectionReader(tools, apps, copiedLabelAttempt);
  assert.deepEqual(extra, []);
  assert.equal(copied.kind, 'Pod');
  assert.equal(copied.metadata.name, 'fleetiq-projection-reader-attempt-04');
  assert.deepEqual(
    copied.metadata.labels,
    pod.metadata.labels,
    'Expected the reviewed copied-label control',
  );
  assert.equal(
    copied.spec.serviceAccountName,
    copied.metadata.name,
    'Expected the reviewed copied-label control ServiceAccount',
  );
  assert.equal(copied.spec.automountServiceAccountToken, false);
  assert.deepEqual(
    copied.spec.volumes[0].projected.sources,
    [
      {
        configMap: {
          name: 'fleetiq-projection-reader-gateway-ca',
          items: [{ key: 'ca.crt', path: 'ca.crt' }],
        },
      },
    ],
    'Expected the reviewed copied-label control to project only public trust',
  );
  assert.deepEqual(copied.spec.containers[0].command, ['/bin/sh', '-ec']);
  assert.deepEqual(
    copied.spec.containers[0].args,
    [
      'curl "$@" || :; exec sleep 600',
      'copied-label',
      ...transportArgs,
      '--max-time',
      '8',
      ...gatewayArgs,
      '--output',
      '/dev/null',
      '--write-out',
      `copied-label ${writeOut}`,
      url,
    ],
    'Expected the reviewed copied-label control without credentials',
  );
  const alternateListener = ['--set', 'gateway.listenerPort=9443'];
  const [alternateReader] = renderProjectionReader(
    tools,
    apps,
    readerAttempt,
    alternateListener,
  );
  assert(
    alternateReader.spec.containers[0].args.includes(
      'fleet.local.test:18443:172.18.0.4:9443',
    ),
  );
  assert.throws(
    () => renderProjectionReader(tools, apps, stalledGetAttempt, alternateListener),
    /helm template/u,
    'The stalled GET fixture must match the reviewed Gateway listener port',
  );
  const [stalled, ...extraStalled] = renderProjectionReader(
    tools,
    apps,
    stalledGetAttempt,
  );
  assert.deepEqual(extraStalled, []);
  const [stalledReader] = stalled.spec.containers;
  assert.deepEqual(stalledReader.command, reader.command);
  assert.deepEqual(stalledReader.args, [
    ...reader.args.slice(0, 4),
    ...transportArgs,
    '--http1.1',
    '--rate',
    '1/3s',
    '--max-time',
    '35',
    ...gatewayArgs,
    ...bearerArgs,
    '--write-out',
    '%{stderr}gateway-stall url=%{urlnum} http=%{http_code} connects=%{num_connects} ssl=%{ssl_verify_result} local=%{local_port} connection=%{conn_id} sent=%{time_posttransfer} first=%{time_starttransfer} total=%{time_total} exit=%{exitcode}\\n',
    ...Array.from({ length: 16 }, () => ['--out-null', url]).flat(),
  ]);
  assert.deepEqual(stalled, {
    ...pod,
    spec: {
      ...pod.spec,
      containers: [{ ...reader, args: stalledReader.args }],
    },
  });
  for (const tenant of ['tenant-recovery-normal', 'tenant-recovery-lost-response']) {
    const [recoveryPod, ...extraRecovery] = renderProjectionReader(
      tools,
      apps,
      recoveryAttempt,
      [],
      { ...recoveryScope, tenant },
    );
    assert.deepEqual(extraRecovery, []);
    const [recoveryReader] = recoveryPod.spec.containers;
    assert.deepEqual(recoveryReader.command, ['python3', '-I', '-u', '-c']);
    assert.deepEqual(recoveryReader.args.slice(1), [
      'fleet.local.test',
      '18443',
      '172.18.0.4',
      `/api/v1/tenants/${tenant}/assets/asset/properties/electrical.voltage/versions/1/current`,
    ]);
    assert.equal(
      recoveryReader.args[0],
      readFileSync(
        file('charts/fleetiq-runtime/files/projection-reader-recovery.py'),
        'utf8',
      ).trimEnd(),
    );
    assert.deepEqual(recoveryPod, {
      ...pod,
      spec: {
        ...pod.spec,
        containers: [
          {
            ...reader,
            image: recoveryAttempt.readerImage,
            command: recoveryReader.command,
            args: recoveryReader.args,
          },
        ],
      },
    });
    resources.push(recoveryPod);
  }
  for (const scope of [
    { ...recoveryScope, tenant: 'tenant-lifecycle' },
    { ...recoveryScope, asset: 'other' },
    { ...recoveryScope, property: 'electrical.current' },
    { ...recoveryScope, version: 2 },
  ]) {
    assert.throws(
      () => renderProjectionReader(tools, apps, recoveryAttempt, [], scope),
      /helm template/u,
    );
  }
  for (const [selection, flags] of [
    [recoveryAttempt, alternateListener],
    [{ ...recoveryAttempt, readerImage: 'registry.invalid/staged-python:latest' }, []],
    [{ ...readerAttempt, qualification: 'recovery' }, []],
    [{ ...stalledGetAttempt, readerImage: recoveryAttempt.readerImage }, []],
    [{ ...recoveryAttempt, audience: 'fleetiq-projection-reader-negative' }, []],
  ]) {
    assert.throws(
      () => renderProjectionReader(tools, apps, selection, flags, recoveryScope),
      /helm template/u,
    );
  }
  for (const invalid of [
    { phase: 'account', attempt: readerAttempt.attempt, qualification: 'stalled-get' },
    { ...copiedLabelAttempt, qualification: 'stalled-get' },
    { ...stalledGetAttempt, audience: 'fleetiq-projection-reader-negative' },
    { ...readerAttempt, qualification: 'arbitrary' },
  ]) {
    assert.throws(() => renderProjectionReader(tools, apps, invalid), /helm template/u);
  }
  resources.push(
    copied,
    stalled,
    ...recoverySetup.filter(({ metadata }) => metadata.name === statusName),
  );
  return { resources: resources.length, schemas: validateSchemas(tools, resources) };
}

export function checkProjectionReaderControls(tools, apps) {
  const base = [
    'template',
    'projection',
    file('charts/fleetiq-minimal-demo-operations'),
    '--namespace',
    apps,
    '--kube-version',
    toolsLock.kubernetes,
  ];
  const render = (operation, flags = []) =>
    documents(
      tools.helm([...base, '--set-string', `operation=${operation}`, ...flags]),
    );
  const reviewer = render('projection-reviewer-grant');
  assert.deepEqual(reviewer.map(({ kind }) => kind).sort(), [
    'ClusterRole',
    'ClusterRoleBinding',
  ]);
  const role = reviewer.find(({ kind }) => kind === 'ClusterRole');
  assert.deepEqual(role.rules, [
    {
      apiGroups: ['authentication.k8s.io'],
      resources: ['tokenreviews'],
      verbs: ['create'],
    },
  ]);
  assert.deepEqual(
    reviewer.find(({ kind }) => kind === 'ClusterRoleBinding').subjects,
    [
      {
        kind: 'ServiceAccount',
        namespace: apps,
        name: 'fleetiq-rebuild-current-observer',
      },
    ],
  );
  const reader = {
    attempt: 'attempt-01',
    launcher: 'projection-launcher',
    witness:
      'system:serviceaccount:qual-projection-177-operations:fleetiq-projection-witness',
    worker: 'fleetiq-projection-177-worker',
    audience: 'fleetiq-projection-reader',
  };
  const directory = mkdtempSync(resolve(tmpdir(), 'fleetiq-projection-admission-'));
  try {
    const options = [
      [readerAttempt, reader],
      [stalledGetAttempt, reader],
      [recoveryAttempt, reader],
      [
        copiedLabelAttempt,
        {
          attempt: copiedLabelAttempt.attempt,
          copiedLabelAttempt: copiedLabelAttempt.copiedLabelAttempt,
          launcher: 'projection-copied-label-launcher',
          witness: reader.witness,
          worker: reader.worker,
        },
      ],
    ];
    const resources = [...reviewer];
    for (const [selection, guardInputs] of options) {
      const recovery = selection.qualification === 'recovery';
      const [pod] = renderProjectionReader(
        tools,
        apps,
        selection,
        [],
        recovery ? recoveryScope : undefined,
      );
      const approvedPod = resolve(directory, `${selection.attempt}.yaml`);
      writeFileSync(approvedPod, stringify(pod));
      for (const phase of ['admit', 'retire']) {
        const admitted = phase === 'admit';
        const guard = render('projection-reader-guard', [
          ...(admitted ? ['--set-file', `projectionReaderPod=${approvedPod}`] : []),
          '--set-json',
          `projectionReaderGuard=${JSON.stringify({ ...guardInputs, phase })}`,
        ]);
        checkReaderAdmission(
          guard,
          apps,
          pod.metadata.name,
          guardInputs,
          admitted,
          selection.qualification ? pod.spec.containers[0].args : undefined,
          recovery ? pod.spec.containers[0] : undefined,
        );
        resources.push(...guard);
      }
    }
    return { resources: resources.length, schemas: validateSchemas(tools, resources) };
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

function checkReaderAdmission(
  resources,
  apps,
  pod,
  { launcher, witness, copiedLabelAttempt },
  admitted,
  qualifiedArgs,
  recoveryReader,
) {
  const admission = 'Expected the reviewed reader admission';
  const grants = 'Expected the reviewed reader grants';
  assert.deepEqual(
    resources.map(({ kind }) => kind).sort(),
    [
      'Role',
      'Role',
      'RoleBinding',
      'RoleBinding',
      'ValidatingAdmissionPolicy',
      'ValidatingAdmissionPolicyBinding',
    ],
    admission,
  );
  const namespacePolicy = `${apps}-${pod}`;
  const policy = resources.find(({ kind }) => kind === 'ValidatingAdmissionPolicy');
  assert.equal(policy.metadata.name, namespacePolicy, admission);
  const { matchConditions, validations, ...spec } = policy.spec;
  const core = { apiGroups: [''], apiVersions: ['v1'] };
  assert.deepEqual(
    spec,
    {
      failurePolicy: 'Fail',
      matchConstraints: {
        resourceRules: [
          { ...core, operations: ['CREATE', 'UPDATE'], resources: ['pods', 'secrets'] },
          { ...core, operations: ['CREATE'], resources: ['serviceaccounts/token'] },
          {
            ...core,
            operations: ['CONNECT', 'CREATE', 'UPDATE', 'DELETE'],
            resources: [
              'pods/exec',
              'pods/attach',
              'pods/portforward',
              'pods/proxy',
              'pods/ephemeralcontainers',
              'pods/resize',
            ],
          },
          ...(admitted
            ? [{ ...core, operations: ['UPDATE'], resources: ['pods/status'] }]
            : []),
        ],
      },
      variables: [
        { name: 'reviewObject', expression: 'dyn(object)' },
        { name: 'priorObject', expression: 'dyn(oldObject)' },
      ],
    },
    admission,
  );
  assert.equal(matchConditions?.length, 1, admission);
  assert.equal(matchConditions[0].name, 'named-reader-and-its-credential', admission);
  // Pin the reviewed CEL for this concrete fixture without duplicating the rule.
  // Changes must review the full rendered condition and validation, including
  // operator precedence, before changing these fingerprints.
  assert.equal(
    sha256(matchConditions[0].expression),
    copiedLabelAttempt
      ? '9b225e1b97b85cf83554af76ce0801de9b2abffe7630ae7e1080a02b892d30f4'
      : '4b2c5074a1875a7dc6078bf3414e3995c5c67d401300495602a76e62d1ed57ab',
    admission,
  );
  assert.equal(validations?.length, 1, admission);
  if (admitted) {
    if (qualifiedArgs) {
      const literal = /container\.args == (\[.*\]) &&\s+container\.volumeMounts/u.exec(
        validations[0].expression,
      );
      assert(literal, admission);
      assert.deepEqual(JSON.parse(literal[1]), qualifiedArgs, admission);
    }
    if (recoveryReader) {
      assert(
        validations[0].expression.includes(
          `container.command == ${JSON.stringify(recoveryReader.command)}`,
        ) &&
          validations[0].expression.includes(
            `container.image == ${JSON.stringify(recoveryReader.image)}`,
          ),
        admission,
      );
    } else {
      assert.equal(
        sha256(validations[0].expression),
        copiedLabelAttempt
          ? 'c9b9b77cff45eae19c53c246f3666610c8e67496bed32819083d29f3c2b0c777'
          : qualifiedArgs
            ? 'e2269e1c486d25af4ae27cb45881d56e81984806a44af58b22319653b0056e63'
            : 'b218914a5ee3a717482fb18bfb3159bf70274f64988f7fc503166c4d91b79c48',
        admission,
      );
    }
  } else {
    assert.equal(validations[0].expression, 'false', admission);
  }
  const binding = resources.find(
    ({ kind }) => kind === 'ValidatingAdmissionPolicyBinding',
  );
  assert.equal(binding.metadata.name, namespacePolicy, admission);
  assert.deepEqual(
    binding.spec,
    {
      policyName: namespacePolicy,
      validationActions: ['Deny'],
      matchResources: {
        namespaceSelector: { matchLabels: { 'kubernetes.io/metadata.name': apps } },
      },
    },
    admission,
  );

  const named = (resource, verbs) => ({
    apiGroups: [''],
    resources: [resource],
    resourceNames: [pod],
    verbs,
  });
  for (const [suffix, subjects, rules] of [
    [
      'launcher',
      admitted ? [launcher] : [],
      [{ apiGroups: [''], resources: ['pods'], verbs: ['create'] }],
    ],
    [
      'witness',
      [witness],
      [
        named('pods', ['get']),
        ...(admitted ? [named('pods/log', ['get'])] : []),
        ...(admitted && !copiedLabelAttempt
          ? [named('pods/exec', ['create', 'get'])]
          : []),
      ],
    ],
  ]) {
    const name = `${pod}-${suffix}`;
    const role = resources.find(
      ({ kind, metadata }) => kind === 'Role' && metadata.name === name,
    );
    const grant = resources.find(
      ({ kind, metadata }) => kind === 'RoleBinding' && metadata.name === name,
    );
    assert.equal(role?.metadata.namespace, apps, grants);
    assert.deepEqual(role.rules, rules, grants);
    assert.equal(grant?.metadata.namespace, apps, grants);
    const apiGroup = 'rbac.authorization.k8s.io';
    assert.deepEqual(grant.roleRef, { apiGroup, kind: 'Role', name }, grants);
    assert.deepEqual(
      grant.subjects,
      subjects.map((name) => ({ apiGroup, kind: 'User', name })),
      grants,
    );
  }
}
