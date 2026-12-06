import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const readSql = (file) =>
  readFileSync(
    new URL(`../../operations/rebuild-current-observer/${file}`, import.meta.url),
    'utf8',
  )
    .replace(/^--.*$/gmu, '')
    .replace(/\s+/gu, ' ');

const inputTables = [
  'metadata.property_definitions',
  'metadata.asset_type_definitions',
  'metadata.asset_type_properties',
  'metadata.assets',
  'metadata.communication_devices',
  'metadata.device_endpoints',
  'metadata.signal_bindings',
  'metadata.signal_binding_revisions',
  'ingestion.accepted_messages',
  'ingestion.decoded_message_results',
  'ingestion.decoded_observations',
];

const mutation =
  /\b(?:CREATE|ALTER|DROP|TRUNCATE|UPDATE\s+\w+\.|DELETE FROM|GRANT|REVOKE)\b/iu;

test('the installed recovery seed only appends the equivalent reviewed synthetic inputs', () => {
  const seed = readSql('seed-recovery.sql');
  const target = readSql('recovery-target.sql');
  assert.deepEqual(
    [...seed.matchAll(/\bINSERT INTO (\w+\.\w+)/gu)].map(([, table]) => table),
    inputTables,
  );
  assert.doesNotMatch(seed, mutation);
  assert.match(seed, /BEGIN; \\ir recovery-target\.sql .*COMMIT;/u);
  assert.match(
    target,
    /ARRAY\['tenant-recovery-normal', 'tenant-recovery-lost-response'\]/u,
  );
  assert.match(seed, /identity\.tenant_provisionings/u);
  for (const table of [
    'metadata.assets',
    'ingestion.accepted_messages',
    'projection.tenant_heads',
  ]) {
    assert.ok(
      seed.includes(`EXISTS (SELECT FROM ${table} WHERE tenant_id = fixture_tenant)`),
    );
  }
  assert.match(seed, /VALUES \('old', 1000, 111\), \('new', 2000, 222\)/u);
  assert.match(seed, /'device', 'vendor\.fixture', '1', observation\.event_ms/u);
  assert.match(
    seed,
    /0, 'main', 'voltage', observation\.event_ms, 'integer', observation\.volts, 'volt', 'good'/u,
  );
});

test('the fixture requires the reviewed primary and verifies the unprojected semantic output', () => {
  const target = readSql('recovery-target.sql');
  const verify = readSql('verify-recovery-seed.sql');
  assert.match(target, /:'recovery_target'.*registered-disposable-recovery/u);
  assert.match(
    target,
    /datname = current_database\(\).*oid = current_setting\('fleetiq\.recovery_database_oid'\)::oid.*datdba = session_user::regrole/u,
  );
  assert.match(target, /pg_is_in_recovery\(\)/u);
  assert.match(target, /pg_stat_ssl/u);
  assert.match(target, /fleetiq_project_current/u);
  assert.doesNotMatch(target, mutation);
  assert.doesNotMatch(verify, mutation);
  assert.doesNotMatch(verify, /\bINSERT INTO\b/u);
  assert.match(
    verify,
    /BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; \\ir recovery-target\.sql/u,
  );
  assert.match(verify, /\(generation, revision, processed_count\) = \(1, 0, 0\)/u);
  assert.match(
    verify,
    /EXISTS \(SELECT FROM projection\.current_properties WHERE tenant_id = fixture_tenant\)/u,
  );
  assert.match(verify, /JOIN projection\.pending_changes/u);
  assert.match(verify, /status = 'completed'/u);
  assert.match(verify, /VALUES \('old', 1000, 111\), \('new', 2000, 222\)/u);
});
