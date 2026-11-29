# Minimal-demo TCP ingestion and replay

## TL;DR

Render the workers with the existing Helm chart and stage separate verified-TLS
database credentials. Observe the old Pod, process tree and database sessions
before replacing a worker. The published simulator proves wire acceptance.
PostgreSQL and Conftest prove replay recovery separately. See the
[semantic and projection runbook](minimal-demo-semantics.md) for those two roles.

## Inputs and ownership

Finish the [demo database installation](minimal-demo-data.md) and withdraw
migration and bootstrap authority. Retain the [network and provider
handoff](minimal-demo-network.md) for the exact target and namespace. Commission
the reviewed Teltonika identity-v1 package, device and registered identifier
through the approved product route. The private ClusterIP
`tcp-ingestion:55027` uses plain TCP. The registered identifier is a routing
claim. [Platform TCP contract][tcp] · [Route commissioning][commission]

Stage `fleetiq-ingest-tcp-route` in the apps namespace with the reviewed
tenant, channel, package ID and version. Set
`FLEETIQ_TCP_IDENTIFIER_AUTHORITY` only for explicit authority. The network
render owns the bind address. Change the route while ingestion is stopped and
record the configuration digest.

The credential operator supplies `workload-database-ca` and two namespace-local
Secrets. Match `fleetiq-db-ingest-tcp-url` to `fleetiq_ingest_tcp` and
`fleetiq-db-replay-worker-url` to `fleetiq_replay_worker`. Each URL uses the
CNPG read/write Service name on the certificate, `sslmode=verify-full` and
`sslrootcert=/etc/fleetiq/database/ca.crt`. Use the [credential contract][db-id]
for rotation and custody. Repeat the connection witness after rotation.

The deployment operator owns the credential-bearing controllers. The provider
owns substrate and placement. Stage the [reviewed backend digest][pin] on the
owned worker before starting either role. Both Pods are tokenless and use
`imagePullPolicy: Never`. The producer checks the migration ledger at startup.
The [resource ledger][ledger] and [producer limits][replay] cover the worker
and its decoder child.

## Render and reconcile

Run `pnpm verify manifests` from the clean reviewed checkout. Use
`operation=workers` for the active render. This preview selects all candidate worker and router controllers at zero.
See [the lifecycle worker runbook](minimal-demo-lifecycle-workers.md) for the
archive publication and maintenance renders.

```bash
target/tools/manifests/helm template fleetiq charts/fleetiq-minimal-demo-operations \
  --namespace "$APPS" --kube-version 1.35.0 --set-string operation=workers-maintenance \
  --set-file backend=environments/minimal-demo/backend.json
```

Review the render against the selected target and record its hash. Reconcile it
through the recorded deployment authority. Start only the intended role.
`kubectl rollout status` with a 120-second timeout confirms controller
availability. Record the running Pod UID, node, image ID and restart count.
The listener's wire result and replay's committed checkpoint prove progress.

Fence other writers and reconcilers before changing a role. Capture the exact
Pod and container ID, request zero replicas, then use
`kubectl wait --for=delete pod/<old-pod> --timeout=90s` on the approved target.
Confirm no role Pods or database sessions remain. On the owned worker,
`ctr --namespace k8s.io tasks ps <container-id>` gives the exact process tree.
Record the live child, exit 0, disappearance of the parent and child, and
removal of the original task. An unreachable node or incomplete drain blocks
replacement. Require a new Pod UID under the reviewed inputs and actual
progress after replacement.

## Worker database TLS witness

Use the approved read-only observer. Bind evidence to the retained primary's
database OID, the exact Pod IP and the expected login. Join
`pg_stat_activity` to `pg_stat_ssl` and require at least one TLS session per
role and TLS on every selected session. Check that the live Deployments
reference their distinct Secret keys. Retain only projected results.

On the disposable target, keep the canonical role stopped while exercising a
reviewed one-shot Pod from its template. Test the normal endpoint with an
unrelated CA, then the real CA with a Service alias outside the certificate
SANs. Confirm the alias selects the same primary and keep the same login and
`verify-full` mode. Each Pod must exit 1 with its role's database startup error
within 60 seconds. Remove the temporary inputs and repeat the positive witness.

## Maintenance writer inventory

| Writer or trigger | Maintenance action |
| --- | --- |
| Serving API | Block ingress and account for active requests before scaling to zero. |
| Ingestion and replay | Stop the simulator attempt, then ingestion. Use compatible replay to drain when required. Observe both exits. |
| Semantic and projection workers | Stop them and [inspect committed queue and checkpoint state](minimal-demo-semantics.md#installed-worker-witness). |
| Analytics and notification workers | Stop claims and delivery. Retain calculator work, alert transitions and outbox state. Reconcile uncertain delivery before resuming. |
| Alertmanager | Stop after the notification worker and account for in-flight webhook effects. Its cache is ephemeral. |
| Archive worker | Stop claims, reconcile pending and published attempts, and retain storage. |
| Simulator and administrative Jobs | Fence new launches. Account for active and uncertain attempts, including migration, bootstrap, rebuild, calculation, reclaim, summarize and expire. |

Reconcile actual controller and Pod inventory against the selected stage. Use the
[independent drain and CONNECT fence][db-fence] before granting migration authority.

## Installed interruption and compatibility probe

Use the authorized disposable target and a synthetic fixture. Fence unrelated
writers and retain scoped wire, TLS, Pod and database evidence.

1. Start ingestion with replay stopped. Run the [published simulator][simulator]
   from the admitted attempt with `run --config`, one record, one attempt and
   `connectionPolicy: single-batch`. Target the private TCP Service. Stage the
   config and identity as regular, mode-`0600` files owned by the simulator
   UID. The simulator rejects the symlinks in a direct Secret projection. A
   non-root init container using `install -m 0600` can stage the files in a
   memory-backed volume that the simulator mounts read-only. Require
   completion with `{"status":"acknowledged","recordCount":1}`. The database
   owner may hold a short, transaction-bounded PostgreSQL `SHARE` lock on
   `ingestion.decoded_observations` in this fixture. The login turn produces
   no observations. The lock holds AVL completion after the durable ACK.
   Release it at the end of the stop stage or on failure.
2. Identify the exact AVL turn through [ingestion diagnostics][diagnostics] or
   approved owner observation. Run the [read-only SQL observer][observer] with
   `psql -X -w -qAt` and the exact `database_oid`, `tenant_id` and `message_id`
   variables. Save `accepted.json` with the pending claim and
   `ingest-stopped.json` after observing termination.
3. After the ingestion lease expires, start compatible replay under the same
   bounded lock. Save `replay-claimed.json` and `replay-stopped.json` around the
   observed stop. Release the lock. Resume the same digest with ingestion
   stopped, and capture `completed.json` once the interrupted lease has
   expired and the decoded result and checkpoint have advanced together.
4. Capture `foreign-before.json` and `foreign-after.json` for an independently
   identified eligible turn with a different execution fingerprint. It must
   remain pending and unchanged. An insert-only synthetic case qualifies
   fingerprint isolation through the approved database owner. An alternate
   publication has its own retained input and receipt.

Supply the reviewed producer fingerprint as `executionSha` in
`expected.json`. The producer derives it from the execution policy tag and
`Cargo.lock` at the pinned revision. Evaluate the seven samples with the
existing pinned checker:

```bash
target/tools/manifests/conftest test \
  --config-file harness/manifests/conftest.toml \
  --policy harness/manifests/minimal-demo-replay.rego \
  --namespace fleetiq.minimal_demo.replay --strict --combine --output json \
  "$PRIVATE/expected.json" "$PRIVATE/accepted.json" "$PRIVATE/ingest-stopped.json" \
  "$PRIVATE/replay-claimed.json" "$PRIVATE/replay-stopped.json" \
  "$PRIVATE/completed.json" "$PRIVATE/foreign-before.json" "$PRIVATE/foreign-after.json"
```

Require exit 0 and five successful decisions. Keep the samples with the separate
wire, TLS, process and target receipts. Confirm cleanup.

## Recovery

Use the same compatible digest and retain accepted bytes, original pre-state,
artifacts and database. Review lease expiry before resuming. Replay emits no
historical ACK. For poisoned work use the [audited recovery operation][recovery].
Keep writers fenced across incompatible schema or execution changes until an
approved drain, forward change or restore is available.

[tcp]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/tcp-ingestion.md
[commission]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/protocol-route-commissioning.md
[db-id]: workload-database-identities.md#inputs-and-ownership
[pin]: ../../environments/minimal-demo/backend.json
[ledger]: https://github.com/stanimirivanov/fleetiq-deploy/issues/92#issuecomment-7071204249
[replay]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/protocol-replay.md
[db-fence]: workload-database-identities.md#operate-the-upgrade
[simulator]: https://github.com/stanimirivanov/fleetiq-simulator/blob/2cced46e7cbf518683531162543b0786010c77c6/README.md
[diagnostics]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/ingestion-diagnostics.md
[observer]: ../../operations/minimal-demo-workers/observe-replay.sql
[recovery]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/work-recovery.md
