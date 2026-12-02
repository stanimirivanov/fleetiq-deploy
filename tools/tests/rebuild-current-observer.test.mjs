import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import test from 'node:test';
import { stringify } from 'yaml';
import {
  checkProjectionObserver,
  checkProjectionReaderControls,
  checkProjectionReaderPod,
} from '../manifests/projection-reader.mjs';
import { checkRebuildObserverRuntime } from '../manifests/rebuild-current-observer.mjs';
import { checkRebuildOwnerWorkflows } from '../manifests/rebuild-current-owner.mjs';
import { documents } from '../manifests/render.mjs';
import { manifestTools, toolsLock } from '../manifests/toolchain.mjs';
import { root } from '../process.mjs';

const tools = manifestTools();
const file = (...parts) => resolve(root, ...parts);
const selection = JSON.parse(
  readFileSync(file('environments/minimal-demo/backend.json'), 'utf8'),
);
const selectionInput = { consumer: 'qual-fleet', image: selection.backend.reference };

test('the fenced runtime qualifies its exact GET, checked observer and scoped network', () => {
  const { resources, schemas } = checkRebuildObserverRuntime(tools, selectionInput);
  assert.equal(schemas, resources);
});

test('the runtime refuses an unfenced observer or an invalid route selection', () => {
  for (const [flag, replacement] of [
    ['maintenance=true', 'maintenance=false'],
    [
      'rebuildCurrentObserver.tenant=pilot:tenant',
      'rebuildCurrentObserver.tenant=pilot/tenant',
    ],
    [
      'rebuildCurrentObserver.tenant=pilot:tenant',
      'rebuildCurrentObserver.tenant=pilot%2Ftenant',
    ],
    ['rebuildCurrentObserver.version=2', 'rebuildCurrentObserver.version=0'],
  ]) {
    assert.throws(
      () =>
        checkRebuildObserverRuntime(
          {
            ...tools,
            helm(args) {
              if (!args.includes('rebuildCurrentObserver.version=2'))
                return tools.helm(args);
              return tools.helm(args.map((arg) => (arg === flag ? replacement : arg)));
            },
          },
          selectionInput,
        ),
      /helm template/u,
    );
  }
});

test('the observer requires exactly one private IPv4 issuer host route', () => {
  for (const cidrs of [
    '172.18.0.0/24',
    '203.0.113.10/32',
    '127.0.0.1/32',
    '172.15.0.1/32',
    '172.32.0.1/32',
    '10.0.256.1/32',
    '10.0.0.01/32',
    '10.0.0.1/32,192.168.1.2/32',
  ]) {
    assert.throws(
      () =>
        checkRebuildObserverRuntime(
          {
            ...tools,
            helm(args) {
              if (!args.includes('rebuildCurrentObserver.version=2'))
                return tools.helm(args);
              return tools.helm([...args, '--set', `network.oidcCidrs={${cidrs}}`]);
            },
          },
          selectionInput,
        ),
      /helm template/u,
      cidrs,
    );
  }
});

test('manifest qualification rejects broadening the observer route', () => {
  const weakened = {
    ...tools,
    helm(args) {
      const output = tools.helm(args);
      if (!args.includes('rebuildCurrentObserver.version=2')) return output;
      return output.replace('type: Exact', 'type: PathPrefix');
    },
  };
  assert.throws(
    () => checkRebuildObserverRuntime(weakened, selectionInput),
    /PathPrefix/u,
  );
});

test('manifest qualification rejects removing either observer routine-marker exclusion', () => {
  const observer = 'fleetiq-rebuild-current-observer';
  for (const [name, selector] of [
    [observer, (spec) => spec.endpointSelector],
    [`${observer}-postgres`, (spec) => spec.ingress[0].fromEndpoints[0]],
  ]) {
    const weakened = {
      ...tools,
      helm(args) {
        const output = tools.helm(args);
        if (!args.includes('rebuildCurrentObserver.version=2')) return output;
        const rendered = documents(output);
        const { spec } = rendered.find(
          ({ kind, metadata }) =>
            kind === 'CiliumNetworkPolicy' && metadata.name === name,
        );
        delete selector(spec).matchExpressions;
        return rendered.map((resource) => stringify(resource)).join('---\n');
      },
    };
    assert.throws(
      () => checkRebuildObserverRuntime(weakened, selectionInput),
      /DoesNotExist/u,
      name,
    );
  }
});

test('the observer login is admitted with the rebuild and disabled whenever the owner is admitted', () => {
  for (const [phase, logins] of [
    ['rebuild-current-observer-owner', ['fleetiq_migrator']],
    [
      'rebuild-current-observer',
      ['fleetiq_rebuild_current', 'fleetiq_rebuild_current_observer'],
    ],
  ]) {
    const rendered = documents(
      tools.helm([
        'template',
        'fleetiq',
        file('charts/fleetiq-data'),
        '--namespace',
        'qual-fleet-data',
        '--kube-version',
        toolsLock.kubernetes,
        '--values',
        file('environments/minimal-demo/data.yaml'),
        '--values',
        file(`environments/minimal-demo/${phase}.yaml`),
      ]),
    );
    const cluster = rendered.find(({ kind }) => kind === 'Cluster');
    const roles = rendered
      .filter(({ kind }) => kind === 'DatabaseRole')
      .map(({ spec }) => spec);
    assert.deepEqual(
      [...cluster.spec.managed.roles, ...roles]
        .filter(({ login }) => login)
        .map(({ name }) => name),
      logins,
    );
    assert.deepEqual(cluster.spec.postgresql.pg_hba, [
      ...logins.map((name) => `hostssl fleetiq ${name} all scram-sha-256`),
      'host all all all reject',
    ]);
    const login = logins.includes('fleetiq_rebuild_current_observer');
    assert.deepEqual(
      roles.find(({ name }) => name === 'fleetiq_rebuild_current_observer'),
      {
        cluster: { name: 'fleetiq-db' },
        name: 'fleetiq_rebuild_current_observer',
        databaseRoleReclaimPolicy: 'retain',
        connectionLimit: 10,
        inherit: false,
        login,
        ...(login
          ? { passwordSecret: { name: 'fleetiq-db-rebuild-current-observer' } }
          : { disablePassword: true }),
      },
    );
  }
});

test('the approved owner grant and withdrawal each have a versioned observer template', () => {
  const [data] = documents(
    readFileSync(file('environments/minimal-demo/data.yaml'), 'utf8'),
  );
  const [{ workloadDatabase }] = documents(
    readFileSync(file('environments/minimal-demo/runtime.yaml'), 'utf8'),
  );
  assert.deepEqual(
    checkRebuildOwnerWorkflows(tools, {
      namespace: 'qual-fleet-data',
      consumer: 'qual-fleet',
      postgres: data.image,
      workloads: workloadDatabase.workloads,
    }),
    { resources: 12, schemas: 12 },
  );
});

for (const [label, check] of [
  [
    'the fenced observer alone uses the reviewed TokenReview credential contract',
    checkProjectionObserver,
  ],
  [
    'the reader and copied-label control bind the reviewed probe destinations and credentials',
    checkProjectionReaderPod,
  ],
  [
    'reader admission and reviewer authority are independently rendered and retired',
    checkProjectionReaderControls,
  ],
]) {
  test(label, () => {
    const { resources, schemas } = check(tools, 'qual-projection-177-apps');
    assert(resources > 0);
    assert.equal(schemas, resources);
  });
}

test('manifest qualification rejects a weakened reader egress policy', () => {
  const cases = [
    [
      'source attempt label',
      (spec) => delete spec.endpointSelector.matchLabels['app.kubernetes.io/name'],
    ],
    [
      'source ServiceAccount',
      (spec) =>
        delete spec.endpointSelector.matchLabels['io.cilium.k8s.policy.serviceaccount'],
    ],
    [
      'source routine exclusion',
      (spec) => delete spec.endpointSelector.matchExpressions,
    ],
    [
      'destination namespace',
      (spec) =>
        delete spec.egress[1].toEndpoints[0].matchLabels[
          'k8s:io.kubernetes.pod.namespace'
        ],
    ],
    [
      'destination workload label',
      (spec) =>
        delete spec.egress[1].toEndpoints[0].matchLabels['app.kubernetes.io/name'],
    ],
    [
      'destination ServiceAccount',
      (spec) =>
        delete spec.egress[1].toEndpoints[0].matchLabels[
          'io.cilium.k8s.policy.serviceaccount'
        ],
    ],
    [
      'destination routine exclusion',
      (spec) => delete spec.egress[1].toEndpoints[0].matchExpressions,
    ],
    [
      'added backend port',
      (spec) => spec.egress[1].toPorts[0].ports.push({ port: '8081', protocol: 'TCP' }),
    ],
    [
      'changed protocol',
      (spec) => {
        spec.egress[1].toPorts[0].ports[0].protocol = 'UDP';
      },
    ],
    ['extra egress', (spec) => spec.egress.push({ toEntities: ['all'] })],
  ];
  for (const [label, mutate] of cases) {
    const weakened = {
      ...tools,
      helm(args) {
        const output = tools.helm(args);
        const rendered = documents(output);
        const network = rendered.find(({ kind }) => kind === 'CiliumNetworkPolicy');
        if (!network) return output;
        mutate(network.spec);
        return rendered.map((resource) => stringify(resource)).join('---\n');
      },
    };
    assert.throws(
      () => checkProjectionReaderPod(weakened, 'qual-projection-177-apps'),
      /exact reader egress policy/u,
      label,
    );
  }
});

test('manifest qualification rejects a changed direct probe or copied-label request', () => {
  const cases = [
    [
      'direct service address',
      (pod) => {
        if (pod.metadata.name.endsWith('attempt-01'))
          pod.spec.containers[0].args[2] = 'http://10.96.40.2:8081/';
      },
    ],
    [
      'copied-label ServiceAccount',
      (pod) => {
        if (pod.metadata.name.endsWith('attempt-04'))
          pod.spec.serviceAccountName = 'fleetiq-projection-reader-attempt-01';
      },
    ],
  ];
  for (const [label, mutate] of cases) {
    const weakened = {
      ...tools,
      helm(args) {
        const output = tools.helm(args);
        const rendered = documents(output);
        const pod = rendered.find(({ kind }) => kind === 'Pod');
        if (!pod) return output;
        mutate(pod);
        return rendered.map((resource) => stringify(resource)).join('---\n');
      },
    };
    assert.throws(
      () => checkProjectionReaderPod(weakened, 'qual-projection-177-apps'),
      /reviewed (reader direct probes|copied-label control)/u,
      label,
    );
  }
});

test('manifest qualification rejects witness exec on the copied-label control', () => {
  const weakened = {
    ...tools,
    helm(args) {
      const output = tools.helm(args);
      if (!args.some((arg) => arg.includes('"copiedLabelAttempt":"attempt-01"')))
        return output;
      const resources = documents(output);
      const witness = resources.find(
        ({ kind, metadata }) => kind === 'Role' && metadata.name.endsWith('-witness'),
      );
      if (!witness) return output;
      witness.rules.push({
        apiGroups: [''],
        resources: ['pods/exec'],
        resourceNames: ['fleetiq-projection-reader-attempt-04'],
        verbs: ['create', 'get'],
      });
      return resources.map((resource) => stringify(resource)).join('---\n');
    },
  };
  assert.throws(
    () => checkProjectionReaderControls(weakened, 'qual-projection-177-apps'),
    /reviewed reader grants/u,
  );
});

test('manifest qualification rejects broadening the projected reader Gateway attachment', () => {
  const weakened = {
    ...tools,
    helm(args) {
      const rendered = documents(tools.helm(args));
      const gateway = rendered.find(({ kind }) => kind === 'Gateway');
      gateway.spec.listeners[0].allowedRoutes.namespaces = { from: 'All' };
      return rendered.map((resource) => stringify(resource)).join('---\n');
    },
  };
  assert.throws(() => checkProjectionObserver(weakened, 'qual-projection-177-apps'), {
    code: 'ERR_ASSERTION',
  });
});

test('manifest qualification rejects changed admitted reader policy or grants', () => {
  const cases = [
    [
      'unconditional admission',
      (resources) => {
        resources.find(
          ({ kind }) => kind === 'ValidatingAdmissionPolicy',
        ).spec.validations[0].expression = 'true';
      },
    ],
    [
      'admission with a weakened authorization branch',
      (resources) => {
        const [validation] = resources.find(
          ({ kind }) => kind === 'ValidatingAdmissionPolicy',
        ).spec.validations;
        validation.expression = `(${validation.expression}) || true`;
      },
    ],
    [
      'mixed projected token literal',
      (resources) => {
        const [validation] = resources.find(
          ({ kind }) => kind === 'ValidatingAdmissionPolicy',
        ).spec.validations;
        const expression = validation.expression.replace(
          '"expirationSeconds": dyn(600)',
          '"expirationSeconds": 600',
        );
        assert.notEqual(expression, validation.expression);
        validation.expression = expression;
      },
    ],
    [
      'mixed default toleration literal',
      (resources) => {
        const [validation] = resources.find(
          ({ kind }) => kind === 'ValidatingAdmissionPolicy',
        ).spec.validations;
        const expression = validation.expression.replace(
          "'tolerationSeconds': dyn(300)",
          "'tolerationSeconds': 300",
        );
        assert.notEqual(expression, validation.expression);
        validation.expression = expression;
      },
    ],
    [
      'changed match conditions',
      (resources) => {
        resources.find(
          ({ kind }) => kind === 'ValidatingAdmissionPolicy',
        ).spec.matchConditions[0].expression = 'false';
      },
    ],
    [
      'broadened launcher Role',
      (resources) => {
        resources
          .find(
            ({ kind, metadata }) =>
              kind === 'Role' && metadata.name.endsWith('-launcher'),
          )
          .rules[0].verbs.push('patch');
      },
    ],
    [
      'broadened witness Role',
      (resources) => {
        delete resources.find(
          ({ kind, metadata }) => kind === 'Role' && metadata.name.endsWith('-witness'),
        ).rules[2].resourceNames;
      },
    ],
  ];
  for (const [label, mutate] of cases) {
    const weakened = {
      ...tools,
      helm(args) {
        const output = tools.helm(args);
        if (
          !args.includes('operation=projection-reader-guard') ||
          !args.includes('--set-file')
        )
          return output;
        const resources = documents(output);
        mutate(resources);
        return resources.map((resource) => stringify(resource)).join('---\n');
      },
    };
    assert.throws(
      () => checkProjectionReaderControls(weakened, 'qual-projection-177-apps'),
      /reviewed reader admission|reviewed reader grants/u,
      label,
    );
  }
});
