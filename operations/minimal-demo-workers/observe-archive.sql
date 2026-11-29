\set ON_ERROR_STOP on
\unset receipt
BEGIN READ ONLY;
SET LOCAL statement_timeout = '2s';
SET LOCAL lock_timeout = '1s';
SET LOCAL search_path = pg_catalog;

-- Inspect one installed tenant/job. Emit IDs as digests and omit payload and location.
SELECT jsonb_build_object(
  'databaseOid', db.oid::bigint,
  'job', encode(sha256(convert_to(jsonb_build_array(j.tenant_id, j.job_id)::text, 'UTF8')), 'hex'),
  'generation', j.generation::text,
  'leaseUntilMs', floor(extract(epoch FROM j.lease_until) * 1000)::bigint,
  'reservation', CASE WHEN j.reservation_id IS NOT NULL THEN encode(sha256(convert_to(
    jsonb_build_array(j.tenant_id, j.reservation_id)::text, 'UTF8')), 'hex') END,
  'reservationBytes', r.reserved_bytes,
  'reservationExpiresAtMs', floor(extract(epoch FROM r.expires_at) * 1000)::bigint,
  'policyRevision', r.policy_revision::text,
  'memberCount', members.total,
  'memberSetSha', members.sha,
  'hotMemberCount', members.hot,
  'published', j.object_sha256 IS NOT NULL,
  'objectSha', encode(j.object_sha256, 'hex'),
  'objectBytes', j.object_bytes,
  'reclamationReceipt', EXISTS (
    SELECT FROM history.retention_receipts v
    WHERE v.tenant_id = j.tenant_id AND v.manifest_id = j.job_id
  ),
  'sampledAtMs', floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint
) AS receipt
FROM history.archive_jobs j
JOIN pg_database db ON db.datname = current_database()
LEFT JOIN history.work_reservations r USING (tenant_id, reservation_id)
CROSS JOIN LATERAL (
  SELECT count(*) AS total,
    count(*) FILTER (WHERE h.event_at_ms IS NOT NULL AND h.resolution_effective_at_ms IS NOT NULL
        AND h.resolution_known_at_ms IS NOT NULL) AS hot,
    encode(sha256(convert_to(string_agg(
      jsonb_build_array(m.message_id, m.protocol_package_id, m.protocol_package_version,
        m.output_index, m.binding_id, m.binding_revision, m.event_time_basis)::text,
      E'\n' ORDER BY m.message_id COLLATE "C", m.protocol_package_id COLLATE "C",
        m.protocol_package_version COLLATE "C", m.output_index, m.binding_id COLLATE "C",
        m.binding_revision, m.event_time_basis COLLATE "C"), 'UTF8')), 'hex') AS sha
  FROM history.archive_members m
  JOIN history.asset_property_changes h
    USING (tenant_id, message_id, protocol_package_id, protocol_package_version, output_index,
           binding_id, binding_revision, event_time_basis)
  WHERE m.tenant_id = j.tenant_id AND m.job_id = j.job_id
) members
WHERE current_database() = 'fleetiq' AND db.oid = :'database_oid'::oid
  AND NOT pg_is_in_recovery()
  AND EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  AND (j.tenant_id, j.job_id) = (:'tenant_id', :'job_id'::bigint)
\gset
COMMIT;
\echo :receipt
