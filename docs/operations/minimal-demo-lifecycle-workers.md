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

Use the authorized disposable target, synthetic identities and a controlled
receiver with independently observed requests. Choose a fixture with bounded
backlog and eligible scheduled windows on both sides of the alert threshold.
Record source and artifact identities, target UID and fixture digests. Start
Alertmanager and analytics with notification stopped to observe each boundary.

1. Register the reviewed calculator with **fleetiq-server register-calculator**
   and a private **FLEETIQ_CALCULATOR_DEFINITION_FILE** in a separately
   authorized operation. Use the existing APIs to select the calculator
   configuration and alert rule revisions. Record the activation receipts.
   [Registration][register] · [Calculator activation][schedule] · [Rule activation][rules]
2. Use **fleetiq-server calculate-once** with the private
   **FLEETIQ_CALCULATOR_REQUEST_FILE** for a matching, distinct historical
   evaluation. Retain its exact inputs. Require a historical disposition, no
   scheduled work, no transition and no intent. For the scheduled sample require
   completed work, terminal evaluation evidence, an applied receipt, and the
   expected pending/firing transitions. A zero hold can fire directly. Qualify
   explicit resolution from later false scheduled evidence separately from
   acknowledgement and missing evidence. [One-shot inputs][once] · [Lifecycle timing][alerts]
3. Stop analytics during pending bounded work and record the exact work before
   termination and after replacement. Compare the retained evaluation identity
   and advancing generation or completion. With a single due fixture window,
   allow 60 seconds after its configured window finalization and current lease
   expiry. Confirm a new Pod UID and require observed in-flight work if claiming
   interrupted-work recovery. [Analytics deadlines][schedule]
4. Start notification, observe the exact incident reach router acceptance, stop
   the worker, and require progress for the same incident after replacement.
   For the controlled failure branch, keep the router unavailable long enough to
   capture a lease or retry state, then restore the same endpoint. Observe the
   old worker exit before replacement. For one incident, allow up to 120 seconds
   after peer and worker readiness for the current target and retry schedule.
   Capture a failure if attempts exhaust. Independently record the controlled
   receiver's matching verified-HTTPS request and response status. HTTP
   acceptance by Alertmanager and the receiver receipt are separate observations.
   [Delivery deadlines and retries][delivery]
5. Restart Alertmanager independently with the worker stopped. Verify the old
   process exit, start the router, and capture new Pod UID, readiness and private
   routing. Resume notification and verify the same incident converges while the
   durable outbox is retained. A receiver can observe duplicates. Stop old
   notification workers before destination changes. A change to the producer's
   endpoint identity can replay retained incidents.

Use the approved observer environment with a private **PGSERVICE** configuration
requiring **sslmode=verify-full**. Resolve exact evaluation IDs from the admitted
request or independently observed scheduled window and the firing version from
its retained transition. Compute the notification destination SHA-256 from the
exact chart endpoint bytes without a trailing newline. The queries fail if the
expected primary or anchor row is missing and emit only selected evidence.

~~~bash
psql -X -w -qAt -f operations/minimal-demo-workers/observe-analytics.sql \
  -v database_oid="$DATABASE_OID" -v tenant_id="$TENANT" -v rule_id="$RULE" \
  -v rule_revision="$REVISION" -v evaluation_id="$EVALUATION"
psql -X -w -qAt -f operations/minimal-demo-workers/observe-notification.sql \
  -v database_oid="$DATABASE_OID" -v tenant_id="$TENANT" -v rule_id="$RULE" \
  -v rule_revision="$REVISION" -v firing_version="$FIRING" -v destination_sha="$DESTINATION_SHA"
~~~

The controlled fixture supports role-level inspection. The installed receiver
and walkthrough chapter require the reviewed supporting service. [Receiver implementation][receiver]

## Installed Operations chapter

Use one synthetic tenant with an active archive policy, available work budget and
known hot history. Stage a controlled private peer and record whether its
certificate can support publication or only TLS rejection. Activate archive
publication and identify the job from the retained tenant's work and selected
fixture members. Capture the receipt during the bounded turn, on stop and after
restart. An interrupted turn leaves a frozen selection and reservation under the
producer's lease. Allow up to 60 seconds after the 30-second lease expires for one
eligible retry against the controlled peer. Require the same job and member set
digest with advanced generation, continued hot payloads, and no reclamation
receipt. Successful publication additionally requires verified object identity
and a committed manifest. For an untrusted peer, require no manifest and record
that publication remains unqualified.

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
[store]: https://github.com/stanimirivanov/fleetiq-deploy/issues/108
[router-config]: https://prometheus.io/docs/alerting/latest/configuration/
