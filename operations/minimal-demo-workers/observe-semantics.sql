\set ON_ERROR_STOP on
\unset receipt
BEGIN READ ONLY;
SET LOCAL statement_timeout = '2s';
SET LOCAL lock_timeout = '1s';

-- Bind each sample to the installed primary, one decoded output, and an
-- independently commissioned expected binding and property version.
WITH work AS (
  SELECT w.*
  FROM history.semantic_work w
  WHERE (w.tenant_id, w.message_id, w.protocol_package_id,
         w.protocol_package_version, w.output_index) =
        (:'tenant_id', :'message_id', :'package_id', :'package_version', :'output_index'::bigint)
), history AS (
  SELECT h.*
  FROM history.asset_property_changes h
  JOIN work w USING (tenant_id, message_id, protocol_package_id, protocol_package_version, output_index)
), change AS (
  SELECT h.*
  FROM history h
  JOIN work w USING (tenant_id, message_id, protocol_package_id, protocol_package_version,
                     output_index, binding_id, binding_revision, event_time_basis)
  WHERE h.resolution_known_at_ms = w.known_at_ms
), current_winner AS (
  SELECT p.*
  FROM projection.current_properties p
  WHERE (p.tenant_id, p.asset_id, p.property_id, p.property_version) =
        (:'tenant_id', :'asset_id', :'property_id', :'property_version'::bigint)
)
SELECT jsonb_build_object(
  'databaseOid', dat.oid::bigint,
  'source', encode(sha256(convert_to(jsonb_build_array(w.tenant_id, w.message_id,
      w.protocol_package_id, w.protocol_package_version, w.output_index)::text, 'UTF8')), 'hex'),
  'expectation', encode(sha256(convert_to(jsonb_build_array(w.tenant_id, :'binding_id'::text,
      :'binding_revision'::numeric, :'asset_id'::text, :'property_id'::text,
      :'property_version'::bigint)::text, 'UTF8')), 'hex'),
  'tenantActive', t.is_active,
  'policyVersion', w.policy_version,
  'eventTimeBasis', w.event_time_basis,
  'knownAtMs', w.known_at_ms,
  'semanticStatus', w.status,
  'semanticReason', w.reason,
  'semanticGeneration', w.generation,
  'semanticLeaseUntilMs', w.lease_until_ms,
  'bindingRevision', w.binding_revision::text,
  'selected', COALESCE((w.binding_id, w.binding_revision, b.target_asset_id,
      b.target_property_id, b.target_property_version) =
      (:'binding_id', :'binding_revision'::numeric, :'asset_id',
      :'property_id', :'property_version'::bigint), false),
  'latestBindingRevision', latest.revision::text,
  'latestBindingRecordedAtMs', latest.recorded_at_ms,
  'historyCount', (SELECT count(*) FROM history),
  'attributed', h.message_id IS NOT NULL,
  'changeFingerprint', CASE WHEN h.message_id IS NOT NULL THEN
    encode(sha256(convert_to(to_jsonb(h)::text, 'UTF8')), 'hex') END,
  'projectionPending', EXISTS (
    SELECT FROM projection.pending_changes q
    WHERE (q.tenant_id, q.message_id, q.protocol_package_id, q.protocol_package_version,
           q.output_index, q.binding_id, q.binding_revision, q.event_time_basis) =
          (h.tenant_id, h.message_id, h.protocol_package_id, h.protocol_package_version,
           h.output_index, h.binding_id, h.binding_revision, h.event_time_basis)
  ),
  'currentMatches', COALESCE(
    (p.message_id, p.protocol_package_id, p.protocol_package_version,
     p.output_index, p.binding_id, p.binding_revision, p.event_time_basis, p.event_at_ms) =
    (h.message_id, h.protocol_package_id, h.protocol_package_version,
     h.output_index, h.binding_id, h.binding_revision, h.event_time_basis, h.event_at_ms), false),
  'currentPresent', p.message_id IS NOT NULL,
  'projectionGeneration', head.generation::text,
  'projectionRevision', head.revision::text,
  'projectionProcessedCount', head.processed_count::text,
  'sampledAtMs', floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint
) AS receipt
FROM work w
JOIN metadata.tenants t USING (tenant_id)
LEFT JOIN metadata.signal_binding_revisions b
  ON (b.tenant_id, b.binding_id, b.revision) = (w.tenant_id, w.binding_id, w.binding_revision)
LEFT JOIN LATERAL (
  SELECT r.revision, r.recorded_at_ms
  FROM metadata.signal_binding_revisions r
  WHERE r.tenant_id = w.tenant_id AND r.binding_id = :'binding_id'
  ORDER BY r.revision DESC LIMIT 1
) latest ON true
LEFT JOIN change h
  ON (h.tenant_id, h.message_id, h.protocol_package_id, h.protocol_package_version, h.output_index) =
     (w.tenant_id, w.message_id, w.protocol_package_id, w.protocol_package_version, w.output_index)
LEFT JOIN projection.tenant_heads head ON head.tenant_id = w.tenant_id
LEFT JOIN current_winner p ON p.tenant_id = w.tenant_id
JOIN pg_database dat ON dat.datname = current_database()
WHERE current_database() = 'fleetiq'
  AND dat.oid = :'database_oid'::oid
  AND NOT pg_is_in_recovery()
  AND EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  AND :'output_index'::bigint BETWEEN 0 AND 4294967295
  AND :'binding_revision'::numeric BETWEEN 1 AND 18446744073709551615
  AND :'binding_revision'::numeric = trunc(:'binding_revision'::numeric)
  AND :'property_version'::bigint > 0
  AND EXISTS (
    SELECT FROM ingestion.decoded_observations d
    WHERE (d.tenant_id, d.message_id, d.protocol_package_id, d.protocol_package_version, d.output_index) =
          (w.tenant_id, w.message_id, w.protocol_package_id, w.protocol_package_version, w.output_index)
  )
\gset
\if :{?receipt}
COMMIT;
\echo :receipt
\else
-- Empty results cannot be captured as a successful evidence sample.
DO $$ BEGIN RAISE EXCEPTION 'No matching installed semantic work sample'; END $$;
\endif
