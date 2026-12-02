import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import {
  createReadStream,
  lstatSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  writeFileSync,
} from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { context } from './installation.mjs';
import { exactKeys, ownedPath } from './policy.mjs';
import { root, run } from './process.mjs';
import { imageInventory, packagingDigest } from './sources.mjs';

const archiveName = 'images.tar';
const inventoryName = 'images.json';
const dockerTimeout = 300_000;

async function archiveDigest(file) {
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(file)) hash.update(chunk);
  return hash.digest('hex');
}

export async function readImageArtifact(directory, head) {
  assert(
    lstatSync(directory).isDirectory(),
    'Expected a plain image artifact directory',
  );
  assert.deepEqual(readdirSync(directory).sort(), [inventoryName, archiveName]);
  const archive = resolve(directory, archiveName);
  const inventory = resolve(directory, inventoryName);
  for (const file of [archive, inventory])
    assert(lstatSync(file).isFile(), 'Expected regular image artifact files');
  const manifest = JSON.parse(readFileSync(inventory, 'utf8'));
  exactKeys(manifest, ['schemaVersion', 'head', 'archiveSha256', 'images']);
  assert.equal(manifest.schemaVersion, 1, 'Unsupported image artifact format');
  assert.equal(manifest.head, head, 'Image artifact belongs to another Git revision');
  const { images } = manifest;
  exactKeys(images, ['packaging', 'backend', 'edge']);
  assert.equal(images.packaging, packagingDigest(), 'Image artifact packaging differs');
  for (const id of [images.backend, images.edge])
    assert.match(id, /^sha256:[a-f0-9]{64}$/u);
  assert.notEqual(images.backend, images.edge, 'Application image IDs must differ');
  assert.equal(
    await archiveDigest(archive),
    manifest.archiveSha256,
    'Image archive checksum mismatch',
  );
  return images;
}

async function exportImages(directory, head, docker) {
  const { packaging, backend, edge } = imageInventory(docker);
  assert.notEqual(backend, edge);
  mkdirSync(directory);
  const archive = resolve(directory, archiveName);
  run(
    'docker',
    ['--context', docker, 'image', 'save', '--output', archive, backend, edge],
    {
      timeout: dockerTimeout,
    },
  );
  const manifest = {
    schemaVersion: 1,
    head,
    archiveSha256: await archiveDigest(archive),
    images: { packaging, backend, edge },
  };
  writeFileSync(resolve(directory, inventoryName), `${JSON.stringify(manifest)}\n`, {
    flag: 'wx',
  });
}

async function importImages(directory, head, docker) {
  const images = await readImageArtifact(directory, head);
  run(
    'docker',
    ['--context', docker, 'image', 'load', '--input', resolve(directory, archiveName)],
    {
      timeout: dockerTimeout,
    },
  );
  imageInventory(docker, images);
  const local = resolve(root, '.local');
  mkdirSync(local, { recursive: true });
  assert.equal(ownedPath(root, local), local);
  writeFileSync(resolve(local, inventoryName), `${JSON.stringify(images)}\n`, {
    flag: 'wx',
  });
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    assert.equal(process.env.GITHUB_ACTIONS, 'true', 'Image transport is CI-only');
    assert(
      !process.env.GH_TOKEN,
      'Source credentials must stay in the source fetch step',
    );
    const head = run('git', ['rev-parse', 'HEAD']);
    assert.equal(
      head,
      process.env.GITHUB_SHA,
      'Checkout does not match the workflow head',
    );
    const temporary = process.env.RUNNER_TEMP;
    assert(temporary, 'GitHub Actions runner temp is required');
    const directory = ownedPath(
      temporary,
      resolve(temporary, 'reviewed-images'),
      false,
    );
    const docker = context();
    const [operation] = process.argv.slice(2);
    if (operation === 'export') await exportImages(directory, head, docker);
    else if (operation === 'import') await importImages(directory, head, docker);
    else throw new Error('Unsupported CI image transport operation');
  } catch {
    console.error(
      'CI image transport failed during archive or reviewed image validation.',
    );
    process.exitCode = 1;
  }
}
