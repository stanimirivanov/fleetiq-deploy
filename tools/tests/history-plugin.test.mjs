import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { parse } from 'yaml';

const base = new URL('../../plugins/history/', import.meta.url);

test('the frontend registers one backend data source with a fixed, noneditable provisioning entry', async (t) => {
  const metadata = JSON.parse(readFileSync(new URL('assets/plugin.json', base)));
  const provision = parse(readFileSync(new URL('provisioning.yaml', base), 'utf8'));
  assert.equal(metadata.id, 'fleetiq-history-datasource');
  assert.equal(metadata.backend, true);
  assert.equal(metadata.alerting, false);
  assert.equal(metadata.executable, 'gpx_history');
  assert.deepEqual(provision.datasources, [
    {
      name: 'FleetIQ History',
      type: metadata.id,
      uid: 'fleetiq-history',
      orgId: 1,
      access: 'proxy',
      editable: false,
      isDefault: false,
      jsonData: { disableMetricsLookup: true },
    },
  ]);
  class Backend {}
  class Plugin {
    constructor(source) {
      this.source = source;
    }
  }
  const exported = [];
  t.after(() => {
    delete globalThis.System;
  });
  globalThis.System = {
    register(names, factory) {
      assert.deepEqual(names, ['@grafana/data', '@grafana/runtime']);
      const module = factory((name, value) => exported.push([name, value]));
      module.setters[0]({ DataSourcePlugin: Plugin });
      module.setters[1]({ DataSourceWithBackend: Backend });
      module.execute();
    },
  };
  await import(new URL('assets/module.js', base));
  assert.equal(exported.length, 1);
  const [[name, plugin]] = exported;
  assert.equal(name, 'plugin');
  assert.ok(plugin instanceof Plugin);
  assert.ok(new plugin.source() instanceof Backend);
});
