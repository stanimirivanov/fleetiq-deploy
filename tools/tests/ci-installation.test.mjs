import assert from 'node:assert/strict';
import test from 'node:test';
import { parse } from 'yaml';
import { expectedWorkflow, verifyWorkflow } from '../ci.mjs';
import { CommandFailure, run } from '../process.mjs';

const workflow = parse(expectedWorkflow);
const groups = {
  docker: 'qualify',
  product: 'qualify:product',
  simulator: 'qualify:simulator',
  development: 'qualify:development',
};

test('one application build feeds all four reviewed qualifiers with independent evidence', () => {
  const { build, installation, qualify } = workflow.jobs;
  assert.equal(installation.name, 'Real HTTPS installation');
  assert.deepEqual(installation.needs, ['build', 'qualify']);
  assert.equal(installation.if, 'always()');
  assert.equal(qualify.needs, 'build');
  for (const job of [build, qualify]) assert.equal(job['runs-on'], 'ubuntu-24.04');
  assert.equal(qualify.strategy['fail-fast'], false);
  assert.deepEqual(
    qualify.strategy.matrix.include,
    Object.entries(groups).map(([group, script]) => ({ group, script })),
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

test('the installation aggregate rejects failed, skipped and incomplete matrix results', () => {
  const [gate] = workflow.jobs.installation.steps;
  const success = {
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
  for (const key of ['BUILD_RESULT', 'QUALIFY_RESULT']) {
    for (const result of ['failure', 'skipped', 'cancelled', ''])
      assert.throws(() => evaluate({ [key]: result }), denied, `${key}=${result}`);
  }
  for (const key of Object.keys(success).slice(3)) {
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
});

test('reviewed authority rejects mutation of the matrix, handoff and aggregate', () => {
  for (const [pattern, replacement] of [
    [
      '      fail-fast: false\n      matrix:\n        include:',
      '      fail-fast: true\n      matrix:\n        include:',
    ],
    ['          - group: simulator\n            script: qualify:simulator\n', ''],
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
    ['    needs: [build, qualify]\n    if: always()', '    needs: [build, qualify]'],
    ['          test "$SIMULATOR_RECEIPT" = "$IMAGE_ARTIFACT_ID"\n', ''],
  ]) {
    assert(expectedWorkflow.includes(pattern), pattern);
    assert.throws(() => verifyWorkflow(expectedWorkflow.replace(pattern, replacement)));
  }
});
