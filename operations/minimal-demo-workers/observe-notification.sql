\set ON_ERROR_STOP on
\unset receipt
BEGIN READ ONLY;
SET LOCAL statement_timeout = '2s';
SET LOCAL lock_timeout = '1s';
SET LOCAL search_path = pg_catalog;

-- Bind delivery to a retained firing intent plus its canonical destination hash.
-- A stopped or not-yet-claimed incident has no destination state yet.
SELECT jsonb_build_object(
  'databaseOid', db.oid::bigint,
  'incident', encode(sha256(convert_to(
    jsonb_build_array(i.tenant_id, i.rule_id, i.revision, i.transition_version)::text, 'UTF8')), 'hex'),
  'destinationSha', :'destination_sha'::text,
  'firingVersion', i.transition_version::text,
  'targetVersion', d.target_version::text,
  'targetPhase', target.phase,
  'acceptedVersion', d.accepted_version::text,
  'generation', d.generation::text,
  'attempts', d.attempts,
  'leaseUntilMs', floor(extract(epoch FROM d.lease_until) * 1000)::bigint,
  'nextAttemptAtMs', floor(extract(epoch FROM d.next_attempt_at) * 1000)::bigint,
  'resolvedUntilMs', floor(extract(epoch FROM d.resolved_until) * 1000)::bigint,
  'lastFailure', d.last_failure,
  'sampledAtMs', floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint
) AS receipt
FROM analytics.alert_notification_intents i
JOIN analytics.alert_transitions firing
  ON (firing.tenant_id, firing.rule_id, firing.revision, firing.version) =
     (i.tenant_id, i.rule_id, i.revision, i.transition_version)
 AND firing.phase = 'firing'
JOIN pg_database db ON db.datname = current_database()
LEFT JOIN analytics.alert_notification_delivery d
  ON (d.tenant_id, d.rule_id, d.revision, d.firing_version) =
     (i.tenant_id, i.rule_id, i.revision, i.transition_version)
 AND d.destination = decode(:'destination_sha', 'hex')
LEFT JOIN analytics.alert_transitions target
  ON (target.tenant_id, target.rule_id, target.revision, target.version) =
     (d.tenant_id, d.rule_id, d.revision, d.target_version)
WHERE current_database() = 'fleetiq' AND db.oid = :'database_oid'::oid
  AND NOT pg_is_in_recovery()
  AND EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  AND :'destination_sha' ~ '^[0-9a-f]{64}$'
  AND (i.tenant_id, i.rule_id, i.revision, i.transition_version) =
      (:'tenant_id', :'rule_id', :'rule_revision'::bigint, :'firing_version'::bigint)
\gset
COMMIT;
\echo :receipt
