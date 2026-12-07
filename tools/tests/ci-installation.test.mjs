import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { parse } from 'yaml';
import { expectedWorkflow, verifyWorkflow } from '../ci.mjs';
import {
  ciQualification,
  prQualification,
  qualificationMatrix,
} from '../ci-routing.mjs';
import { CommandFailure, run } from '../process.mjs';

const workflow = parse(expectedWorkflow);
const groups = {
  docker: 'qualify',
  product: 'qualify:product',
  simulator: 'qualify:simulator',
  development: 'qualify:development',
};

test('one application build feeds the selected reviewed qualifiers with independent evidence', () => {
  const { build, qualify, verdict } = workflow.jobs;
  assert.equal(verdict.name, 'Deployment verdict');
  assert.deepEqual(verdict.needs, [
    'route',
    'structural',
    'packages',
    'build',
    'qualify',
  ]);
  assert.equal(verdict.if, 'always()');
  assert.deepEqual(qualify.needs, ['route', 'build']);
  assert.equal(build.needs, 'route');
  assert.equal(workflow.jobs.structural.if, undefined);
  assert.equal(workflow.jobs.packages.if, undefined);
  for (const job of [build, qualify]) assert.equal(job['runs-on'], 'ubuntu-24.04');
  assert.equal(qualify.strategy['fail-fast'], false);
  assert.deepEqual(
    qualificationMatrix('full'),
    Object.entries(groups).map(([group, script]) => ({ group, script })),
  );
  assert.equal(
    qualify.strategy.matrix.include,
    `\${{ fromJSON(needs.route.outputs.qualifiers) }}`,
  );
  assert.equal(
    Object.values(workflow.jobs)
      .flatMap((job) => job.steps)
      .filter((step) => step.run === 'pnpm local build').length,
    1,
  );
  const artifact = build.steps.find(
    (step) => step.uses === 'actions/upload-artifact@v7',
  );
  assert.deepEqual(artifact.with.path.trim().split('\n'), [
    `\${{ runner.temp }}/reviewed-images/images.tar`,
    `\${{ runner.temp }}/reviewed-images/images.json`,
  ]);
  assert.equal(
    qualify.steps.find((step) => step.uses === 'actions/download-artifact@v7').with[
      'artifact-ids'
    ],
    `\${{ needs.build.outputs.artifact-id }}`,
  );
  const evidence = qualify.steps.find((step) => step.id === 'receipt');
  assert.equal(evidence.if, 'always()');
  assert.equal(evidence.run, 'node tools/ci-evidence.mjs "$FLEETIQ_GROUP"');
  const upload = qualify.steps.find(
    (step) => step.uses === 'actions/upload-artifact@v7',
  );
  assert.equal(upload.if, 'always()');
  assert.equal(upload.with.path, '.verification/*.json');
  assert.equal(upload.with.name, `\${{ matrix.group }}-installation`);
  assert.deepEqual(
    Object.values(workflow.jobs)
      .flatMap((job) => job.steps)
      .filter((step) => Object.hasOwn(step.env ?? {}, 'GH_TOKEN'))
      .map((step) => step.run),
    ['pnpm local sources', 'pnpm development:sources'],
  );
});

test('the verdict only accepts complete receipts for the selected route', (t) => {
  const [gate] = workflow.jobs.verdict.steps;
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-ci-verdict-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const success = {
    GITHUB_STEP_SUMMARY: join(directory, 'summary.md'),
    PLAN_RESULT: 'success',
    ROUTE: 'full',
    HARNESS_RESULT: 'success',
    OCI_RESULT: 'success',
    BUILD_RESULT: 'success',
    QUALIFY_RESULT: 'success',
    IMAGE_ARTIFACT_ID: '1234',
    DOCKER_RECEIPT: '1234',
    PRODUCT_RECEIPT: '1234',
    SIMULATOR_RECEIPT: '1234',
    DEVELOPMENT_RECEIPT: '1234',
  };
  const evaluate = (overrides = {}) =>
    run('bash', ['-euo', 'pipefail', '-c', gate.run], {
      env: { ...process.env, ...success, ...overrides },
      timeout: 5000,
    });
  const denied = (error) => error instanceof CommandFailure && error.exitCode === 1;
  assert.doesNotThrow(() => evaluate());
  for (const key of [
    'PLAN_RESULT',
    'HARNESS_RESULT',
    'OCI_RESULT',
    'BUILD_RESULT',
    'QUALIFY_RESULT',
  ]) {
    for (const result of ['failure', 'skipped', 'cancelled', ''])
      assert.throws(() => evaluate({ [key]: result }), denied, `${key}=${result}`);
  }
  for (const key of Object.keys(success).filter((key) => key.endsWith('_RECEIPT'))) {
    assert.throws(() => evaluate({ [key]: '' }), denied, key);
    assert.throws(() => evaluate({ [key]: '9999' }), denied, key);
  }
  assert.throws(
    () =>
      evaluate({
        IMAGE_ARTIFACT_ID: '',
        DOCKER_RECEIPT: '',
        PRODUCT_RECEIPT: '',
        SIMULATOR_RECEIPT: '',
        DEVELOPMENT_RECEIPT: '',
      }),
    denied,
  );
  const development = {
    ROUTE: 'development',
    DOCKER_RECEIPT: '',
    PRODUCT_RECEIPT: '',
    SIMULATOR_RECEIPT: '',
  };
  assert.doesNotThrow(() => evaluate(development));
  assert.throws(() => evaluate({ ...development, DEVELOPMENT_RECEIPT: '' }), denied);
  const offline = {
    ...development,
    ROUTE: 'offline',
    BUILD_RESULT: 'skipped',
    QUALIFY_RESULT: 'skipped',
    IMAGE_ARTIFACT_ID: '',
    DEVELOPMENT_RECEIPT: '',
  };
  assert.doesNotThrow(() => evaluate(offline));
  assert.throws(() => evaluate({ ...offline, QUALIFY_RESULT: 'failure' }), denied);
  assert.throws(() => evaluate({ ...offline, OCI_RESULT: 'failure' }), denied);
  assert.throws(() => evaluate({ ...offline, ROUTE: '' }), denied);
});

test('qualification follows the merged diff and falls back to all groups for shared inputs', () => {
  const route = (...entries) =>
    prQualification(entries.flat().concat('').join('\0')).route;
  assert.equal(
    route(['M', 'charts/fleetiq-runtime/templates/deployment.yaml']),
    'offline',
  );
  assert.equal(route(['A', 'docs/operations/guide.md']), 'offline');
  assert.equal(route(['A', 'book/minimal-demo/index.html']), 'offline');
  assert.equal(route(['A', 'book/minimal-demo/other.html']), 'full');
  assert.equal(route(), 'offline');
  assert.equal(route(['M', 'local/compose.yaml']), 'full');
  assert.equal(route(['D', 'local/images/backend.Dockerfile']), 'full');
  assert.equal(route(['M', 'local/artifacts.lock.json']), 'full');
  assert.equal(route(['M', 'charts/fleetiq-runtime/qualified-edge.json']), 'full');
  assert.equal(route(['M', 'environments/minimal-demo/backend.json']), 'full');
  assert.equal(route(['M', 'tools/demo-dev-qualification.mjs']), 'development');
  assert.equal(
    route(['M', 'tools/demo-dev-qualification.mjs'], ['M', 'pnpm-lock.yaml']),
    'full',
  );
  assert.equal(
    route(['T', 'charts/fleetiq-runtime/templates/deployment.yaml']),
    'full',
  );
  assert.equal(route(['D', 'local/compose.yaml'], ['A', 'charts/moved.yaml']), 'full');
  assert.equal(route(['A', 'unclassified.sh']), 'full');
  assert.throws(() => prQualification('M\0'), /Incomplete/u);
  assert.deepEqual(qualificationMatrix('offline'), []);
  assert.deepEqual(qualificationMatrix('development'), [
    { group: 'development', script: 'qualify:development' },
  ]);
});

test('routing compares the checked-out merge against the authenticated event commits', (t) => {
  const cwd = mkdtempSync(join(tmpdir(), 'fleetiq-ci-routing-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const git = (...args) => run('git', args, { cwd, timeout: 5000 });
  git('init', '-b', 'main');
  git('config', 'user.email', 'test@example.test');
  git('config', 'user.name', 'FleetIQ test');
  writeFileSync(join(cwd, 'README.md'), 'base');
  git('add', '.');
  git('commit', '-m', 'base');
  const base = git('rev-parse', 'HEAD');
  git('checkout', '-b', 'change');
  writeFileSync(join(cwd, 'README.md'), 'edited');
  git('commit', '-am', 'change');
  const pullHead = git('rev-parse', 'HEAD');
  git('checkout', 'main');
  git('merge', '--no-ff', 'change');
  const head = git('rev-parse', 'HEAD');
  const event = {
    GITHUB_EVENT_NAME: 'pull_request',
    GITHUB_SHA: head,
    FLEETIQ_BASE_SHA: base,
    FLEETIQ_HEAD_SHA: pullHead,
  };
  assert.equal(ciQualification(event, { cwd }).route, 'offline');
  assert.throws(
    () => ciQualification({ ...event, FLEETIQ_BASE_SHA: pullHead }, { cwd }),
    /does not match/u,
  );
  const manual = {
    GITHUB_EVENT_NAME: 'workflow_dispatch',
    GITHUB_SHA: head,
    GITHUB_REF: 'refs/heads/main',
    FLEETIQ_SOURCE_REVISION: head,
  };
  assert.equal(ciQualification(manual, { cwd }).route, 'full');
  assert.throws(
    () => ciQualification({ ...manual, FLEETIQ_SOURCE_REVISION: base }, { cwd }),
    /exact main/u,
  );
  assert.throws(
    () => ciQualification({ ...manual, GITHUB_REF: 'refs/heads/change' }, { cwd }),
    /requires main/u,
  );
});

test('reviewed authority rejects mutation of the matrix, handoff and aggregate', () => {
  for (const [pattern, replacement] of [
    [
      '      fail-fast: false\n      matrix:\n        include:',
      '      fail-fast: true\n      matrix:\n        include:',
    ],
    [
      `        include: \${{ fromJSON(needs.route.outputs.qualifiers) }}`,
      '        include: []',
    ],
    ['        run: node tools/ci-routing.mjs', '        run: echo skipped'],
    [
      `          artifact-ids: \${{ needs.build.outputs.artifact-id }}`,
      '          path: .local',
    ],
    [
      `          name: \${{ matrix.group }}-installation`,
      '          name: installation',
    ],
    [
      '        run: node tools/ci-evidence.mjs "$FLEETIQ_GROUP"',
      '        run: echo skipped',
    ],
    [
      '    needs: [route, structural, packages, build, qualify]\n    if: always()',
      '    needs: [build, qualify]',
    ],
    ['                test "$SIMULATOR_RECEIPT" = "$IMAGE_ARTIFACT_ID"\n', ''],
  ]) {
    assert(expectedWorkflow.includes(pattern), pattern);
    assert.throws(() => verifyWorkflow(expectedWorkflow.replace(pattern, replacement)));
  }
});
