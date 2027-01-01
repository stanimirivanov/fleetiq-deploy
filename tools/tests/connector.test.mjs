import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { verifyInventory } from '../specialist/connector.mjs';
import { stageConnector } from '../specialist/stage-connector.mjs';

const id = 'example-test-datasource';
const version = '1.0.0';
const frontend = {
  appUrl: 'https://localhost:8443/',
  buildInfo: { version: '13.4.1' },
};
const loaded = {
  id,
  type: 'datasource',
  info: { version },
  signature: 'valid',
  signatureType: 'private',
};
const missing = { pluginId: id, errorCode: 'signatureMissing', status: 'unsigned' };

test('the control requires an explicit Grafana signature refusal and no loaded copy', () => {
  const check = (errors, plugins = []) =>
    verifyInventory({ frontend, plugins, errors }, { id, control: true });
  assert.equal(check([missing]), 'unsigned-rejected');
  for (const error of [
    { ...missing, pluginId: 'other' },
    { ...missing, status: 'invalid' },
    { ...missing, errorCode: 'loadFailed' },
  ])
    assert.throws(() => check([error]));
  assert.throws(() => check([]));
  assert.throws(() => check([missing], [loaded]));
});

test('only one private verified data source on the pinned Grafana and URL passes', () => {
  const check = (changes = {}) =>
    verifyInventory(
      { frontend, plugins: [loaded], errors: [], ...changes },
      { id, version },
    );
  assert.equal(check(), 'private-loaded');
  for (const change of [
    { signature: 'internal' },
    { signature: 'unsigned' },
    { signature: 'invalid' },
    { signatureType: 'community' },
    { type: 'panel' },
    { id: 'other' },
    { info: { version: '1.0.1' } },
  ])
    assert.throws(() => check({ plugins: [{ ...loaded, ...change }] }));
  for (const change of [
    { plugins: [] },
    { plugins: [loaded, loaded] },
    { errors: [missing] },
    { frontend: { ...frontend, appUrl: 'https://localhost:8444/' } },
    { frontend: { ...frontend, buildInfo: { version: '13.4.0' } } },
  ])
    assert.throws(() => check(change));
});

const hash = (data) => createHash('sha256').update(data).digest('hex');
function fixture(t, changes = {}, meta = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'connector-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const source = join(dir, 'dist'),
    target = join(dir, 'out');
  mkdirSync(source);
  mkdirSync(target);
  const contents = {
    'module.js': 'fixture',
    gpx_fixture_linux_amd64: 'placeholder',
    'plugin.json': JSON.stringify({
      id,
      type: 'datasource',
      backend: true,
      executable: 'gpx_fixture',
      info: { version },
      ...meta,
    }),
  };
  for (const [name, data] of Object.entries(contents))
    writeFileSync(join(source, name), data);
  const manifest = {
    plugin: id,
    version,
    signedByOrg: 'example',
    signatureType: 'private',
    rootUrls: [frontend.appUrl],
    files: Object.fromEntries(
      Object.entries(contents).map(([name, data]) => [name, hash(data)]),
    ),
    ...changes,
  };
  const bytes =
    '-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA512\n\n' +
    JSON.stringify(manifest) +
    '\n-----BEGIN PGP SIGNATURE-----\nfixture\n-----END PGP SIGNATURE-----\n';
  writeFileSync(join(source, 'MANIFEST.txt'), bytes);
  const pin = { id, version, org: 'example', manifestSha256: hash(bytes) };
  return {
    source,
    target,
    stage: (overrides = {}) => stageConnector(source, target, { ...pin, ...overrides }),
  };
}

test('staging copies only reviewed files and preserves the exact manifest for Grafana', (t) => {
  const { source, target, stage } = fixture(t);
  stage();
  assert.deepEqual(
    readFileSync(join(target, id, 'MANIFEST.txt')),
    readFileSync(join(source, 'MANIFEST.txt')),
  );
  assert.equal(readFileSync(join(target, id, 'module.js'), 'utf8'), 'fixture');
});

test('reject package drift, wrong roots, missing backend and unexpected plugin files', (t) => {
  for (const change of [
    { manifestSha256: '0'.repeat(64) },
    { version: '2.0.0' },
    { org: 'other' },
    { id: 'different-datasource' },
  ])
    assert.throws(() => fixture(t).stage(change));
  for (const change of [
    { signatureType: 'community' },
    { rootUrls: [] },
    { rootUrls: [frontend.appUrl, 'https://other.invalid'] },
    { files: { '../outside': 'dummy' } },
  ])
    assert.throws(() => fixture(t, change).stage());
  for (const meta of [
    { backend: false },
    { type: 'app' },
    { executable: 'other' },
    { id: 'other' },
    { info: { version: '2' } },
  ])
    assert.throws(() => fixture(t, {}, meta).stage());
  for (const file of ['module.js', 'extra.js']) {
    const { stage, source } = fixture(t);
    writeFileSync(join(source, file), 'unreviewed');
    assert.throws(() => stage());
  }
  const { source, stage } = fixture(t);
  symlinkSync(source, join(source, 'loop'));
  assert.throws(() => stage());
});
