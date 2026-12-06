# Seed the disposable rebuild-current rehearsal

Use this fixture only on the separately authorized disposable FleetIQ target.
Keep the rebuild Job gate closed. Use the approved qualification access to
verify the target handoff and record the registered cluster UID, CNPG primary
Service identity, observed `fleetiq` database OID and reviewed backend
publication. Retain the fixture SQL revision and hashes with that evidence.

1. Through authenticated FleetIQ tenant administration, provision exactly
   `tenant-recovery-normal` and `tenant-recovery-lost-response`. Use the tenant
   ID as its `provisioning_id` and the approved existing tenant administrator as
   `initial_administrator_actor_id`. Record each provisioning result. Seed
   before granting any reader access.
2. Through the existing deployment authority, stop the `fleetiq-project-current`
   Deployment and hold it stopped. Verify zero replicas and deletion of the
   old Pods. Fence competing reconciliation and keep unrelated writers out of
   these two synthetic tenants. Keep the approved `fleetiq-semantic-worker`
   running to interpret both inputs in each tenant.
3. Use the existing separately authorized disposable seed authority and its
   temporary `fleetiq_migrator` connection. The private libpq service selects
   `fleetiq` on the reviewed CNPG primary Service with `sslmode=verify-full`,
   the reviewed CA and a private password file. Set `DATABASE_OID` from the
   witnessed database identity and `SEED_SERVICE` to that private service
   name. Run from the reviewed checkout. The `recovery-target.sql` include
   must be next to both entry points.

   ```bash
   PGSERVICE="$SEED_SERVICE" PGCONNECT_TIMEOUT=5 psql -X -w -q \
     --set=recovery_target=registered-disposable-recovery --set=database_oid="$DATABASE_OID" \
     --file=operations/rebuild-current-observer/seed-recovery.sql
   ```

4. Allow the real semantic worker to finish, then check both inputs and their
   pending projection work before putting the installation under the writer
   fence. A failed check holds staging. The seed is a one-time transaction.

   ```bash
   PGSERVICE="$SEED_SERVICE" PGCONNECT_TIMEOUT=5 psql -X -w -q \
     --set=recovery_target=registered-disposable-recovery --set=database_oid="$DATABASE_OID" \
     --file=operations/rebuild-current-observer/verify-recovery-seed.sql
   ```

5. Through the ordinary authenticated actor and tenant access administration,
   grant the mapped, approved reader `telemetry.read` in its exact synthetic
   tenant. Withdraw temporary seed access. Verify the writer fence and obtain
   each case's protected exact GET before arming the Job watch.

For both tenants the property is `asset` / `electrical.voltage` / version `1`.
Expect generation `1`, revision `0`, processed count `0`, pending work and no
winner before the rebuild. The two immutable source observations are `old`
(111 volts at 1000 ms) and `new` (222 volts at 2000 ms). Expect generation `2`,
revision `1`, processed count `2`, no pending work and `new` as the winner after
rebuild. The SQL check qualifies fixture preparation. The protected GET under
the installed fence remains the baseline and final projection evidence.

[Existing disposable seed authority](../../docs/operations/minimal-demo-lifecycle-workers.md#controlled-inputs)
