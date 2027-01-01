function requireAccess(ok) {
  if (!ok) throw new Error('Specialist panel unavailable');
}

function milliseconds(value) {
  requireAccess(typeof value === 'string' && /^(?:0|-?[1-9][0-9]{0,18})$/.test(value));
  const n = BigInt(value);
  requireAccess(BigInt.asIntN(64, n) === n);
  return n;
}

function fixedQuery(input) {
  const q = structuredClone(input);
  const window = milliseconds(q.end_at_ms) - milliseconds(q.start_at_ms);
  requireAccess(
    Object.keys(q).length === 7 &&
      [q.tenant_id, q.asset_id, q.property_id].every(
        (id) => typeof id === 'string' && id.length > 0,
      ) &&
      Number.isInteger(q.version) &&
      q.version > 0 &&
      q.version <= 0xffffffff &&
      Number.isInteger(q.limit) &&
      q.limit >= 1 &&
      q.limit <= 100 &&
      window > 0n &&
      window <= 604800000n,
  );
  return q;
}

const changeKeys = [
  'tenant_id',
  'asset_id',
  'property_id',
  'property_version',
  'binding_id',
  'binding_revision',
  'interpretation',
  'quality',
  'event_at_ms',
  'event_time_basis',
  'first_resolution_effective_at_ms',
  'first_resolution_known_at_ms',
  'source_unit',
  'value',
  'source',
];
const sourceKeys = [
  'message_id',
  'protocol_package_id',
  'protocol_package_version',
  'output_index',
  'device_asset_id',
  'endpoint_id',
  'signal_id',
  'device_recorded_at_ms',
  'received_at_ms',
];

function exactFields(row, keys) {
  return (
    Object.keys(row).length === keys.length &&
    keys.every((key) => Object.hasOwn(row, key))
  );
}

function inScope(change, q) {
  const event = milliseconds(change.event_at_ms);
  const { kind, value } = change.value;
  const validValue =
    kind === 'boolean'
      ? typeof value === 'boolean'
      : ['integer', 'decimal', 'text'].includes(kind) && typeof value === 'string';
  return (
    exactFields(change, changeKeys) &&
    exactFields(change.source, sourceKeys) &&
    exactFields(change.value, ['kind', 'value']) &&
    validValue &&
    ['good', 'uncertain', 'invalid'].includes(change.quality) &&
    change.tenant_id === q.tenant_id &&
    change.asset_id === q.asset_id &&
    change.property_id === q.property_id &&
    change.property_version === q.version &&
    event >= BigInt(q.start_at_ms) &&
    event < BigInt(q.end_at_ms)
  );
}

async function history(broker, login, request, signal) {
  const changes = [];
  const cursors = new Set();
  let query = { ...request };
  for (let page = 0; page < 4; page++) {
    requireAccess(Buffer.byteLength(JSON.stringify(query)) <= 16384);
    signal.throwIfAborted();
    const result = await broker.read(login, query, signal);
    signal.throwIfAborted();
    requireAccess(Buffer.byteLength(JSON.stringify(result)) <= 1048576);
    const { changes: rows, next_after: next, truncated } = result;
    requireAccess(
      Array.isArray(rows) &&
        rows.length <= request.limit &&
        rows.every((row) => inScope(row, request)),
    );
    changes.push(...rows);
    if (next === null && truncated === false) return changes;
    requireAccess(
      truncated === true &&
        rows.length > 0 &&
        typeof next === 'string' &&
        next.length > 0 &&
        !cursors.has(next),
    );
    cursors.add(next);
    query = { ...request, after: next };
  }
  throw new Error('Panel page budget exhausted');
}

export function specialistPanel({ broker, login, viewer, query, render }) {
  requireAccess(
    typeof login === 'string' &&
      /^[A-Za-z0-9_-]{43}$/.test(login) &&
      typeof viewer === 'string' &&
      /^[a-z0-9-]+$/.test(viewer),
  );
  const request = fixedQuery(query);
  let active;
  let closed = false;
  async function check(signal) {
    signal.throwIfAborted();
    const headers = await broker.proxy(login);
    signal.throwIfAborted();
    requireAccess(headers['X-WEBAUTH-USER'] === viewer);
  }
  return {
    close() {
      closed = true;
      active?.abort();
      render(null);
    },
    async refresh(kind) {
      if (closed) return;
      active?.abort();
      render(null);
      if (kind !== 'foreground') return;
      active = new AbortController();
      const { signal } = active;
      let changes;
      try {
        await check(signal);
        changes = await history(broker, login, request, signal);
        await check(signal);
      } catch {
        return;
      }
      if (!signal.aborted) render(changes);
    },
  };
}
