import { resolve } from 'node:path';
import test from 'node:test';
import { root, run } from '../process.mjs';

test('the watched original Job and Operations recovery custody stay bound to the reviewed attempt', () => {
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
      'test_minimal_demo_recovery_*.py',
    ],
    {
      env: { ...process.env, PYTHONPATH: resolve(root, 'tools') },
      stdio: 'inherit',
      timeout: 10_000,
    },
  );
});
