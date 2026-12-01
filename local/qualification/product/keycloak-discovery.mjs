import { readFileSync } from 'node:fs';
import { get } from 'node:https';
import { setTimeout as delay } from 'node:timers/promises';
import { keycloakIssuer } from './keycloak-contract.mjs';

const ca = readFileSync('/run/public/ca.crt');
const deadline = performance.now() + 120000;
async function discover() {
  const request = get(`${keycloakIssuer}/.well-known/openid-configuration`, {
    ca,
    signal: AbortSignal.timeout(3000),
  });
  const response = await new Promise((resolve, reject) => {
    request.on('response', resolve);
    request.on('error', reject);
  });
  let body = '';
  for await (const chunk of response) {
    body += chunk;
    if (body.length > 65536) return false;
  }
  if (response.statusCode !== 200) return false;
  const discovery = JSON.parse(body);
  return (
    discovery.issuer === keycloakIssuer &&
    discovery.authorization_endpoint ===
      `${keycloakIssuer}/protocol/openid-connect/auth` &&
    discovery.token_endpoint === `${keycloakIssuer}/protocol/openid-connect/token` &&
    discovery.jwks_uri === `${keycloakIssuer}/protocol/openid-connect/certs` &&
    discovery.code_challenge_methods_supported.includes('S256')
  );
}
while (!(await discover().catch(() => false))) {
  if (performance.now() >= deadline) {
    console.error('Keycloak trusted discovery unavailable');
    process.exit(1);
  }
  await delay(500);
}
