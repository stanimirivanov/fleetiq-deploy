import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join, resolve } from 'node:path';
import test from 'node:test';
import { readImageArtifact } from '../ci-images.mjs';
import { digest } from '../policy.mjs';
import { CommandFailure, root, run } from '../process.mjs';
import { packagingDigest } from '../sources.mjs';

test('build image handoff admits only the exact candidate archive and the two reviewed image IDs', async (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-ci-images-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const archive = join(directory, 'images.tar');
  const inventory = join(directory, 'images.json');
  const bytes = 'synthetic image archive';
  const head = 'a'.repeat(40);
  const images = {
    packaging: packagingDigest(),
    backend: `sha256:${'b'.repeat(64)}`,
    edge: `sha256:${'c'.repeat(64)}`,
  };
  const manifest = { schemaVersion: 1, head, archiveSha256: digest(bytes), images };
  const write = (value) => writeFileSync(inventory, JSON.stringify(value));
  writeFileSync(archive, bytes);
  write(manifest);
  assert.deepEqual(await readImageArtifact(directory, head), images);

  for (const change of [
    { head: 'd'.repeat(40) },
    { archiveSha256: 'e'.repeat(64) },
    { images: { ...images, edge: 'latest' } },
    { images: { ...images, edge: images.backend } },
    { images: { ...images, packaging: 'f'.repeat(64) } },
    { images: { ...images, postgres: 'not-an-application-image' } },
  ]) {
    write({ ...manifest, ...change });
    await assert.rejects(readImageArtifact(directory, head));
  }

  write(manifest);
  writeFileSync(archive, 'different image archive');
  await assert.rejects(readImageArtifact(directory, head), /checksum/);
  writeFileSync(archive, bytes);
  writeFileSync(join(directory, 'unexpected'), 'synthetic extra bytes');
  await assert.rejects(readImageArtifact(directory, head));
});

test('image load is refused before reaching Docker outside a GitHub-hosted runner', (t) => {
  const directory = mkdtempSync(join(tmpdir(), 'fleetiq-ci-runner-'));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const marker = join(directory, 'docker-called');
  writeFileSync(
    join(directory, 'docker'),
    '#!/bin/sh\ntouch "$FLEETIQ_TEST_DOCKER_MARKER"\nexit 1\n',
    { mode: 0o700 },
  );
  const env = {
    PATH: [directory, process.env.PATH].join(delimiter),
    GITHUB_ACTIONS: 'true',
    GITHUB_SHA: run('git', ['rev-parse', 'HEAD']),
    RUNNER_TEMP: directory,
    FLEETIQ_TEST_DOCKER_MARKER: marker,
  };
  const importImages = (runnerEnvironment) =>
    run(process.execPath, [resolve(root, 'tools/ci-images.mjs'), 'import'], {
      env: { ...env, RUNNER_ENVIRONMENT: runnerEnvironment },
      timeout: 5000,
    });
  const denied = (error) => error instanceof CommandFailure && error.exitCode === 1;

  for (const runnerEnvironment of ['', 'self-hosted']) {
    assert.throws(() => importImages(runnerEnvironment), denied);
    assert(!existsSync(marker), 'Runner validation must precede Docker');
  }
  assert.throws(() => importImages('github-hosted'), denied);
  assert(existsSync(marker), 'The admitted runner must reach the Docker preflight');
});
