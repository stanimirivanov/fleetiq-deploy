import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { lstatSync } from 'node:fs';
import { createServer } from 'node:http';
import { dirname } from 'node:path';
import { specialistPanel } from './panel.mjs';

export async function foregroundBridge({ socketPath, broker, query }) {
  const parent = lstatSync(dirname(socketPath));
  if (
    !parent.isDirectory() ||
    parent.uid !== process.getuid() ||
    (parent.mode & 0o077) !== 0
  )
    throw Error('Private directory required');
  const fixed = structuredClone(query);
  const pending = new Map();
  const shutdown = new AbortController();
  const server = createServer(async (req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    const deny = () => {
      if (!res.destroyed) res.writeHead(403).end();
    };
    const key = req.headers['x-fleetiq-request'];
    const grant = pending.get(key);
    if (!grant) return deny();
    pending.delete(key);
    if (
      req.method !== 'POST' ||
      req.url !== '/history' ||
      req.headers['x-fleetiq-viewer'] !== grant.viewer ||
      req.headers['transfer-encoding'] !== undefined ||
      req.headers['content-length'] !== '0'
    )
      return deny();
    const { panel, signal } = grant;
    res.once('close', () => panel.close());
    try {
      signal.throwIfAborted();
      await panel.refresh('foreground');
      signal.throwIfAborted();
      if (!grant.rows || res.destroyed) return deny();
      grant.released = true;
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify(grant.rows));
    } catch {
      deny();
    }
  });
  server.listen(socketPath);
  await once(server, 'listening');
  return {
    async foreground(login, cancel, dispatch) {
      const signal = AbortSignal.any([
        shutdown.signal,
        cancel,
        AbortSignal.timeout(30000),
      ]);
      signal.throwIfAborted();
      const headers = await broker.proxy(login);
      const viewer = headers['X-WEBAUTH-USER'];
      const grant = { signal, viewer };
      const panel = specialistPanel({
        broker,
        login,
        viewer,
        query: fixed,
        render: (rows) => {
          grant.rows = rows;
        },
      });
      grant.panel = panel;
      const requestId = randomBytes(32).toString('base64url');
      const stop = () => {
        pending.delete(requestId);
        panel.close();
      };
      signal.throwIfAborted();
      signal.addEventListener('abort', stop, { once: true });
      pending.set(requestId, grant);
      try {
        const result = await dispatch(
          {
            headers: { 'X-WEBAUTH-USER': viewer },
            body: {
              from: fixed.start_at_ms,
              to: fixed.end_at_ms,
              queries: [
                {
                  refId: 'A',
                  datasource: {
                    type: 'fleetiq-history-datasource',
                    uid: 'fleetiq-history',
                  },
                  requestId,
                },
              ],
            },
          },
          signal,
        );
        if (!grant.released || (await broker.proxy(login))['X-WEBAUTH-USER'] !== viewer)
          throw Error('Foreground request denied');
        signal.throwIfAborted();
        return result;
      } finally {
        signal.removeEventListener('abort', stop);
        stop();
      }
    },
    async close() {
      if (shutdown.signal.aborted) return;
      shutdown.abort();
      const closed = once(server, 'close');
      server.close();
      server.closeAllConnections();
      await closed;
    },
  };
}
