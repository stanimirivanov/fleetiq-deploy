import { createHash, randomBytes } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';
import { eligible, issuer } from './realm.mjs';

const {
  users,
  clients: [client],
} = JSON.parse(readFileSync('/fixture.json', 'utf8'));
const endpoint = issuer + '/protocol/openid-connect/';
const client_id = client.clientId;
const redirect_uri = client.redirectUris[0];
function check(ok) {
  if (!ok) throw Error('fixture mismatch');
}
function request(url, options = {}) {
  return fetch(url, {
    ...options,
    signal: AbortSignal.timeout(5000),
    redirect: 'manual',
  });
}
async function backchannel(path, fields) {
  const response = await request(endpoint + path, {
    method: 'POST',
    body: new URLSearchParams({ client_id, client_secret: client.secret, ...fields }),
  });
  check(response.ok);
  return response;
}
async function login(user) {
  const verifier = randomBytes(48).toString('base64url');
  const state = randomBytes(24).toString('hex');
  const params = new URLSearchParams({
    client_id,
    redirect_uri,
    response_type: 'code',
    scope: 'openid',
    state,
  });
  const authorize = () => request(endpoint + 'auth?' + params);
  const denied = await authorize();
  check(
    denied.status === 400 ||
      new URL(denied.headers.get('location')).searchParams.has('error'),
  );
  params.set('code_challenge_method', 'S256');
  params.set(
    'code_challenge',
    createHash('sha256').update(verifier).digest('base64url'),
  );
  const form = await authorize();
  check(form.ok);
  const action = new URL(
    (await form.text()).match(/<form[^>]+action="([^"]+)"/)[1].replaceAll('&amp;', '&'),
  );
  check(action.href.startsWith(issuer + '/login-actions/authenticate?'));
  const cookie = form.headers
    .getSetCookie()
    .map((s) => s.split(';')[0])
    .join('; ');
  const response = await request(action, {
    method: 'POST',
    headers: { cookie },
    body: new URLSearchParams({
      username: user.username,
      password: user.credentials[0].value,
    }),
  });
  check(response.status === 302);
  const target = new URL(response.headers.get('location'));
  check(
    target.href.startsWith(redirect_uri + '?') &&
      target.searchParams.get('state') === state &&
      target.searchParams.get('iss') === issuer,
  );
  const tokens = await (
    await backchannel('token', {
      grant_type: 'authorization_code',
      code: target.searchParams.get('code'),
      redirect_uri,
      code_verifier: verifier,
    })
  ).json();
  check(
    tokens.access_token &&
      !tokens.refresh_token &&
      tokens.expires_in > 0 &&
      tokens.expires_in <= 300,
  );
  return tokens.access_token;
}
async function status(token) {
  return (await backchannel('token/introspect', { token })).json();
}
async function exercise() {
  for (let i = 0; i < 60; i++) {
    const discovery = await request(issuer + '/.well-known/openid-configuration').catch(
      () => null,
    );
    if (discovery?.ok) {
      check((await discovery.json()).issuer === issuer);
      break;
    }
    await delay(500);
  }
  const sessions = new Set();
  const tokens = [];
  for (const user of users) {
    const token = await login(user);
    const info = await status(token);
    check(
      info.active &&
        info.iss === issuer &&
        info.sub === user.id &&
        info.client_id === client_id &&
        info.aud === client_id &&
        info.sid &&
        info.exp - info.iat <= 300 &&
        !info.scope.split(' ').includes('offline_access'),
    );
    check(eligible(info.sub) === (user.username !== 'customer'));
    sessions.add(info.sid);
    tokens.push(token);
  }
  check(sessions.size === 3);
  await backchannel('revoke', { token: tokens[0] });
  check(
    (await status(tokens[0])).active === false &&
      (await status(tokens[1])).active === true,
  );
}
exercise().catch(() => {
  process.exitCode = 1;
});
