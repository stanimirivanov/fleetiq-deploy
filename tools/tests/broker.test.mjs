import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, verify } from 'node:crypto';
import { once } from 'node:events';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:https';
import { tmpdir } from 'node:os';
import test from 'node:test';
import { run } from '../process.mjs';
import { broker } from '../specialist/broker.mjs';
import { ingress } from '../specialist/ingress.mjs';
import { issuer, specialistRealm } from '../specialist/realm.mjs';
import { createRoster } from '../specialist/roster.mjs';

const subject = specialistRealm().users[0].id;
const query = { tenant_id: 'tenant-a' };
async function fixture(t) {
  const dir = mkdtempSync(`${tmpdir()}/broker-`);
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  function cert(name) {
    const file = `${dir}/${name}`;
    run('openssl', [
      'req',
      '-x509',
      '-newkey',
      'rsa:2048',
      '-nodes',
      '-days',
      '1',
      '-subj',
      `/CN=${name}`,
      '-addext',
      'subjectAltName=IP:127.0.0.1',
      '-keyout',
      `${file}.key`,
      '-out',
      `${file}.crt`,
    ]);
    return { key: readFileSync(`${file}.key`), cert: readFileSync(`${file}.crt`) };
  }
  const client = cert('broker'),
    server = cert('authority');
  const roster = createRoster(`${dir}/db`, `${dir}/anchor`, [
    { issuer, subject, viewer: 'viewer-a' },
  ]);
  t.after(() => roster.close());
  const keys = generateKeyPairSync('ed25519');
  const redirects = new Map();
  const state = {
    now: Date.now(),
    allowed: true,
    registered: new Set(),
    closed: new Set(),
    pages: 0,
  };
  const service = createServer(
    {
      ...server,
      ca: client.cert,
      requestCert: true,
      rejectUnauthorized: true,
      minVersion: 'TLSv1.3',
    },
    async (req, res) => {
      let body = '';
      for await (const chunk of req) body += chunk;
      const b = JSON.parse(body);
      const send = (obj) => res.end(JSON.stringify(obj));
      if (req.url === '/exchange') {
        const pending = redirects.get(b.state);
        redirects.delete(b.state);
        if (
          !pending ||
          createHash('sha256').update(b.verifier).digest('base64url') !==
            pending.challenge
        )
          return send(null);
        return send({
          issuer,
          subject: b.code === 'alpha' ? subject : 'customer',
          nonce: pending.nonce,
          sid: b.state,
          expires_ms: state.now + 300000,
        });
      }
      if (req.url === '/private/v1/history') {
        const [data, sig] = req.headers.authorization.slice(7).split('.');
        const claims = JSON.parse(Buffer.from(data, 'base64url'));
        if (
          !verify(
            null,
            Buffer.from(data),
            keys.publicKey,
            Buffer.from(sig, 'base64url'),
          ) ||
          !state.registered.has(claims.issuance) ||
          claims.scope !== 'fleetiq.history.read'
        )
          return send(null);
        state.pages++;
        if (state.holdPage) {
          res.on('close', () => state.closedPage.resolve(!res.writableEnded));
          res.write('{"rows":[');
          state.holdPage.resolve();
          return;
        }
        state.during?.();
        return send({ rows: [42] });
      }
      if (req.url === '/status') state.onStatus?.();
      const { issuance } = b;
      if (req.url === '/register' && !state.reject) state.registered.add(issuance);
      if (req.url === '/close' && !state.failClose) state.closed.add(issuance);
      send({
        challenge: b.challenge,
        receipt: createHash('sha256').update(body).digest('base64url'),
        grant: state.grant ?? 'telemetry.read',
        role: state.role ?? 'Viewer',
        issuance,
        observed_ms: state.now - (state.age ?? 0),
        active: state.allowed && !state.closed.has(issuance),
        committed: state.registered.has(issuance),
        closed: state.closed.has(issuance),
        viewer: 'viewer-a',
      });
    },
  );
  service.listen(0, '127.0.0.1');
  await once(service, 'listening');
  t.after(() => service.close());
  const start = (tenants = []) =>
    broker({
      roster,
      tenants,
      now: () => state.now,
      keys,
      tls: { ...client, ca: server.cert, port: service.address().port },
    });
  const app = start(['tenant-a']);
  async function login(code = 'alpha', pending = app.begin()) {
    assert.equal(pending.challenge.length, 43);
    redirects.set(pending.state, pending);
    return app.finish(pending.state, pending.binding, code);
  }
  return { app, state, login, start, roster, redirects };
}

test('two sessions, Viewer-only proxy, independent durable logout and restart', async (t) => {
  const { app, login, state, start } = await fixture(t);
  const a = await login(),
    b = await login();
  assert.equal(a === b, false);
  assert.deepEqual(await app.proxy(a), { 'X-WEBAUTH-USER': 'viewer-a' });
  assert.deepEqual(await app.read(a, query), { rows: [42] });
  assert.equal(await app.logout(a), true);
  assert.equal(state.closed.size, 1);
  await assert.rejects(app.read(a, query));
  assert.deepEqual(await app.read(b, query), { rows: [42] });
  await assert.rejects(start().proxy(b));
  state.failClose = true;
  assert.equal(await app.logout(b), false);
  await assert.rejects(app.proxy(b));
});

test('reject customer, invalidated redirect, replay, uncommitted issuance and implicit enrollment', async (t) => {
  const { app, login, state, start, roster, redirects } = await fixture(t);
  await assert.rejects(login('customer'));
  const lost = app.begin();
  roster.set(issuer, subject, false);
  roster.set(issuer, subject, true);
  await assert.rejects(login('alpha', lost));
  const p = app.begin();
  await assert.rejects(app.finish(p.state, 'wrong', 'alpha'));
  await assert.rejects(login('alpha', p));
  state.reject = true;
  await assert.rejects(login());
  state.reject = false;
  const empty = start(),
    pending = empty.begin();
  redirects.set(pending.state, pending);
  const id = await empty.finish(pending.state, pending.binding, 'alpha');
  await assert.rejects(empty.read(id, query));
  assert.equal(state.pages, 0);
});

test('discard buffered results, reject stale replies, grant loss, timeout and late redirects', async (t) => {
  const { app, login, state } = await fixture(t);
  const a = await login();
  state.during = () => {
    state.grant = 'unrelated';
  };
  await assert.rejects(app.read(a, query));
  assert.equal(state.pages, 1);
  state.now += 60000;
  await assert.rejects(app.proxy(a));
  state.allowed = true;
  await assert.rejects(app.proxy(a));
  const b = await login();
  state.age = 30000;
  await assert.rejects(app.proxy(b));
  state.age = 0;
  const c = await login(),
    p = app.begin();
  state.now += 300000;
  await assert.rejects(app.proxy(c));
  await assert.rejects(login('alpha', p));
});

test('refuse non-Viewer and terminally invalidate pending and active access on shutdown', async (t) => {
  const { app, login, state } = await fixture(t);
  state.role = 'Admin';
  await assert.rejects(login());
  state.role = 'Viewer';
  const id = await login();
  state.allowed = false;
  state.now += 60000;
  await assert.rejects(app.proxy(id));
  state.allowed = true;
  await assert.rejects(app.proxy(id));
  const b = await login(),
    pending = app.begin();
  app.stop();
  await assert.rejects(login('alpha', pending));
  await assert.rejects(app.proxy(b));
  assert.throws(() => app.begin());
});
test('fixed ingress strips identity headers and blocks independent Grafana access', async (t) => {
  const { app, redirects } = await fixture(t);
  let upstream;
  const handle = ingress(app, async (headers) => {
    upstream = headers;
    return 'synthetic';
  });
  const origin = 'https://localhost:8443';
  const get = (path, cookie = '') =>
    handle(
      new Request(origin + path, { headers: { cookie, 'X-WEBAUTH-USER': 'admin' } }),
    );
  const login = await get('/login');
  const params = new URL(login.headers.get('location')).searchParams;
  const state = params.get('state');
  redirects.set(state, {
    nonce: params.get('nonce'),
    challenge: params.get('code_challenge'),
  });
  const callback = await get(
    `/callback?${new URLSearchParams({ state, iss: issuer, code: 'alpha' })}`,
    login.headers.get('set-cookie').split(';')[0],
  );
  assert.equal(callback.status, 303);
  const header = callback.headers.get('set-cookie');
  assert.ok(header.includes('Secure; HttpOnly; SameSite=Lax'));
  const cookie = header.split(';')[0];
  assert.equal((await get('/dashboard', cookie)).status, 200);
  assert.deepEqual(upstream, { 'X-WEBAUTH-USER': 'viewer-a' });
  for (const path of [
    '/login/generic_oauth',
    '/api/ds/query',
    '/dashboard?admin=true',
    '/logout',
  ])
    assert.equal((await get(path, cookie)).status, 403);
  assert.equal((await get('/dashboard')).status, 403);
  const logout = await handle(
    new Request(`${origin}/logout`, { method: 'POST', headers: { origin, cookie } }),
  );
  assert.equal(logout.status, 303);
  assert.equal((await get('/dashboard', cookie)).status, 403);
});

test('a cancelled foreground read closes the partial TLS response without closing the login', async (t) => {
  const { app, login, state } = await fixture(t);
  const id = await login();
  await assert.rejects(
    app.read(id, query, AbortSignal.abort()),
    /^Error: Specialist access denied$/,
  );
  assert.equal(state.pages, 0);
  state.holdPage = Promise.withResolvers();
  state.closedPage = Promise.withResolvers();
  const controller = new AbortController();
  const pending = app.read(id, query, controller.signal);
  await state.holdPage.promise;
  const deadline = AbortSignal.timeout(2500);
  controller.abort(new Error('synthetic private diagnostic'));
  await assert.rejects(pending, /^Error: Specialist access denied$/);
  assert.equal(await state.closedPage.promise, true);
  assert.equal(
    deadline.aborted,
    false,
    'peer must close before the ordinary five-second transport timeout',
  );
  state.holdPage = null;
  assert.deepEqual(await app.read(id, query), { rows: [42] });
  assert.equal(state.pages, 2);
});

test('cancellation during status checks blocks dispatch and release without skipping denial', async (t) => {
  const { app, login, state } = await fixture(t);
  const id = await login();
  for (const stopAt of [1, 2]) {
    const controller = new AbortController();
    let calls = 0;
    state.onStatus = () => {
      if (++calls === stopAt) controller.abort();
    };
    await assert.rejects(
      app.read(id, query, controller.signal),
      /^Error: Specialist access denied$/,
    );
    assert.equal(state.pages, stopAt - 1);
    state.onStatus = null;
    assert.deepEqual(await app.proxy(id), { 'X-WEBAUTH-USER': 'viewer-a' });
  }
  const controller = new AbortController();
  state.onStatus = () => {
    state.allowed = false;
    controller.abort();
  };
  await assert.rejects(
    app.read(id, query, controller.signal),
    /^Error: Specialist access denied$/,
  );
  state.onStatus = null;
  state.allowed = true;
  await assert.rejects(app.proxy(id));
});
