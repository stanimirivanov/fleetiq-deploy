\set ON_ERROR_STOP on
\unset receipt
BEGIN READ ONLY;
SET LOCAL statement_timeout = '2s';
SET LOCAL lock_timeout = '1s';
SET LOCAL search_path = pg_catalog;

-- Identify one independently selected evaluation and alert rule revision.
-- Absence of evaluation/work is observable; absence of the expected rule is an error.
SELECT jsonb_build_object(
  'databaseOid', db.oid::bigint,
  'evaluation', encode(sha256(convert_to(
    jsonb_build_array(l.tenant_id, :'evaluation_id'::text)::text, 'UTF8')), 'hex'),
  'rule', encode(sha256(convert_to(
    jsonb_build_array(l.tenant_id, l.rule_id, l.revision)::text, 'UTF8')), 'hex'),
  'scheduledStatus', w.status,
  'scheduledGeneration', w.generation,
  'scheduledAttempts', w.attempts,
  'scheduledLeaseUntilMs', w.lease_until_ms,
  'evaluationOutcome', e.outcome,
  'evaluationKeySha', encode(e.key_digest, 'hex'),
  'evaluationWindowEndMs', (e.replay_key->>'end')::bigint,
  'alertDisposition', r.disposition,
  'receiptActivationGeneration', r.activation_generation,
  'liveFromMs', l.live_from_ms,
  'lifecyclePhase', l.phase,
  'lifecycleVersion', l.version::text,
  'transitionPhase', t.phase,
  'transitionVersion', t.version::text,
  'notificationIntent', i.transition_version IS NOT NULL,
  'sampledAtMs', floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint
) AS receipt
FROM analytics.alert_lifecycles l
JOIN pg_database db ON db.datname = current_database()
LEFT JOIN analytics.calculator_work w
  ON w.tenant_id = l.tenant_id AND w.evaluation_id = :'evaluation_id'
LEFT JOIN analytics.evaluations e
  ON e.tenant_id = l.tenant_id AND e.evaluation_id = :'evaluation_id'
LEFT JOIN analytics.alert_evaluation_receipts r
  ON (r.tenant_id, r.rule_id, r.revision, r.evaluation_id) =
     (l.tenant_id, l.rule_id, l.revision, :'evaluation_id')
LEFT JOIN analytics.alert_transitions t
  ON (t.tenant_id, t.rule_id, t.revision, t.evaluation_id) =
     (r.tenant_id, r.rule_id, r.revision, r.evaluation_id)
LEFT JOIN analytics.alert_notification_intents i
  ON (i.tenant_id, i.rule_id, i.revision, i.transition_version) =
     (t.tenant_id, t.rule_id, t.revision, t.version)
WHERE current_database() = 'fleetiq' AND db.oid = :'database_oid'::oid
  AND NOT pg_is_in_recovery()
  AND EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  AND (l.tenant_id, l.rule_id, l.revision) =
      (:'tenant_id', :'rule_id', :'rule_revision'::bigint)
  AND length(:'evaluation_id') BETWEEN 1 AND 128
\gset
COMMIT;
\echo :receipt
