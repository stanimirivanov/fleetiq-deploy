# Minimal-demo semantic and current-projection workers

## TL;DR

Use the minimal-demo Helm worker stages and a separate verified-TLS database
login for each worker. The installed SQL observer and Conftest prove committed
attribution, retained work through interruption and a separate current winner.
Keep unresolved source evidence when commissioning changes.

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

Prepare an effective binding for the positive source and a later revision of
that binding. Prepare two other source outputs. Use an uncommissioned binding ID for the first
negative output. Give the other negative output two distinct eligible bindings
with overlapping applicability for the same source. Match property value kind
and unit. Use fresh fixtures per attempt. An approved database owner may
prepare an insert-only synthetic fixture modeled on the
[producer's fixture][fixture]. Preserve tenant, metadata and source lineage.

Run the observer from the reviewed checkout. Set `PGSERVICE` to the approved
observer connection with verified TLS and a private credential. Grant reads
on `metadata.tenants`, `metadata.signal_binding_revisions`,
`ingestion.decoded_observations`, `history.semantic_work`,
`history.asset_property_changes`, `projection.pending_changes`,
`projection.tenant_heads` and `projection.current_properties`. Supply the
independently reviewed binding and property scope even when testing a missing
binding. Run on the installed primary and store the receipts in a private
directory.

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

1. Keep projection stopped. On the disposable fixture the database owner may
   hold a transaction-bounded `SHARE` lock on `history.asset_property_changes`.
   The semantic worker can save the binding while this lock blocks the append.
   Capture `semantic-selected.json` with a live lease on the first pending
   selected claim. Stop the worker and record exit, Pod deletion and absence
   of role sessions, then save `semantic-stopped.json`. Release the lock at
   the end of the step or on failure.
2. Append the later binding revision after the original cutoff, before the
   replacement claim. Resume the same digest. Allow the 30-second original
   lease to expire. Save `history-completed.json` after the next claim appends
   one attributed change and enqueues its projection. Expect the original
   binding revision.
3. Fence and stop semantics. On the disposable fixture the database owner may
   hold a short transaction-bounded `SHARE` lock on `projection.current_properties`.
   Start projection and confirm its SQL turn is waiting for that lock. Stop
   projection, record exit, Pod deletion and session closure, and save
   `projection-stopped.json`. Expect the same pending change and checkpoint.
   Release the lock at the end of the step or on failure. Resume projection
   and save `projected.json` after the exact winner commits, its pending
   reference clears and the checkpoint advances.
4. Process the two negative source outputs and save `no-binding-before.json`
   and `ambiguous-before.json` at the terminal `no_binding` and `ambiguous`
   reasons. Append the missing binding after its first sample. With the same
   binding and target arguments observe a distinct, later source reaching both
   history and current. Save `newly-bound-projected.json`. Repeat the original
   source observations as `no-binding-after.json` and `ambiguous-after.json`.
   The original sources remain unresolved without attributed history or a
   current pointer to either source.

Run the existing pinned native policy checker.

~~~bash
target/tools/manifests/conftest test \
  --config-file harness/manifests/conftest.toml \
  --policy harness/manifests/minimal-demo-semantics.rego \
  --namespace fleetiq.minimal_demo.semantics --strict --combine --output json \
  "$PRIVATE/semantic-selected.json" "$PRIVATE/semantic-stopped.json" \
  "$PRIVATE/history-completed.json" "$PRIVATE/projection-stopped.json" \
  "$PRIVATE/projected.json" "$PRIVATE/no-binding-before.json" \
  "$PRIVATE/newly-bound-projected.json" "$PRIVATE/no-binding-after.json" \
  "$PRIVATE/ambiguous-before.json" "$PRIVATE/ambiguous-after.json"
~~~

Require exit 0 and six successful decisions. Keep before and after Pod and
TLS receipts, observed blocked turns and cleanup evidence alongside the SQL
samples. These observations distinguish worker availability, interruption and
data progress. Confirm removal of the fixture locks and temporary observer
access and preserve unrelated resources.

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
[history]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/property-history.md
[live]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/property-live-updates.md
[fixture]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/crates/postgres/tests/semantic_work.rs
