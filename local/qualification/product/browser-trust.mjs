import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';

/** Import the disposable CA into this runner container's fresh NSS database. */
export function trustFixtureCa() {
  const nss = '/home/pwuser/.pki/nssdb';
  mkdirSync(nss, { recursive: true });
  for (const args of [
    ['-N', '--empty-password', '-d', `sql:${nss}`],
    [
      '-A',
      '-d',
      `sql:${nss}`,
      '-n',
      'FleetIQ disposable CA',
      '-t',
      'C,,',
      '-i',
      '/run/public/ca.crt',
    ],
  ]) {
    const result = spawnSync('certutil', args, {
      timeout: 10000,
      stdio: 'ignore',
      shell: false,
    });
    assert.equal(result.status, 0, 'Isolated browser trust setup failed');
  }
}
