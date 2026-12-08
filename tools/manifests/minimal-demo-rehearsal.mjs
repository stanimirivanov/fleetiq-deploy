import assert from 'node:assert/strict';
import {
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { isAbsolute, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { root, run } from '../process.mjs';

const providerRevision = 'db9f01b7db30a4a72581781af35c04f38f9a1ec7';
const coordinationRevision = '4d7b0b10d2f7e674324cf57675c71d4a663163ab';
const consumer = 'qual-staging';
const target = `${consumer}-local`;
const outcome = {
  schema: 'fleetiq-procedure-rehearsal.v1',
  mode: 'procedure-rehearsal',
  liveAdmission: false,
  installedAcceptance: false,
  providerRevision,
  coordinationRevision,
};

function inside(parent, path) {
  const difference = relative(parent, path);
  return (
    !isAbsolute(difference) && difference !== '..' && !difference.startsWith('../')
  );
}

function privateAttempt(path, provider) {
  const absolute = resolve(path);
  const info = lstatSync(absolute);
  assert(
    info.isDirectory() &&
      realpathSync(absolute) === absolute &&
      info.uid === process.getuid() &&
      (info.mode & 0o077) === 0 &&
      readdirSync(absolute).length === 0 &&
      !inside(realpathSync(root), absolute) &&
      !inside(provider, absolute),
    'Choose an empty private directory outside the checkouts',
  );
  return absolute;
}

function writeJson(path, value) {
  writeFileSync(path, `${JSON.stringify(value, null, 2)}\n`, {
    flag: 'wx',
    mode: 0o600,
  });
}

function extract(provider, revision, work, name, env) {
  const directory = join(work, name);
  mkdirSync(directory, { mode: 0o700 });
  const archive = join(work, `${name}.tar`);
  run(
    'git',
    ['-C', provider, 'archive', '--format=tar', `--output=${archive}`, revision],
    {
      env,
      timeout: 15_000,
    },
  );
  run('tar', ['-xf', archive, '-C', directory], { env, timeout: 15_000 });
}

function rehearse(provider, work, checkpoint) {
  const env = {
    PATH: process.env.PATH,
    HOME: process.env.HOME,
    TMPDIR: work,
    GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_NO_LAZY_FETCH: '1',
    GIT_TERMINAL_PROMPT: '0',
    DOCKER_CONFIG: join(work, 'empty-docker-config'),
    DOCKER_HOST: `unix://${join(work, 'no-docker.sock')}`,
    KUBECONFIG: join(work, 'no-kubeconfig'),
    UV_CACHE_DIR: process.env.UV_CACHE_DIR,
    UV_PROJECT_ENVIRONMENT: join(work, 'python'),
    UV_PYTHON_DOWNLOADS: 'never',
  };
  checkpoint('provider-sources', () => {
    extract(provider, providerRevision, work, 'provider', env);
    extract(provider, coordinationRevision, work, 'coordination', env);
    return { source: 'pinned-git-objects' };
  });
  const gates = join(work, 'provider');
  const coordination = join(work, 'coordination');
  const python = (cwd, args, extraEnv) =>
    run(
      'uv',
      [
        'run',
        '--locked',
        '--offline',
        '--no-dev',
        '--python',
        '3.12',
        'python',
        '-B',
        ...args,
      ],
      { cwd, env: { ...env, ...extraEnv }, timeout: 60_000 },
    );
  const fixtures = (cwd, ...suites) => python(cwd, ['-m', 'unittest', '-q', ...suites]);
  const state = join(work, 'empty-target-state');
  mkdirSync(state, { mode: 0o700 });
  const preview = (module, args, extra = []) => {
    const value = JSON.parse(
      python(gates, [
        '-m',
        module,
        ...args,
        '--consumer',
        consumer,
        '--docker-context',
        'default',
        '--state-root',
        state,
        '--https-port',
        '18443',
        ...extra,
      ]),
    );
    assert.equal(value.execution, 'not-performed');
    assert.equal(value.target ?? value.cluster ?? value.name, target);
    return value;
  };

  checkpoint('preparation', () => {
    fixtures(coordination, 'tests.test_minimal_preparation');
    const bootstrap = preview('scripts.minimal_bootstrap', ['qualify']);
    return { target: bootstrap.target, bootstrap: bootstrap.execution };
  });

  checkpoint('provider-gates', () => {
    for (const module of ['scripts.network', 'scripts.database']) {
      preview(module, ['qualify', '--profile', 'minimal-demo']);
    }
    const delegation = preview('scripts.minimal_delegation', ['qualify']);
    fixtures(coordination, 'tests.test_minimal_staging');
    return { target, delegationProbeImages: delegation.workerProbeImages.length };
  });

  const argo = checkpoint('namespace-and-argo', () => {
    const selection = join(work, 'selection.json');
    writeJson(selection, { consumer, approvedTemplate: 'procedure-template' });
    const render = (asset) =>
      JSON.parse(
        run(
          process.execPath,
          [join(root, 'tools/manifests/minimal-demo-argo.mjs'), selection, asset],
          {
            env,
            timeout: 10_000,
          },
        ),
      );
    const namespaces = render('namespaces').items.map(({ metadata }) => metadata.name);
    const delegation = render('delegation');
    assert.deepEqual(namespaces, [`${consumer}-apps`, `${consumer}-releases`]);
    assert.deepEqual(delegation.workloadNamespaces, [namespaces[0]]);
    const delegationPath = join(work, 'delegation.json');
    writeJson(delegationPath, delegation);
    const install = preview(
      'scripts.minimal_argo',
      ['install'],
      ['--delegation', delegationPath],
    );
    const argoInputs = join(work, 'argo-inputs.json');
    writeJson(argoInputs, {
      delegationDigest: install.delegationDigest,
      workerImages: install.requiredWorkerImages,
    });
    const handoff = JSON.parse(
      python(
        coordination,
        [
          fileURLToPath(
            new URL('./minimal-demo-rehearsal-fixture.py', import.meta.url),
          ),
          delegationPath,
          argoInputs,
        ],
        { PYTHONPATH: coordination },
      ),
    );
    return { target, namespaces, ...handoff };
  });

  checkpoint('cycle-recovery', () => {
    fixtures(coordination, 'tests.test_minimal_argo_cycle');
    assert.equal(argo.target, target);
    return { target, interruptedCycle: 'preserved-by-fixture' };
  });

  checkpoint('teardown', () => {
    const removal = preview(
      'scripts.minimal_bootstrap',
      ['down'],
      ['--confirm-delete', argo.target],
    );
    fixtures(gates, 'tests.test_minimal_bootstrap');
    assert.deepEqual(readdirSync(state), []);
    return { target: removal.target, removal: removal.execution };
  });
  return { ...outcome, status: 'passed', target };
}

let attempt;
let phase = 'inputs';
try {
  assert(process.argv.length === 4);
  const provider = realpathSync(process.argv[2]);
  const directory = privateAttempt(process.argv[3], provider);
  writeJson(join(directory, 'started.json'), { ...outcome, status: 'started' });
  attempt = directory;
  const work = mkdtempSync(join(attempt, 'work-'));
  let result;
  try {
    result = rehearse(provider, work, (name, execute) => {
      phase = name;
      const evidence = execute();
      writeJson(join(attempt, `${name}.json`), { ...outcome, phase, ...evidence });
      return evidence;
    });
  } finally {
    phase = result ? 'scratch-cleanup' : phase;
    rmSync(work, { recursive: true, force: true });
  }
  writeJson(join(attempt, 'result.json'), result);
  console.log(JSON.stringify(result, null, 2));
} catch {
  const failure = { ...outcome, status: 'failed', phase };
  if (attempt) writeJson(join(attempt, 'failure.json'), failure);
  const remedy = {
    inputs:
      'Supply the Infrastructure Git checkout and an empty, owned private directory outside both repositories.',
    'provider-sources':
      'Check that both Infrastructure revisions listed in failure.json exist locally.',
    preparation:
      'Check the pinned Python and uv tools, the offline dependency cache, and the preparation fixtures.',
  };
  console.error(
    `Procedure rehearsal stopped at ${phase}. ${remedy[phase] ?? 'Review the failed phase and retain the completed checkpoints.'} Use a fresh private attempt directory after correcting it.`,
  );
  process.exitCode = 1;
}
