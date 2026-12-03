import test from 'node:test';
import { run } from '../process.mjs';

test('reader evidence selects the first eligible projection GET under the terminal cutoff', () => {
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
      'minimal_demo_recovery_projection_test.py',
    ],
    { stdio: 'inherit', timeout: 5000 },
  );
});
