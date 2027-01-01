import { readFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { verifyInventory } from './connector.mjs';

const expected = JSON.parse(readFileSync('/review/expected.json'));
const password = readFileSync('/review/password', 'utf8');
const authorization = `Basic ${Buffer.from(`admin:${password}`).toString('base64')}`;
async function get(path) {
  const response = await fetch(`http://127.0.0.1:3000/api/${path}`, {
    headers: { authorization },
    redirect: 'error',
    signal: AbortSignal.timeout(3000),
  });
  if (response.status !== 200) throw Error('Grafana API unavailable');
  return response.json();
}

try {
  const deadline = Date.now() + 45000;
  let frontend;
  while (!frontend && Date.now() < deadline) {
    try {
      frontend = await get('frontend/settings');
    } catch {
      await delay(400);
    }
  }
  if (!frontend) throw Error('Startup failed');
  const plugins = await get('plugins');
  const errors = await get('plugins/errors');
  console.log(verifyInventory({ frontend, plugins, errors }, expected));
} catch {
  process.exitCode = 1;
}
