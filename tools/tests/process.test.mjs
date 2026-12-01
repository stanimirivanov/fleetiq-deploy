import assert from 'node:assert/strict';
import { once } from 'node:events';
import test from 'node:test';
import { startPrivate } from '../process.mjs';

test('the private process deadline forcibly stops a child that ignores SIGTERM', {
  skip: process.platform === 'win32',
  timeout: 10000,
}, async () => {
  const child = startPrivate(
    process.execPath,
    [
      '-e',
      "process.on('SIGTERM', () => process.stdout.write('terminating')); process.stdout.write('ready'); setTimeout(() => process.exit(42), 7000);",
    ],
    { timeout: 1500 },
  );
  const [ready] = await once(child.output, 'data');
  assert.equal(String(ready), 'ready');
  let output = '';
  child.output.setEncoding('utf8');
  child.output.on('data', (data) => {
    output += data;
  });
  assert.equal(await child.exited, null);
  assert.equal(output, 'terminating');
});

test('private process shutdown lets a child exit cleanly on end of input', async () => {
  const child = startPrivate(
    process.execPath,
    ['-e', "process.stdin.resume(); process.stdin.on('end', () => process.exit(0));"],
    { timeout: 10000 },
  );
  assert.equal(await child.shutdown(), 0);
});
