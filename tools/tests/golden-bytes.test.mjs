import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import test from 'node:test';
import { digest } from '../policy.mjs';
import { root } from '../process.mjs';

// Go compares renderer output, OCI blobs and replay receipts byte for byte.
const fixtures = {
  'internal/cli/testdata/demo.json':
    'aac4d591272f810f7a8875a50160550da1ab8719eaf6f8432575d3c864c061f5',
  'internal/cli/testdata/simulator-config.json':
    '2714696c67e6ad172246348294465cdd76451435f34b5081021ad1099c0a5f7b',
  'internal/cli/testdata/simulator-identities.json':
    'b7028e2358409fb937322d8f89c780079683f1501456315a03a12f2d1bf332da',
  'internal/release/testdata/helm/config.json':
    'aa5682a9b40ee41d9bd4bb657d501fc3ac04dc08c71ada39ec18d9b917d1cc6a',
  'internal/release/testdata/helm/manifest.json':
    '5a81a92ba7742ebc4a467e18992e8192b9b46f3d5f4245cc23d3d5b039f327f3',
  'internal/verification/testdata/manifest.json':
    '2b1adf3b39ba081ac9882e219f9b3fe6466f3013b75698fbf1daae8078e5adc7',
  'internal/verification/testdata/qualification.json':
    'dea32695db5ff48ecd81ed663b43cb6e6767abff8ca9ac3e4810be260f6d46d7',
};
test('Go JSON snapshots retain their reviewed bytes and only those files skip formatting', () => {
  const config = JSON.parse(readFileSync(resolve(root, 'biome.json'), 'utf8'));
  assert.deepEqual(config.overrides, [
    { includes: Object.keys(fixtures), formatter: { enabled: false } },
  ]);
  for (const [path, expected] of Object.entries(fixtures)) {
    const contents = readFileSync(resolve(root, path));
    JSON.parse(contents.toString('utf8'));
    assert.equal(digest(contents), expected, path);
  }
});
