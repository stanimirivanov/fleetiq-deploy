import assert from 'node:assert/strict';
import test from 'node:test';
import { specialistPanel } from '../specialist/panel.mjs';

const login = 'A'.repeat(43);
const viewer = 'viewer-a';
const query = {
  tenant_id: 'tenant-a',
  asset_id: 'asset-a',
  property_id: 'electrical.voltage',
  version: 1,
  start_at_ms: '0',
  end_at_ms: '3000',
  limit: 1,
};
const change = {
  tenant_id: 'tenant-a',
  asset_id: 'asset-a',
  property_id: 'electrical.voltage',
  property_version: 1,
  interpretation: 'original',
  quality: 'good',
  event_at_ms: '1000',
  binding_id: 'voltage-binding',
  binding_revision: '1',
  event_time_basis: 'device_recorded',
  first_resolution_effective_at_ms: '1000',
  first_resolution_known_at_ms: '2200',
  source_unit: 'V',
  source: {
    received_at_ms: '2200',
    message_id: 'msg-1',
    protocol_package_id: 'synthetic',
    protocol_package_version: '1',
    output_index: 0,
    device_asset_id: 'locomotive-a',
    endpoint_id: 'traction',
    signal_id: 'voltage',
    device_recorded_at_ms: '1000',
  },
  value: { kind: 'integer', value: '9007199254740993' },
};
const page = (changes, next_after = null) => ({
  changes,
  next_after,
  truncated: next_after !== null,
});

function fixture(read, proxy = async () => ({ 'X-WEBAUTH-USER': viewer }), id = login) {
  const renders = [];
  const panel = specialistPanel({
    broker: { read, proxy },
    login: id,
    viewer,
    query: { ...query },
    render: (result) => renders.push(result),
  });
  return { panel, renders };
}

test('authorized empty history differs from denial and preserves the bound login', async () => {
  const requests = [];
  const { panel, renders } = fixture(async (id, input) => {
    requests.push([id, input]);
    return page([]);
  });
  await panel.refresh('foreground');
  assert.deepEqual(requests, [[login, query]]);
  assert.deepEqual(renders, [null, []]);
});

test('deny missing login, background jobs, identity drift and untrusted overrides before reading', async () => {
  let reads = 0;
  const read = async () => {
    reads++;
    return page([]);
  };
  for (const kind of [
    undefined,
    'alert',
    'health',
    'scheduled',
    { kind: 'foreground', after: 'override' },
  ]) {
    const { panel, renders } = fixture(read);
    await panel.refresh(kind);
    assert.deepEqual(renders, [null]);
  }
  for (const override of [null, '', 'not-a-login']) {
    assert.throws(() => fixture(read, undefined, override));
  }
  const { panel, renders } = fixture(read, async () => ({ 'X-WEBAUTH-USER': 'other' }));
  await panel.refresh('foreground');
  assert.deepEqual(renders, [null]);
  assert.equal(reads, 0);
});

test('publish completed pages together with exact ordering, duplicates, quality and values', async () => {
  const calls = [];
  const { panel, renders } = fixture(async (id, input) => {
    calls.push([id, input]);
    assert.deepEqual(renders, [null]);
    return input.after ? page([change]) : page([change], 'opaque');
  });
  await panel.refresh('foreground');
  assert.deepEqual(calls, [
    [login, query],
    [login, { ...query, after: 'opaque' }],
  ]);
  assert.deepEqual(renders, [null, [change, change]]);
});

test('reject invalid, looping, excessive and cross-scope pages without releasing a prefix', async () => {
  const invalid = [
    null,
    page([change, change]),
    page([], 'another'),
    { ...page([change]), truncated: true },
    { ...page([change], 'next'), truncated: false },
    page([change], ''),
    page([change], 'opaque'),
    page([null]),
    page([{ ...change, next_after: 'should-never-reach-render' }]),
    page([{ ...change, source: { ...change.source, credentials: 'synthetic-only' } }]),
    page([{ ...change, value: { kind: 'integer', value: 42 } }]),
    page([{ ...change, tenant_id: 'tenant-b' }]),
    page([{ ...change, asset_id: 'another' }]),
    page([{ ...change, property_version: 2 }]),
    page([{ ...change, property_id: 'temperature' }]),
    page([{ ...change, event_at_ms: '3000' }]),
    page([{ ...change, value: { kind: 'text', value: 'x'.repeat(1048576) } }]),
  ];
  for (const reply of invalid) {
    const { panel, renders } = fixture(async (_id, input) =>
      input.after ? reply : page([change], 'opaque'),
    );
    await panel.refresh('foreground');
    assert.deepEqual(renders, [null]);
  }
  let reads = 0;
  const { panel, renders } = fixture(async () => page([change], String(++reads)));
  await panel.refresh('foreground');
  assert.equal(reads, 4);
  assert.deepEqual(renders, [null]);
});

test('denial during a later page or final Viewer check clears previously published results', async () => {
  for (const denial of ['read', 'release']) {
    let changed = false;
    let first = true;
    const { panel, renders } = fixture(
      async (_id, input) => {
        if (first) return page([change]);
        if (input.after && denial === 'read') throw new Error('denied');
        if (input.after) changed = true;
        return input.after ? page([change]) : page([change], 'after');
      },
      async () => ({ 'X-WEBAUTH-USER': changed ? 'other' : viewer }),
    );
    await panel.refresh('foreground');
    first = false;
    await panel.refresh('foreground');
    assert.deepEqual(renders, [null, [change], null]);
  }
});

test('superseded and disconnected reads cannot fetch another page or overwrite a later result', async () => {
  const pending = Promise.withResolvers();
  const started = Promise.withResolvers();
  let reads = 0;
  const { panel, renders } = fixture(async () => {
    reads++;
    if (reads > 1) return page([]);
    started.resolve();
    return pending.promise;
  });
  const slow = panel.refresh('foreground');
  await started.promise;
  await panel.refresh('foreground');
  pending.resolve(page([change], 'next'));
  await slow;
  assert.equal(reads, 2);
  assert.deepEqual(renders, [null, null, []]);
  panel.close();
  await panel.refresh('foreground');
  assert.equal(reads, 2);
  assert.equal(renders.at(-1), null);
});

test('each panel keeps its own login, and closing cancels only its pending read', async () => {
  const ready = Promise.withResolvers();
  const a = fixture(async (id, _query, signal) => {
    assert.equal(id, login);
    ready.resolve(signal);
    await new Promise((resolve) =>
      signal.addEventListener('abort', resolve, { once: true }),
    );
    return page([change]);
  });
  const second = 'B'.repeat(43);
  const b = fixture(
    async (id) => {
      assert.equal(id, second);
      return page([change]);
    },
    undefined,
    second,
  );
  const slow = a.panel.refresh('foreground');
  const signal = await ready.promise;
  await b.panel.refresh('foreground');
  a.panel.close();
  assert.ok(signal.aborted);
  await slow;
  assert.deepEqual(a.renders, [null, null]);
  assert.deepEqual(b.renders, [null, [change]]);
});

test('reject unbounded or caller-selected requests and snapshot the original query', async () => {
  const spec = {
    broker: {
      proxy: async () => ({ 'X-WEBAUTH-USER': viewer }),
      read: async (_id, input) => {
        assert.deepEqual(input, query);
        return page([]);
      },
    },
    viewer,
    login,
    query: { ...query },
  };
  for (const override of [
    { limit: 101 },
    { limit: 0 },
    { after: 'injected' },
    { url: 'http://localhost' },
    { start_at_ms: '01' },
    { end_at_ms: '604800001' },
  ]) {
    assert.throws(() => specialistPanel({ ...spec, query: { ...query, ...override } }));
  }
  const renders = [];
  const panel = specialistPanel({ ...spec, render: (result) => renders.push(result) });
  spec.query.tenant_id = 'other';
  await panel.refresh('foreground');
  assert.deepEqual(renders, [null, []]);
});
