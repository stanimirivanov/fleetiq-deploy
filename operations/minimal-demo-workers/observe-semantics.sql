\set ON_ERROR_STOP on
\unset receipt
BEGIN READ ONLY;
SET LOCAL statement_timeout = '2s';
SET LOCAL lock_timeout = '1s';
SET LOCAL search_path = pg_catalog;

-- Bind each sample to the installed primary, one decoded output, and an
-- independently commissioned expected binding and property version.
WITH work AS (
  SELECT w.*, a.device_asset_id, d.endpoint_id, d.signal_id,
    CASE w.event_time_basis WHEN 'device_recorded' THEN d.device_recorded_at_ms
         WHEN 'received_at' THEN a.received_at_ms END AS event_at_ms
  FROM history.semantic_work w
  JOIN ingestion.decoded_observations d
    USING (tenant_id, message_id, protocol_package_id, protocol_package_version, output_index)
  JOIN ingestion.accepted_messages a
    USING (tenant_id, message_id, protocol_package_id, protocol_package_version)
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
    AND h.resolution_effective_at_ms = w.event_at_ms
    AND h.event_at_ms = w.event_at_ms
), current_winner AS (
  SELECT p.*
  FROM projection.current_properties p
  WHERE (p.tenant_id, p.asset_id, p.property_id, p.property_version) =
        (:'tenant_id', :'asset_id', :'property_id', :'property_version'::bigint)
), role_activity AS (
  SELECT a.usename, a.state = 'active' AND a.wait_event_type = 'Lock'
    AND a.wait_event = 'relation' AND EXISTS (
      SELECT FROM pg_locks l
      WHERE l.pid = a.pid AND l.database = a.datid AND l.locktype = 'relation'
        AND l.mode = 'RowExclusiveLock' AND NOT l.granted
        AND l.relation = CASE a.usename
          WHEN 'fleetiq_semantic_worker' THEN 'history.asset_property_changes'::regclass
          WHEN 'fleetiq_project_current' THEN 'projection.current_properties'::regclass
        END
    ) AS waiting
  FROM pg_stat_activity a
  WHERE a.datid = :'database_oid'::oid AND a.backend_type = 'client backend'
    AND a.usename IN ('fleetiq_semantic_worker', 'fleetiq_project_current')
), role_counts AS (
  SELECT count(*) FILTER (WHERE usename = 'fleetiq_semantic_worker') AS semantic_sessions,
         count(*) FILTER (WHERE usename = 'fleetiq_semantic_worker' AND waiting) AS semantic_waiters,
         count(*) FILTER (WHERE usename = 'fleetiq_project_current') AS projection_sessions,
         count(*) FILTER (WHERE usename = 'fleetiq_project_current' AND waiting) AS projection_waiters
  FROM role_activity
)
SELECT jsonb_build_object(
  'databaseOid', dat.oid::bigint,
  'semanticSessions', roles.semantic_sessions,
  'semanticLockWaiters', roles.semantic_waiters,
  'projectionSessions', roles.projection_sessions,
  'projectionLockWaiters', roles.projection_waiters,
  'source', encode(sha256(convert_to(jsonb_build_array(w.tenant_id, w.message_id,
      w.protocol_package_id, w.protocol_package_version, w.output_index)::text, 'UTF8')), 'hex'),
  'expectation', encode(sha256(convert_to(jsonb_build_array(w.tenant_id, :'binding_id'::text,
      :'binding_revision'::numeric, :'asset_id'::text, :'property_id'::text,
      :'property_version'::bigint)::text, 'UTF8')), 'hex'),
  'sourceSignal', encode(sha256(convert_to(jsonb_build_array(w.tenant_id, w.device_asset_id,
      w.endpoint_id, w.signal_id)::text, 'UTF8')), 'hex'),
  'expectedBindingSourceSignal', CASE WHEN expected.binding_id IS NOT NULL THEN
    encode(sha256(convert_to(jsonb_build_array(expected.tenant_id, expected.source_device_asset_id,
      expected.source_endpoint_id, expected.source_signal_id)::text, 'UTF8')), 'hex') END,
  'expectedBindingEffective', COALESCE(expected.effective_start_ms <= w.event_at_ms
      AND (expected.effective_end_ms IS NULL OR w.event_at_ms < expected.effective_end_ms), false),
  'bindingCandidateCount', candidates.binding_count,
  'tenantActive', t.is_active,
  'policyVersion', w.policy_version,
  'eventTimeBasis', w.event_time_basis,
  'knownAtMs', w.known_at_ms,
  'semanticStatus', w.status,
  'semanticReason', w.reason,
  'semanticGeneration', w.generation,
  'semanticLeaseUntilMs', w.lease_until_ms,
  'bindingRevision', w.binding_revision::text,
  'selected', COALESCE((w.binding_id, w.binding_revision) =
      (expected.binding_id, expected.revision), false),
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
LEFT JOIN metadata.signal_binding_revisions expected
  ON (expected.tenant_id, expected.binding_id, expected.revision, expected.target_asset_id,
      expected.target_property_id, expected.target_property_version) =
     (w.tenant_id, :'binding_id', :'binding_revision'::numeric, :'asset_id',
      :'property_id', :'property_version'::bigint)
CROSS JOIN LATERAL (
  -- Each binding contributes only its highest revision known at the original cutoff.
  -- A higher revision known at that cutoff supersedes even an out-of-scope source or interval.
  SELECT count(*) AS binding_count FROM (
    SELECT r.binding_id
    FROM metadata.signal_binding_revisions r
    WHERE (r.tenant_id, r.source_device_asset_id, r.source_endpoint_id, r.source_signal_id) =
          (w.tenant_id, w.device_asset_id, w.endpoint_id, w.signal_id)
      AND r.recorded_at_ms <= w.known_at_ms
      AND r.effective_start_ms <= w.event_at_ms
      AND (r.effective_end_ms IS NULL OR w.event_at_ms < r.effective_end_ms)
      AND NOT EXISTS (
        SELECT FROM metadata.signal_binding_revisions newer
        WHERE (newer.tenant_id, newer.binding_id) = (r.tenant_id, r.binding_id)
          AND newer.recorded_at_ms <= w.known_at_ms AND newer.revision > r.revision
      )
    LIMIT 2
  ) eligible
) candidates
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
CROSS JOIN role_counts roles
WHERE current_database() = 'fleetiq'
  AND dat.oid = :'database_oid'::oid
  AND NOT pg_is_in_recovery()
  AND pg_has_role(current_user, 'pg_read_all_stats', 'USAGE')
  AND EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  AND :'output_index'::bigint BETWEEN 0 AND 4294967295
  AND :'binding_revision'::numeric BETWEEN 1 AND 18446744073709551615
  AND :'binding_revision'::numeric = trunc(:'binding_revision'::numeric)
  AND :'property_version'::bigint > 0
  AND w.event_at_ms IS NOT NULL
\gset
\if :{?receipt}
COMMIT;
\echo :receipt
\else
-- Empty results cannot be captured as a successful evidence sample.
DO $$ BEGIN RAISE EXCEPTION 'No matching installed semantic work sample'; END $$;
\endif
