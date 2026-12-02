import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { readImageArtifact } from '../ci-images.mjs';
import { digest } from '../policy.mjs';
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
