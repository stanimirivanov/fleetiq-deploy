# Minimal-demo semantic and current-projection workers

## TL;DR

Use the minimal-demo Helm worker stages and a separate verified-TLS database
login for each worker. Use the SQL observer, Conftest and native Pod and exit
observations to verify committed attribution, retained work through interruption
and the current winner. Keep unresolved source evidence when commissioning changes.

## Package and start

Complete [database installation](minimal-demo-data.md), withdraw the migration
and bootstrap logins, and verify the [private network](minimal-demo-network.md).
Use the [worker render and maintenance procedure](minimal-demo-workers.md#render-and-reconcile).
The active stage starts one of each role. The maintenance stage selects zero of
each. Keep other writers fenced when starting or replacing one test role.

| Deployment and account | Backend command | Secret key reference | Database login |
| --- | --- | --- | --- |
| `fleetiq-semantic-worker` | `semantic-worker` | `fleetiq-db-semantic-worker-url` / `url` | `fleetiq_semantic_worker` |
| `fleetiq-project-current` | `project-current` | `fleetiq-db-project-current-url` / `url` | `fleetiq_project_current` |

Use the [scoped credential contract](workload-database-identities.md#inputs-and-ownership)
and [reviewed role policy][grants]. Verify both role connections under the
[existing TLS witness](minimal-demo-workers.md#worker-database-tls-witness).
Repeat it after rotating any connection inputs.

Both roles check the exact embedded migration inventory and open no network
listener. Each requests 50m CPU and 128Mi memory, with limits of one CPU and
256Mi memory. Measure these candidate allocations under the [approved ledger][ledger].
The semantic worker uses up to four DB connections and the projector uses up
to two. [Semantic worker][semantic] · [Current projector][projection]

## Binding, history, current and live reads

A binding revision pins the source device, endpoint and signal to the target
asset and exact property version. Recorded time controls the revisions known
at a cutoff. The effective interval controls physical applicability. Inspect
the exact selected revision with the [binding revision read][binding]. The
semantic worker commits its timestamp basis and knowledge cutoff at enqueue
and saves its binding selection before append. A later correction appends
metadata and can affect later interpretations. The previously selected
revision and terminal unresolved outcomes survive restarts.

An attributed change preserves its exact decoder output and binding lineage.
Use [history and provenance reads][history] with authorized tenant access.
The projector consumes committed changes and materializes the winner under
the [current precedence rules][projection]. Current state has separate
generation, revision, pending and freshness evidence. Use the protected current
property read for a snapshot and the [SSE contract][live] for live updates.
Current data freshness, connection liveness and device condition are distinct.

The explicit [rebuild procedure](minimal-demo-rebuild-current-pilot.md) rebuilds
a tenant projection from immutable history and advances its generation.
Under the reviewed maintenance fence, compare the winner's original provenance
before and after. Rebuild leaves the existing interpretations and unresolved
outcomes intact.

## Installed worker witness

Use an authorized disposable install and isolated synthetic tenants or exact
property scopes. Retain the selected artifact, deployment commit, target
incarnation, database OID, scoped grant check, Pod UIDs and input fingerprints.
Use a fresh positive source with one expected interpretation and one pending
projection item when starting the projector. Fence unrelated writers,
ingestion and backlogged sources while observing transitions. Identify the
exact decoded source through approved owner observation or the
[replay runbook](minimal-demo-workers.md#installed-interruption-and-compatibility-probe).

Prepare one effective binding for the positive output. Stage a later revision
for recording during the interruption. For the missing-binding fixture, plan one
binding ID, revision and target that have never been commissioned for that
source. Use a distinct accepted message for the later control with the same
tenant, admitted device, decoded endpoint and signal. Use a different source for
the ambiguity fixture. Before enqueueing it, record two distinct binding IDs
for its source with effective intervals that both include its event time. Match
the fixture property's value kind and unit. Use fresh fixtures per attempt. An
approved database owner may prepare an insert-only synthetic fixture modeled on
the [producer's fixture][fixture]. Preserve tenant, metadata and source lineage.

Run the observer from the reviewed checkout on the installed primary. Set
`PGSERVICE` to the approved operator observation identity with verified TLS and
a private credential. The observer needs schema usage and reads on
`metadata.tenants`, `metadata.signal_binding_revisions`,
`ingestion.decoded_observations`, `history.semantic_work`,
`history.asset_property_changes`, `projection.pending_changes`,
`projection.tenant_heads` and `projection.current_properties`. Grant column reads
on `ingestion.accepted_messages` for `tenant_id`, `message_id`,
`protocol_package_id`, `protocol_package_version`, `device_asset_id` and
`received_at_ms`. Use an observer with `pg_read_all_stats` access to see both
roles' wait states. Limit temporary observer access to the disposable attempt.

Pass the exact output key and the independently reviewed binding ID, revision,
target asset and property version for each fixture, including the missing
binding. Store the receipts in a private directory. The observer hashes the
immutable decoded source and the planned revision's source. It counts up to two
distinct binding IDs at the frozen cutoff using the highest revision recorded
by that cutoff for each ID. That revision must match the exact source and
include the event time in its inclusive-start, exclusive-end interval.
[Platform binding lookup][matching]

~~~bash
PGCONNECT_TIMEOUT=5 psql -X -w -qAt \
  --set=database_oid="$DATABASE_OID" --set=tenant_id="$TENANT" \
  --set=message_id="$MESSAGE" --set=package_id="$PACKAGE" \
  --set=package_version="$PACKAGE_VERSION" --set=output_index="$OUTPUT_INDEX" \
  --set=binding_id="$BINDING" --set=binding_revision="$BINDING_REVISION" \
  --set=asset_id="$ASSET" --set=property_id="$PROPERTY" \
  --set=property_version="$PROPERTY_VERSION" \
  --file=operations/minimal-demo-workers/observe-semantics.sql \
  > "$PRIVATE/$PHASE.json"
~~~

Require exit 0 and one JSON object per observation. Each call bounds statements
at two seconds and lock waits at one second. Use up to 120 seconds per
rollout, 90 seconds for Pod deletion and 60 seconds for progress after the
role or lease becomes eligible. Stop the phase on a missing observation at its
deadline.

For both interrupts, follow the native Pod and runtime checks in
[Render and reconcile](minimal-demo-workers.md#render-and-reconcile). Before
stopping the role, pair its blocked SQL sample with the live Pod UID, container
ID, image ID and restart count on the same target. Observe the exact container
through the switch to zero replicas and retain its exit code, the old Pod's
deletion and the absence of role Pods. Save the stopped SQL sample after exit
and session closure. On resume, record the replacement Pod UID and image ID
before saving the progress sample. Require a different UID, the same reviewed
digest and exit zero for the old container. Keep the operator timestamps and
UID evidence with the corresponding SQL phase files.

1. Keep projection stopped. On the disposable fixture the database owner may
   hold a transaction-bounded `SHARE` lock on `history.asset_property_changes`.
   Start the semantic role and capture `semantic-selected.json` while the
   first claim retains a live lease and one of its sessions has an ungranted
   `RowExclusiveLock` on that table. Stop semantics and save
   `semantic-stopped.json` after all its sessions close. Release the owner
   lock at the end of the step or on failure.
2. Record the later binding revision after the stopped sample. Resume the same
   digest and allow the 30-second original lease to expire. Save
   `history-completed.json` with semantics still connected and projection
   stopped after the next claim appends the original revision and enqueues
   one pending projection change.
3. Stop semantics and confirm session closure. The owner may hold a short
   transaction-bounded `SHARE` lock on `projection.current_properties`.
   Start projection. Save `projection-blocked.json` with the exact change
   pending, its checkpoint unchanged and one of the projector's sessions
   waiting for a `RowExclusiveLock` on that table. Stop projection and save
   `projection-stopped.json` with zero projector sessions and the same pending
   work and checkpoint. Release the owner lock at the end of the step or on
   failure. Resume projection and save `projected.json` with its role
   connected after the exact winner commits, its pending reference clears and
   the checkpoint advances.
4. Start both roles for the negative probes. Save `no-binding-before.json`
   and `ambiguous-before.json` at the terminal `no_binding` and `ambiguous`
   reasons. Commission the planned missing binding after its first sample.
   Set its effective interval to include the original event and the control
   event. Enqueue the distinct control after the binding's recorded time.
   Keep the same binding and target arguments and save
   `newly-bound-projected.json` once the control reaches history and current.
   Repeat the original observations as `no-binding-after.json` and
   `ambiguous-after.json`. Their frozen cutoffs still yield zero and at least
   two candidates, respectively, and neither source gains attributed history
   or a current pointer.

Run the existing pinned native policy checker.

~~~bash
target/tools/manifests/conftest test \
  --config-file harness/manifests/conftest.toml \
  --policy harness/manifests/minimal-demo-semantics.rego \
  --namespace fleetiq.minimal_demo.semantics --strict --combine --output json \
  "$PRIVATE/semantic-selected.json" "$PRIVATE/semantic-stopped.json" \
  "$PRIVATE/history-completed.json" "$PRIVATE/projection-blocked.json" \
  "$PRIVATE/projection-stopped.json" \
  "$PRIVATE/projected.json" "$PRIVATE/no-binding-before.json" \
  "$PRIVATE/newly-bound-projected.json" "$PRIVATE/no-binding-after.json" \
  "$PRIVATE/ambiguous-before.json" "$PRIVATE/ambiguous-after.json"
~~~

Require exit 0 and six successful decisions. Keep the independent Pod, exit,
TLS and cleanup evidence alongside the eleven SQL samples. Confirm removal of
the fixture locks and temporary observer access and preserve unrelated resources.

## Diagnose and recover

On failed startup, inspect the bounded role error and compare the live
controller, expected Secret reference, verified CA and migration inventory.
For semantic failures, inspect the original time basis, knowledge cutoff,
saved binding and closed reason. Observe the claim lease before compatible
recovery. Preserve an exhausted or unresolved item with its original status.
For projection failures, compare the exact pending reference, current winner
and head. Reuse the same compatible artifact and review the fence before a
rebuild. Retain failed samples and report incomplete verification.

[grants]: ../../operations/workload-database/base/sql/policy.sql
[ledger]: https://github.com/stanimirivanov/fleetiq-deploy/issues/92#issuecomment-7071204249
[semantic]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/semantic-worker.md
[projection]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/current-property-state.md
[binding]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/signal-binding-revision-query.md
[matching]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/crates/postgres/src/metadata/signal_binding_repository/queries.rs
[history]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/property-history.md
[live]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/property-live-updates.md
[fixture]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/crates/postgres/tests/semantic_work.rs
