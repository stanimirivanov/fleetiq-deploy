import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { request } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { foregroundBridge } from '../specialist/foreground.mjs';

const login = 'L'.repeat(43);
const viewer = 'viewer-a';
const query = {
  tenant_id: 'a',
  asset_id: 'loco',
  property_id: 'voltage',
  version: 1,
  start_at_ms: '1000',
  end_at_ms: '2000',
  limit: 1,
};

async function fixture(t) {
  const dir = mkdtempSync(join(tmpdir(), 'fg-'));
  const socketPath = join(dir, 'history.sock');
  const reads = [];
  const broker = {
    proxy: async (id) => {
      assert.equal(id, login);
      return { 'X-WEBAUTH-USER': viewer };
    },
    read: async (id, page) => {
      reads.push([id, page]);
      return { changes: [], next_after: null, truncated: false };
    },
  };
  const bridge = await foregroundBridge({ socketPath, broker, query });
  t.after(async () => {
    await bridge.close();
    rmSync(dir, { recursive: true, force: true });
  });
  function post(ticket, actor = viewer) {
    return new Promise((resolve, reject) => {
      const req = request(
        {
          socketPath,
          path: '/history',
          method: 'POST',
          agent: false,
          headers: { 'X-FleetIQ-Request': ticket, 'X-FleetIQ-Viewer': actor },
        },
        (res) => {
          let body = '';
          res.on('data', (c) => {
            body += c;
          });
          res.on('end', () => resolve([res.statusCode, body]));
        },
      );
      req.on('error', reject);
      req.end();
    });
  }
  return { bridge, post, reads, broker };
}
test('only one concurrent redemption reaches the fixed query for this login', async (t) => {
  const { bridge, post, reads } = await fixture(t);
  await bridge.foreground(login, new AbortController().signal, async (request) => {
    assert.equal(request.headers['X-WEBAUTH-USER'], viewer);
    assert.equal(JSON.stringify(request).includes(login), false);
    const ticket = request.body.queries[0].requestId;
    assert.deepEqual((await Promise.all([post(ticket), post(ticket)])).sort(), [
      [200, '[]'],
      [403, ''],
    ]);
  });
  assert.deepEqual(reads, [[login, query]]);
});

test('missing, mismatched and abandoned bindings cannot fetch a page', async (t) => {
  const { bridge, post, reads } = await fixture(t);
  assert.deepEqual(await post(''), [403, '']);
  let ticket;
  await assert.rejects(
    bridge.foreground(login, new AbortController().signal, async (request) => {
      ticket = request.body.queries[0].requestId;
      assert.deepEqual(await post(ticket, 'viewer-b'), [403, '']);
      assert.deepEqual(await post(ticket), [403, '']);
    }),
  );
  await assert.rejects(
    bridge.foreground(login, new AbortController().signal, async (request) => {
      ticket = request.body.queries[0].requestId;
    }),
  );
  assert.deepEqual(await post(ticket), [403, '']);
  assert.equal(reads.length, 0);
});

test('revocation after retrieval suppresses the Grafana response', async (t) => {
  const { bridge, broker, post } = await fixture(t);
  await assert.rejects(
    bridge.foreground(login, new AbortController().signal, async (request) => {
      assert.deepEqual(await post(request.body.queries[0].requestId), [200, '[]']);
      broker.proxy = async () => {
        throw Error('logged out');
      };
      return 'stale result';
    }),
    /logged out/,
  );
});

test('disconnecting the caller cancels an active broker transfer', async (t) => {
  const { bridge, broker, post } = await fixture(t);
  const controller = new AbortController();
  let aborted = false;
  broker.read = async (_id, _page, signal) => {
    controller.abort();
    aborted = signal.aborted;
    return { changes: [], next_after: null, truncated: false };
  };
  await assert.rejects(
    bridge.foreground(login, controller.signal, async (request) => {
      assert.deepEqual(await post(request.body.queries[0].requestId), [403, '']);
    }),
  );
  assert.equal(aborted, true);
});

test('shutting down the bridge prevents later dispatch without accessing the broker', async (t) => {
  const { bridge, broker } = await fixture(t);
  await bridge.close();
  let accessed = false;
  broker.proxy = async () => {
    accessed = true;
    throw Error('closed');
  };
  await assert.rejects(
    bridge.foreground(login, new AbortController().signal, async () => {}),
  );
  assert.equal(accessed, false);
});
