# Minimal-demo analytics, alert delivery and archive workers

## TL;DR

Start analytics, notification and Alertmanager with the normal candidate workers.
Start archive publication explicitly for one tenant. Observe termination before
replacing any worker or switching phases. Use the read-only PostgreSQL receipts
and a controlled private peer to qualify progress. Installed receiver and
retained-store acceptance have separate gates.

## Candidate inputs

Finish the [scoped database installation](minimal-demo-data.md), withdraw
installation authority and apply the [minimal-demo network](minimal-demo-network.md)
for the selected target. Stage the [reviewed backend][pin] and the Alertmanager
digest in the [artifact lock][lock] on the owned worker. Each Deployment runs one
restricted container with no Kubernetes API token. The FleetIQ commands invoke
the pinned server binary directly and check the exact migration ledger at startup.

| Process | Namespace-local dependencies |
| --- | --- |
| **fleetiq-server analytics-worker** | Secret **fleetiq-db-analytics-worker-url**, key **url**, login **fleetiq_analytics_worker** |
| **fleetiq-server notification-worker** | Secret **fleetiq-db-notification-worker-url**, key **url**, login **fleetiq_notification_worker**. The chart sets **FLEETIQ_ALERTMANAGER_URL** to **http://fleetiq-alertmanager:9093/api/v2/alerts**. |
| Alertmanager | Secret **fleetiq-alertmanager**, key **alertmanager.yml**. ConfigMap **fleetiq-alertmanager-receiver-ca**, key **ca.crt**. |
| **fleetiq-server archive-worker** | Secret **fleetiq-db-archive-worker-url**, key **url**, login **fleetiq_archive_worker**. The storage inputs below are required only when the archive Pod starts. |

Use the [database trust and rotation contract][db-id] for every URL and
**workload-database-ca** mount. Verify each login with the
[installed database TLS witness](minimal-demo-workers.md#worker-database-tls-witness).

The configuration operator supplies the private Alertmanager file. Select the
private HTTPS receiver on Service port 443 with certificate hostname
verification, **tls_config.ca_file** set to **/etc/alertmanager/receiver/ca.crt**,
**follow_redirects** disabled, and **send_resolved** enabled. Group by tenant, rule
revision and firing episode for the controlled case. Bound the grouping delays
and record them in the test inputs. The router listens on its private ClusterIP
on port 9093, with clustering disabled and a bounded ephemeral disk cache.
Replacing it can discard cache and lead to duplicate effects. Durable intent
and destination state remain in PostgreSQL. [Router configuration][router-config]
· [Outbox contract][delivery]

The archive operator supplies ConfigMap **fleetiq-archive-worker** with keys
**FLEETIQ_ARCHIVE_TENANT_ID**, **FLEETIQ_ARCHIVE_ENDPOINT**,
**FLEETIQ_ARCHIVE_BUCKET** and **FLEETIQ_ARCHIVE_REGION**. Supply
**FLEETIQ_ARCHIVE_ACCESS_KEY** and **FLEETIQ_ARCHIVE_SECRET_KEY** in Secret
**fleetiq-archive-worker**. Use a pre-provisioned bucket with the scoped rights
to read and conditionally create that tenant's immutable objects. The configured
endpoint is an origin-only HTTPS URL and must resolve to the admitted private
peer. The pinned Rustls transport uses compiled WebPKI roots. The certificate
must chain to those roots for verified publication on the cross-Pod path. A
privately rooted peer can exercise the rejected-TLS and durable retry path.
[Archive inputs][archive] · [Transport][transport] · [TLS build flags][tls]

## Select and observe a phase

Render for the approved target. Review the output, record its digest and
reconcile through the delegated authority.

~~~bash
target/tools/manifests/helm template fleetiq charts/fleetiq-minimal-demo-operations \
  --namespace "$APPS" --kube-version 1.35.0 --set-string "operation=$PHASE" \
  --set-file backend=environments/minimal-demo/backend.json
~~~

| Value of PHASE | Normal workers and router | Archive worker |
| --- | --- | --- |
| **workers** | One each | Zero |
| **workers-archive-publication** | One each | One |
| **workers-archive-maintenance** | One each | Zero |
| **workers-maintenance** | Zero | Zero |

The normal worker render leaves a stopped archive controller. Before archive
publication, fence simulator and administrative launches and observe any old
attempts terminate. Before archive maintenance, observe archive stop with the
simulator still fenced. Keep the serving API and normal pipeline resident in
both archive phases. Follow the full
[maintenance writer inventory](minimal-demo-workers.md#maintenance-writer-inventory)
for installation maintenance. A phase render does not fence external Job
launchers, prove drain or qualify the [resource ledger][ledger].

Fence any competing reconciler, capture the exact old Pod/container, scale the
role to zero and observe Pod deletion, process exit and scoped database session
closure before starting its replacement. Use the
[worker stop procedure](minimal-demo-workers.md#render-and-reconcile) with
the 60-second configured grace and a 90-second deletion wait. Allow 120 seconds
for rollout availability. Alertmanager readiness and health probes cover the
router process. FleetIQ worker progress comes from committed state. If the
deadline is exceeded, preserve the evidence and hold the phase or replacement.

## Installed alert chapter

Use the approved disposable target and a fresh, migrated database. Record the
target UID, source and artifact identities, and fixture digests. Withdraw the
disposable seed authority after preparing the fixture. Start Alertmanager and
analytics with notification stopped to observe each boundary.

### Controlled inputs

Load the [producer's pinned topology][topology] in one transaction with the
disposable seed authority using `psql -X -w -1 -v ON_ERROR_STOP=1 -f "$TOPOLOGY"`.
This provides `tenant-a`, actor `operator-a`,
`asset-a`, voltage input and two retained history changes. Add a decimal
`mean.voltage` version 1 property with canonical unit `volt`, and a `result`
asset of type `calculated` version 1 containing exactly that property. Grant
`operator-a` the fixture's audited `analytics.manage` and `alerts.manage`
actions. Use `fleetiq-server register-calculator` with a private
`FLEETIQ_CALCULATOR_DEFINITION_FILE` for calculator `mean` version `1`, implementation
`window-mean-v1`, input `electrical.voltage` version 1 and output
`mean.voltage` version 1. [Registration][register]

Use one database-clock millisecond value `T` for the firing sample and its
window. The fixture reuses the topology's message, decoded observation and
history inserts with these exact input changes.

| Input | Value |
| --- | --- |
| Accepted message | `worker-sample`, gateway `gateway-1`, protocol `vendor.protocol` version `1`, received at `T - 1000`, synthetic bytes |
| Decoded result | One observation at index `0`, endpoint `can-primary`, signal `bus.voltage`, device time `T - 1000`, integer `51` volt, quality `good` |
| History member | `worker-sample`, index `0`, `binding-1` revision 1, basis `device_recorded`, event/effective time `T - 1000`, known at `T` |
| Alert rule | `high` revision 1, kind `numeric-threshold-v1`, calculator `mean` version `1`, scope `asset-a`, target `result`, output `mean.voltage` version 1 at index 0, comparison `gt`, threshold `"50"` volt, `hold_ms: 0`, `resolution: resolve_on_false`, `resolve_after_ms: 0` |
| Calculator configuration | `role-check` revision 1, same calculator, scope and target, `first_start: T + 2000 - 3600000`, `window_ms: 3600000`, `lateness_ms: 0`, `minimum_samples: 1` |

Activate the rule at generation 0 before selecting the calculator revision at
generation 0. Choose `T` so the first window ends after rule activation and
the next window is an hour away. Record the exact window start as `WINDOW_START`
and retain both activation receipts. Use a distinct evaluation ID
`historical-control` and configuration ID `historical` for the same sample.
Run `fleetiq-server calculate-once` with a private
`FLEETIQ_CALCULATOR_REQUEST_FILE`. Its window can match the scheduled window, with
finalize at window end and known/evaluated times at or after finalize. Keep the
original private request file. The separate evaluation must remain historical
even when its output is 51 volt. [Activation][schedule] · [Rule inputs][rules]
· [One-shot inputs][once]

In the support namespace, use a private ClusterIP Service named
`fleetiq-receiver` and Pod label `app.kubernetes.io/name: fleetiq-receiver`.
Map Service HTTPS 443 to Pod TCP 8443. Reuse the [synthetic receiver][receiver-fixture]
with the pinned Node image and set the expected rule in a private fixture copy
to `high` (tenant `tenant-a`, revision `1`). Terminate HTTPS in the same Pod
using the pinned Caddy image and a Pod-local route from `/alerts` on 8443 to
`127.0.0.1:9094`. Use an explicitly mounted disposable leaf certificate and
key and disable automatic HTTP redirects. Give the leaf a SAN for the exact
Service DNS name, provide its public CA to Alertmanager, and set the webhook
URL to `https://${RECEIVER_HOST}/alerts` with the settings above. Use the
grouping and retry timings in the [router fixture][router-fixture]. Read the
receiver's `/state` on 9094 from inside its own Pod. Keep fixture copies, leaf
keys and the CA signing key outside Git. [Image pins][lock]

### Observe each boundary

1. Observe the distinct historical evaluation. Require a historical
   disposition, absent scheduled work, no transition and no intent. For the
   scheduled sample require completed work, terminal evaluation evidence,
   an applied receipt and a firing transition. A zero hold can fire directly.
   [Lifecycle timing][alerts]
2. Stop analytics during pending bounded work and record the exact work before
   termination and after replacement. Compare the retained evaluation identity
   and advancing generation or completion. With a single due fixture window,
   allow 60 seconds after its configured window finalization and current lease
   expiry. Confirm a new Pod UID and require observed in-flight work if claiming
   interrupted-work recovery. [Analytics deadlines][schedule]
3. Start notification, observe the exact incident reach router acceptance, stop
   the worker, and require progress for the same incident after replacement.
   For the controlled failure branch, keep the router unavailable long enough to
   capture a lease or retry state, then restore the same endpoint. Observe the
   old worker exit before replacement. For one incident, allow up to 120 seconds
   after peer and worker readiness for the current target and retry schedule.
   Capture a failure if attempts exhaust. Independently record the controlled
   receiver's matching verified-HTTPS request and response status. HTTP
   acceptance by Alertmanager and the receiver receipt are separate observations.
   [Delivery deadlines and retries][delivery]
4. Restart Alertmanager independently with the worker stopped. Verify the old
   process exit, start the router, and capture new Pod UID, readiness and private
   routing. Resume notification and verify the same incident converges while the
   durable outbox is retained. A receiver can observe duplicates. Stop old
   notification workers before destination changes. A change to the producer's
   endpoint identity can replay retained incidents.
5. Wait for firing acceptance and the independent receiver firing receipt
   before activating a false window. After router replacement, verify the
   firing is present in the replacement cache first. For a separate
   resolution check, use a fresh `resolve-control` configuration revision 1,
   with the same calculator, zero lateness and one required sample. Choose a
   20-second window starting after the firing window ends. Add a new message
   `worker-false-sample` using the same topology, with a 49 volt observation
   and a known-at time before the new window ends. Retain that window's
   exact start. Verify the same firing incident advances to a
   distinct resolved version and the receiver independently records resolution.
   Acknowledgement is a separate authenticated action. The disposable
   receiver gate covers controlled firing and resolution. The walkthrough,
   acknowledgement and retained receiver proof are tracked in [#107][receiver].

Use the approved observer environment with a private **PGSERVICE** configuration
requiring **sslmode=verify-full**. The scheduled lookup needs observer
`SELECT` on `analytics.calculator_configuration_revisions`,
`analytics.calculator_work` and `analytics.alert_transitions`. In a
bounded read-only psql session on the selected primary, set
`tenant_id=tenant-a`, `configuration_id=role-check`,
`window_start_ms` from the fixture, `rule_id=high` and `phase=firing`.
Use the same lookup for `resolve-control` with its own start and
`phase=resolved`. Expect one row after the work is queued. The version is
empty until its transition is retained. Use the ID from the one-shot request
for the historical control and keep the raw lookup results private.

~~~sql
SELECT w.evaluation_id, t.version
FROM analytics.calculator_configuration_revisions AS c
JOIN analytics.calculator_work AS w USING (tenant_id, schedule_id)
LEFT JOIN analytics.alert_transitions AS t
  ON (t.tenant_id, t.evaluation_id) = (w.tenant_id, w.evaluation_id)
 AND (t.rule_id, t.revision, t.phase) = (:'rule_id', 1, :'phase')
WHERE (c.tenant_id, c.configuration_id, c.revision) =
      (:'tenant_id', :'configuration_id', 1)
  AND w.start_ms = :'window_start_ms'::bigint;
~~~

Set `EVALUATION` from that row and `FIRING` from the firing transition
version. Compute `DESTINATION_SHA` from the exact endpoint
`http://fleetiq-alertmanager:9093/api/v2/alerts` without a trailing newline.
The receipt queries require the expected primary and anchor row and emit
only selected evidence.

~~~bash
psql -X -w -qAt -f operations/minimal-demo-workers/observe-analytics.sql \
  -v database_oid="$DATABASE_OID" -v tenant_id="$TENANT" -v rule_id="$RULE" \
  -v rule_revision="$REVISION" -v evaluation_id="$EVALUATION"
psql -X -w -qAt -f operations/minimal-demo-workers/observe-notification.sql \
  -v database_oid="$DATABASE_OID" -v tenant_id="$TENANT" -v rule_id="$RULE" \
  -v rule_revision="$REVISION" -v firing_version="$FIRING" -v destination_sha="$DESTINATION_SHA"
~~~

## Installed Operations chapter

Use `tenant-a` and its three retained history members from the topology and
the firing sample. Run this check before inserting a false-window sample, or
use a fresh copy of the fixture. Seed lifecycle policy revision 1 attributed to
`operator-a` with `hot_days=7`, `archive_days=30`, `max_jobs=1` and
`max_bytes=2097152` in `history.lifecycle_policies`. Select an empty queue.

In the support namespace stage ClusterIP Service `fleetiq-object-store`,
Pod label `app.kubernetes.io/name: fleetiq-object-store` and HTTPS 443 to Pod
TCP 9000. Use a dedicated TLS listener with a leaf for the exact Service DNS
name and a disposable private CA. Point the archive endpoint at that HTTPS
origin and supply synthetic credentials through the scoped Secret. Record on
the witness the exact Service SNI and the client's unknown-CA alert, with no
application request or bucket mutation. Require a frozen selection, continued
hot payloads, and no committed manifest or reclamation receipt. Publication
and trusted object readback remain separate in [#108][store].

Activate archive publication and use the following read-only lookup on the same
primary. Exactly one result identifies `JOB`.

~~~sql
SELECT job_id
FROM history.archive_members
WHERE tenant_id = :'tenant_id'
GROUP BY job_id
HAVING count(*) = 3 AND bool_and(
  (protocol_package_id, protocol_package_version, output_index, binding_id, binding_revision)
    = ('vendor.protocol', '1', 0, 'binding-1', 1)
  AND (message_id, event_time_basis) IN (
    ('message-1', 'device_recorded'), ('message-1', 'received_at'),
    ('worker-sample', 'device_recorded')
  )
);
~~~

Capture the receipt during the turn, on stop and after restart. An interrupted
turn leaves a frozen selection and reservation under the producer's lease.
Allow up to 60 seconds after the 30-second lease expires for one eligible retry.
Require the same job and member set digest with advanced generation and all
three members still hot. A failed turn can release its work reservation.

~~~bash
psql -X -w -qAt -f operations/minimal-demo-workers/observe-archive.sql \
  -v database_oid="$DATABASE_OID" -v tenant_id="$TENANT" -v job_id="$JOB"
~~~

Keep publication work and storage retained when switching to archive maintenance.
Inspect pending claims and outcome receipts before retrying. Reclamation requires
a separate reviewed **fleetiq-server reclaim-once** operation, explicit approval,
the original tenant, manifest and policy revision and naturally eligible age.
Use the producer's command inputs and interpret its committed outcome. A zero
exit can report a protected or disabled operation. Restore and export have their
own gates. [Reclamation command][reclaim] · [Store implementation][store]

On failure, record the exact phase, Pod UID, image ID, exit/restart evidence,
TLS witness and known work state. Inspect scoped database grants, immutable ledger
identity, provider DNS/certificate and read-only mounted configuration without
exporting contents. Retain sanitized outcomes and configuration hashes, with
private detail outside Git. Keep affected roles fenced on incompatibility or
uncertain delivery. Restore progress with compatible reviewed artifacts and
original operation inputs.

[pin]: ../../environments/minimal-demo/backend.json
[lock]: ../../local/artifacts.lock.json
[db-id]: workload-database-identities.md#inputs-and-ownership
[ledger]: https://github.com/stanimirivanov/fleetiq-deploy/issues/92#issuecomment-7071204249
[topology]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/crates/postgres/tests/property_history/topology.sql
[register]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/calculator-registration.md
[once]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/calculator-once.md
[schedule]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/analytics-worker.md
[rules]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/alert-rule-configuration.md
[alerts]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/alert-lifecycle.md
[delivery]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/alert-notifications.md
[archive]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/adr/0153-expose-executable-archive-worker.md
[transport]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/crates/archive/src/objects/transport.rs
[tls]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/Cargo.toml
[reclaim]: https://github.com/stanimirivanov/fleetiq-platform/blob/c2135d3f77ef1150efbc7beeee8d160271822da7/docs/operations/hot-retention.md
[receiver]: https://github.com/stanimirivanov/fleetiq-deploy/issues/107
[receiver-fixture]: ../../local/qualification/product/analytics-receiver.mjs
[router-fixture]: ../../local/analytics/alertmanager.fixture.yml
[store]: https://github.com/stanimirivanov/fleetiq-deploy/issues/108
[router-config]: https://prometheus.io/docs/alerting/latest/configuration/
