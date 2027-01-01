// Isolated synthetic qualification only. No installation or environment defaults.
import { createHash, createPublicKey, randomBytes, sign } from 'node:crypto';
import { request } from 'node:https';
import { eligible, issuer } from './realm.mjs';

const random = () => randomBytes(32).toString('base64url');
const digest = (value) => createHash('sha256').update(value).digest('base64url');
const client = 'fleetiq-grafana-broker-pilot-01';
const denied = () => new Error('Specialist access denied');
function requireAccess(ok) {
  if (!ok) throw denied();
}

function transport({ port, key, cert, ca }) {
  requireAccess(Number.isInteger(port) && port > 0 && key && cert && ca);
  return (path, payload, token, signal) =>
    new Promise((resolve, reject) => {
      const body = JSON.stringify(payload);
      requireAccess(Buffer.byteLength(body) <= 16384);
      const headers = { 'Content-Type': 'application/json' };
      if (token) headers.Authorization = `Bearer ${token}`;
      const timeout = AbortSignal.timeout(5000);
      const req = request(
        {
          host: '127.0.0.1',
          port,
          key,
          cert,
          ca,
          agent: false,
          minVersion: 'TLSv1.3',
          method: 'POST',
          path,
          headers,
          signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
        },
        (res) => {
          let size = 0;
          const chunks = [];
          res.on('error', () => reject(denied()));
          res.on('data', (chunk) => {
            size += chunk.length;
            if (size > 1048576) {
              res.destroy();
              reject(denied());
            } else chunks.push(chunk);
          });
          res.on('end', () => {
            try {
              requireAccess(res.complete && res.statusCode === 200);
              resolve(JSON.parse(Buffer.concat(chunks).toString('utf8')));
            } catch {
              reject(denied());
            }
          });
        },
      );
      req.on('error', () => reject(denied()));
      req.end(body);
    });
}

export function broker({ roster, tenants = [], keys, tls, now = Date.now }) {
  const post = transport(tls);
  const enrolled = new Set(tenants);
  const pending = new Map(),
    sessions = new Map();
  requireAccess(keys.privateKey.asymmetricKeyType === 'ed25519');
  const trust = digest(createPublicKey(keys.privateKey).export({ format: 'jwk' }).x);
  let stopped = false;

  function begin() {
    for (const [id, p] of pending) if (p.until <= now()) pending.delete(id);
    for (const [id, s] of sessions)
      if (s.claims.expires_ms <= now()) sessions.delete(id);
    const snapshot = roster.begin();
    requireAccess(!stopped && snapshot && pending.size + sessions.size < 128);
    const state = random(),
      binding = random(),
      verifier = random(),
      nonce = random();
    pending.set(state, { binding, verifier, nonce, snapshot, until: now() + 60000 });
    return { state, binding, nonce, challenge: digest(verifier) };
  }

  async function evidence(s, path, tenant) {
    const challenge = random(),
      sent = now();
    const payload = { ...s.claims, challenge, tenant };
    const reply = await post(path, payload);
    const at = now();
    requireAccess(
      reply?.challenge === challenge &&
        reply.issuance === s.claims.issuance &&
        reply.receipt === digest(JSON.stringify(payload)) &&
        Number.isSafeInteger(reply.observed_ms) &&
        reply.observed_ms >= sent &&
        reply.observed_ms <= at &&
        at - sent < 30000,
    );
    if (path === '/close') return reply.closed === true;
    requireAccess(
      !stopped &&
        reply.active === true &&
        reply.committed === true &&
        reply.closed === false &&
        reply.viewer === s.member.viewer &&
        reply.role === 'Viewer' &&
        (tenant === undefined || reply.grant === 'telemetry.read') &&
        roster.current(s.member) &&
        at < s.claims.expires_ms &&
        sent >= s.claims.issued_ms,
    );
    return true;
  }

  async function finish(state, binding, code) {
    const p = pending.get(state);
    pending.delete(state);
    requireAccess(
      p &&
        binding === p.binding &&
        now() < p.until &&
        typeof code === 'string' &&
        code.length > 0,
    );
    const identity = await post('/exchange', {
      client,
      state,
      code,
      verifier: p.verifier,
    });
    const at = now();
    requireAccess(
      identity?.issuer === issuer &&
        eligible(identity.subject) &&
        identity.nonce === p.nonce &&
        typeof identity.sid === 'string' &&
        identity.sid.length &&
        Number.isSafeInteger(identity.expires_ms) &&
        identity.expires_ms > at &&
        at < p.until &&
        !stopped,
    );
    const member = roster.admit(p.snapshot, issuer, identity.subject);
    requireAccess(member);
    const claims = {
      type: 'fleetiq-history-v1',
      issuer: 'https://127.0.0.1:8443/delegated',
      client,
      audiences: ['urn:fleetiq:delegated-history:pilot-01'],
      scope: 'fleetiq.history.read',
      authority: issuer,
      subject: member.subject,
      session: digest(identity.sid),
      issuance: random(),
      issued_ms: at,
      expires_ms: Math.min(identity.expires_ms, at + 300000),
      revision: member.revision,
      authority_instance: digest(member.instance),
      trust,
    };
    const s = { claims, member };
    await evidence(s, '/register');
    requireAccess(!stopped && now() < p.until && sessions.size < 128);
    const data = Buffer.from(JSON.stringify(claims)).toString('base64url');
    s.token = `${data}.${sign(null, Buffer.from(data), keys.privateKey).toString('base64url')}`;
    const id = random();
    sessions.set(id, s);
    return id;
  }

  async function check(id, s, tenant) {
    try {
      requireAccess(
        s &&
          sessions.get(id) === s &&
          now() < s.claims.expires_ms &&
          roster.current(s.member),
      );
      await evidence(s, '/status', tenant);
      requireAccess(sessions.get(id) === s);
    } catch {
      sessions.delete(id);
      throw denied();
    }
  }

  return {
    begin,
    finish,
    async proxy(id) {
      const s = sessions.get(id);
      await check(id, s);
      requireAccess(sessions.get(id) === s);
      return { 'X-WEBAUTH-USER': s.member.viewer };
    },
    async read(id, input, signal) {
      requireAccess(
        signal === undefined || (signal instanceof AbortSignal && !signal.aborted),
      );
      const query = structuredClone(input);
      requireAccess(enrolled.has(query.tenant_id));
      const s = sessions.get(id);
      await check(id, s, query.tenant_id);
      requireAccess(!signal?.aborted && sessions.get(id) === s);
      const page = await post('/private/v1/history', query, s.token, signal);
      await check(id, s, query.tenant_id);
      requireAccess(!signal?.aborted && sessions.get(id) === s && page !== null);
      return page;
    },
    async logout(id) {
      const s = sessions.get(id);
      sessions.delete(id);
      if (!s) return false;
      try {
        return await evidence(s, '/close');
      } catch {
        return false;
      }
    },
    stop() {
      stopped = true;
      pending.clear();
      sessions.clear();
    },
  };
}
