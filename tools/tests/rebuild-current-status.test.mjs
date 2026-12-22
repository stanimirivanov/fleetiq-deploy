import test from 'node:test';
import { run } from '../process.mjs';

test('Linux rebuild-current status verifies private delivery and refresh', {
  skip: process.platform !== 'linux',
}, () => {
  run(
    'python3',
    ['-B', '-m', 'unittest', 'discover', '-s', 'operations/rebuild-current-status'],
    { stdio: 'inherit', timeout: 15_000 },
  );
});
