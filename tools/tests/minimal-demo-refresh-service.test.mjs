import { platform } from 'node:process';
import test from 'node:test';
import { run } from '../process.mjs';

test('the Operations v1 refresh endpoint qualifies its Linux Unix socket and retained receipts', {
  skip: platform !== 'linux',
}, () => {
  run(
    'python3',
    [
      '-B',
      '-m',
      'unittest',
      'discover',
      '-s',
      'tools/tests',
      '-p',
      'minimal_demo_refresh_service_test.py',
    ],
    { timeout: 5_000 },
  );
});
