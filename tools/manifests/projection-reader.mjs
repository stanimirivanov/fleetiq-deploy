import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { stringify } from 'yaml';
import { root } from '../process.mjs';
import { documents, validateSchemas } from './render.mjs';
import { sha256, toolsLock } from './toolchain.mjs';

const file = (...parts) => resolve(root, ...parts);

function renderProjectedRuntime(tools, apps, flags = []) {
  const observer = {
    tenant: 'pilot:tenant',
    asset: 'asset-1',
    property: 'temperature',
    version: 2,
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

function renderProjectionReader(tools, apps, projectionReader) {
  return renderProjectedRuntime(tools, apps, [
    '--show-only',
    'templates/projection-reader.yaml',
    '--set-json',
    `projectionReader=${JSON.stringify(projectionReader)}`,
  ]);
}

const readerAttempt = {
  phase: 'pod',
  attempt: 'attempt-01',
  audience: 'fleetiq-projection-reader',
  gatewayAddress: '172.18.0.4',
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
  assert(
    reader.args.includes(
      'https://fleet.local.test:18443/api/v1/tenants/pilot:tenant/assets/asset-1/properties/temperature/versions/2/current',
    ),
  );
  assert(reader.args.includes('fleet.local.test:18443:172.18.0.4:8443'));
  assert(reader.args.includes('--expand-header'));
  assert(reader.args.includes('Authorization: Bearer {{reader_token:trim}}'));
  assert(reader.args.includes('reader_token@/etc/fleetiq/projection-reader/token'));
  assert(reader.args.includes('/etc/fleetiq/projection-reader/ca.crt'));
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
    const approvedPod = resolve(directory, 'pod.yaml');
    const [pod] = renderProjectionReader(tools, apps, readerAttempt);
    writeFileSync(approvedPod, stringify(pod));
    const guard = (phase) =>
      render('projection-reader-guard', [
        ...(phase === 'admit'
          ? ['--set-file', `projectionReaderPod=${approvedPod}`]
          : []),
        '--set-json',
        `projectionReaderGuard=${JSON.stringify({ ...reader, phase })}`,
      ]);
    const live = guard('admit');
    const closed = guard('retire');
    const resources = [...reviewer, ...live, ...closed];
    checkReaderAdmission(live, apps, pod.metadata.name, reader, true);
    checkReaderAdmission(closed, apps, pod.metadata.name, reader, false);
    return { resources: resources.length, schemas: validateSchemas(tools, resources) };
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

function checkReaderAdmission(resources, apps, pod, { launcher, witness }, admitted) {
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
    '4b2c5074a1875a7dc6078bf3414e3995c5c67d401300495602a76e62d1ed57ab',
    admission,
  );
  assert.equal(validations?.length, 1, admission);
  if (admitted) {
    assert.equal(
      sha256(validations[0].expression),
      '89ac57b9825c4fe61e6b4aaa90414b17be9bf7f29f410035085b8a4a7ef7957d',
      admission,
    );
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
        ...(admitted
          ? [named('pods/log', ['get']), named('pods/exec', ['create', 'get'])]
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
