import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { stringify } from 'yaml';
import { root } from '../process.mjs';
import { documents, validateSchemas } from './render.mjs';
import { toolsLock } from './toolchain.mjs';

const file = (...parts) => resolve(root, ...parts);

export function checkProjectionObserver(tools, apps) {
  const base = [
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
  ];
  const clusterUid = '5bea20f1-c9e2-459b-9980-dd3c0021bcce';
  const serviceAccountUid = 'ac94f079-4ac8-4086-b4e7-cf747d124c85';
  const resources = documents(
    tools.helm([
      ...base,
      '--set-json',
      `rebuildCurrentObserver=${JSON.stringify({
        tenant: 'pilot:tenant',
        asset: 'asset-1',
        property: 'temperature',
        version: 2,
        tokenReview: { clusterUid, serviceAccountUid },
      })}`,
    ]),
  );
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
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_IDENTITY_AUTHORITY: `kubernetes:${clusterUid}`,
      FLEETIQ_KUBERNETES_TOKEN_REVIEW_SERVICE_ACCOUNT_UID: serviceAccountUid,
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
  const base = [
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
    'maintenance=true',
    '--set-json',
    'rebuildCurrentObserver={"tenant":"pilot:tenant","asset":"asset-1","property":"temperature","version":2,"tokenReview":{"clusterUid":"5bea20f1-c9e2-459b-9980-dd3c0021bcce","serviceAccountUid":"ac94f079-4ac8-4086-b4e7-cf747d124c85"}}',
  ];
  return documents(
    tools.helm([
      ...base,
      '--show-only',
      'templates/projection-reader.yaml',
      '--set-json',
      `projectionReader=${JSON.stringify(projectionReader)}`,
    ]),
  );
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
    assert(!live.some(({ kind }) => kind.startsWith('Cluster') || kind === 'Job'));
    const name = `${apps}-fleetiq-projection-reader-attempt-01`;
    const policy = live.find(({ kind }) => kind === 'ValidatingAdmissionPolicy');
    assert.equal(policy.metadata.name, name);
    assert.equal(policy.spec.failurePolicy, 'Fail');
    assert(
      policy.spec.matchConstraints.resourceRules.some(({ resources }) =>
        resources.includes('serviceaccounts/token'),
      ),
    );
    assert(
      policy.spec.matchConstraints.resourceRules.some(({ resources }) =>
        resources.includes('pods/exec'),
      ),
    );
    const binding = live.find(
      ({ kind }) => kind === 'ValidatingAdmissionPolicyBinding',
    );
    assert.deepEqual(binding.spec.validationActions, ['Deny']);
    assert.deepEqual(binding.spec.matchResources.namespaceSelector.matchLabels, {
      'kubernetes.io/metadata.name': apps,
    });
    assert.equal(
      closed.find(({ kind }) => kind === 'ValidatingAdmissionPolicy').spec
        .validations[0].expression,
      'false',
    );
    assert(
      live
        .filter(({ kind }) => kind === 'RoleBinding')
        .every(({ subjects }) => subjects.length === 1),
    );
    assert.deepEqual(
      closed.find(
        ({ kind, metadata }) =>
          kind === 'RoleBinding' && metadata.name.endsWith('-launcher'),
      ).subjects,
      [],
    );
    assert.deepEqual(
      closed.find(
        ({ kind, metadata }) => kind === 'Role' && metadata.name.endsWith('-witness'),
      ).rules,
      [
        {
          apiGroups: [''],
          resources: ['pods'],
          resourceNames: [pod.metadata.name],
          verbs: ['get'],
        },
      ],
    );
    return { resources: resources.length, schemas: validateSchemas(tools, resources) };
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}
