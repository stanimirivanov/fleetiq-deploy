import { issuer } from './realm.mjs';

const origin = 'https://localhost:8443';
const cookie = (id, age) =>
  `__Host-specialist=${id}; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=${age}`;

// The injected dashboard adapter is the only upstream. It receives fresh
// headers and returns HTML, never response headers or a Grafana cookie.
export function ingress(app, dashboard) {
  return async function handle(request) {
    const headers = new Headers({
      'Cache-Control': 'no-store',
      'Referrer-Policy': 'no-referrer',
      'X-Content-Type-Options': 'nosniff',
    });
    const deny = () => new Response(null, { status: 403, headers });
    const redirect = (location, id, age) => {
      headers.set('Location', location);
      headers.set('Set-Cookie', cookie(id, age));
      return new Response(null, { status: 303, headers });
    };
    try {
      const url = new URL(request.url);
      if (url.origin !== origin || request.headers.has('authorization')) return deny();
      const session = /^__Host-specialist=([\w-]{43})$/.exec(
        request.headers.get('cookie') ?? '',
      )?.[1];
      if (
        request.method === 'POST' &&
        request.headers.get('origin') === origin &&
        url.pathname === '/logout' &&
        !url.search &&
        session
      ) {
        headers.set('Set-Cookie', cookie('', 0));
        return (await app.logout(session))
          ? redirect(`${origin}/signed-out`, '', 0)
          : deny();
      }
      if (request.method !== 'GET') return deny();
      if (url.pathname === '/login' && !url.search) {
        const { binding, nonce, state, challenge } = app.begin();
        const target = new URL(`${issuer}/protocol/openid-connect/auth`);
        target.search = new URLSearchParams({
          client_id: 'fleetiq-grafana-broker-pilot-01',
          redirect_uri: `${origin}/callback`,
          response_type: 'code',
          scope: 'openid',
          nonce,
          state,
          code_challenge_method: 'S256',
          code_challenge: challenge,
        });
        return redirect(target.href, binding, 60);
      }
      if (!session) return deny();
      if (url.pathname === '/callback') {
        const q = url.searchParams;
        if (
          q.size !== 3 ||
          q.get('iss') !== issuer ||
          !q.has('code') ||
          !q.has('state')
        )
          return deny();
        const id = await app.finish(q.get('state'), session, q.get('code'));
        return redirect(`${origin}/dashboard`, id, 300);
      }
      if (url.pathname !== '/dashboard' || url.search) return deny();
      const html = await dashboard(await app.proxy(session));
      await app.proxy(session);
      if (typeof html !== 'string' || Buffer.byteLength(html) > 1048576) return deny();
      headers.set('Content-Type', 'text/html; charset=utf-8');
      return new Response(html, { headers });
    } catch {
      return deny();
    }
  };
}
