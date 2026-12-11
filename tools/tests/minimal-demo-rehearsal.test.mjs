import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

const rehearsal = new URL('../manifests/minimal-demo-rehearsal.mjs', import.meta.url);

function setup(t) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'fleetiq-procedure-test-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const attempt = join(root, 'attempt');
  mkdirSync(attempt, { mode: 0o700 });
  return { root, attempt };
}

function invoke(provider, attempt) {
  return spawnSync(process.execPath, [rehearsal.pathname, provider, attempt], {
    encoding: 'utf8',
    timeout: 10_000,
  });
}

test('procedure rehearsal refuses occupied or linked attempts without changing them', (t) => {
  const { root, attempt } = setup(t);
  const provider = join(root, 'provider');
  mkdirSync(provider);
  const marker = join(attempt, 'original');
  writeFileSync(marker, 'preserved');
  const link = join(root, 'link');
  symlinkSync(attempt, link);
  for (const candidate of [attempt, link]) {
    const result = invoke(provider, candidate);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /stopped at inputs/u);
    assert.deepEqual(readdirSync(attempt), ['original']);
    assert.equal(readFileSync(marker, 'utf8'), 'preserved');
  }
});

test('missing provider pins retain failure evidence and leave no scratch or pass verdict', (t) => {
  const { root, attempt } = setup(t);
  const provider = join(root, 'provider');
  mkdirSync(provider);
  const git = spawnSync('git', ['init', '--quiet', '--template=', provider], {
    encoding: 'utf8',
    timeout: 5_000,
  });
  assert.equal(git.status, 0, git.stderr);
  const result = invoke(provider, attempt);
  assert.equal(result.status, 1);
  assert.equal(result.stdout, '');
  assert.match(result.stderr, /stopped at provider-sources/u);
  assert.deepEqual(readdirSync(attempt).sort(), ['failure.json', 'started.json']);
  const receipt = JSON.parse(readFileSync(join(attempt, 'failure.json'), 'utf8'));
  assert.equal(receipt.mode, 'procedure-rehearsal');
  assert.equal(receipt.phase, 'provider-sources');
  assert.equal(receipt.status, 'failed');
  assert.equal(receipt.liveAdmission, false);
  assert.equal(receipt.installedAcceptance, false);
});
