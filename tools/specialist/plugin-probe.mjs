import { randomBytes } from 'node:crypto';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { startPrivate } from '../process.mjs';
import { foregroundBridge } from './foreground.mjs';

const directory = mkdtempSync(`${tmpdir()}/plugin-`);
const login = randomBytes(32).toString('base64url');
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
let reads = 0;
const broker = {
  async proxy(id) {
    if (id !== login) throw Error('Incorrect login');
    return { 'X-WEBAUTH-USER': viewer };
  },
  async read(id, page) {
    if (
      id !== login ||
      page.after !== (reads === 0 ? undefined : 'page-two') ||
      ++reads > 2
    )
      throw Error('Unexpected page');
    const first = reads === 1;
    return {
      truncated: first,
      next_after: first ? 'page-two' : null,
      changes: [
        {
          tenant_id: 'a',
          asset_id: 'loco',
          property_id: 'voltage',
          property_version: 1,
          binding_id: 'binding',
          binding_revision: '1',
          interpretation: 'original',
          event_at_ms: first ? '1200' : '1300',
          event_time_basis: 'device_recorded',
          first_resolution_effective_at_ms: '1000',
          first_resolution_known_at_ms: '1500',
          quality: first ? 'good' : 'uncertain',
          source_unit: 'V',
          value: first
            ? { kind: 'integer', value: '9007199254740993' }
            : { kind: 'decimal', value: '73.100' },
          source: {
            message_id: `m${reads}`,
            protocol_package_id: 'synthetic',
            protocol_package_version: '1',
            output_index: 0,
            device_asset_id: 'motor',
            endpoint_id: 'traction',
            signal_id: 'voltage',
            device_recorded_at_ms: first ? '1200' : '1300',
            received_at_ms: '1500',
          },
        },
      ],
    };
  },
};
let bridge;
try {
  bridge = await foregroundBridge({
    socketPath: `${directory}/history.sock`,
    broker,
    query,
  });
  await bridge.foreground(
    login,
    new AbortController().signal,
    async ({ headers, body }) => {
      const child = startPrivate('./target/history-probe', [], { timeout: 20000 });
      child.output.resume();
      child.input.on('error', () => {});
      child.input.end(
        JSON.stringify({
          directory,
          viewer: headers['X-WEBAUTH-USER'],
          model: body.queries[0],
        }),
      );
      if ((await child.exited) !== 0 || reads !== 2) throw Error('Plugin probe failed');
    },
  );
} finally {
  await bridge?.close();
  rmSync(directory, { recursive: true, force: true });
}
console.log('Compiled plugin returned both exact observations and refused replay.');
