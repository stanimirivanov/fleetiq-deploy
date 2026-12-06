-- Shared psql include for the opt-in fixture transactions.
SET LOCAL statement_timeout = '8s';
SET LOCAL lock_timeout = '2s';
SET LOCAL search_path = pg_catalog;

SELECT set_config('fleetiq.recovery_target', :'recovery_target', true) AS target,
       set_config('fleetiq.recovery_database_oid', :'database_oid', true) AS database_oid,
       set_config('fleetiq.recovery_tenants',
         ARRAY['tenant-recovery-normal', 'tenant-recovery-lost-response']::text, true) AS tenants
\gset recovery_

DO $$ BEGIN
  IF current_setting('fleetiq.recovery_target') <> 'registered-disposable-recovery'
      OR current_database() <> 'fleetiq' OR pg_is_in_recovery()
      OR current_setting('server_version_num')::integer / 10000 <> 18
      OR session_user <> 'fleetiq_migrator' OR current_user <> session_user
      OR NOT EXISTS (
        SELECT FROM pg_database
        WHERE datname = current_database()
          AND oid = current_setting('fleetiq.recovery_database_oid')::oid
          AND datdba = session_user::regrole
      ) OR NOT EXISTS (SELECT FROM pg_stat_ssl WHERE pid = pg_backend_pid() AND ssl)
  THEN RAISE EXCEPTION 'Expected the reviewed disposable FleetIQ PostgreSQL 18 primary and migration owner over TLS'; END IF;

  IF EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database()
             AND usename = 'fleetiq_project_current')
  THEN RAISE EXCEPTION 'Stop the projection worker and verify its sessions are gone'; END IF;
END $$;
