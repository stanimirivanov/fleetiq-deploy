# Rehearse recovery of one rebuild-current Job

## TL;DR

Use the reviewed registered target, the same provider operation for launch and
audit, and the same read-only delegation refresh for both cases. Treat the
qualification as complete when the evidence establishes both verdicts, the
timing, the original Job identity and withdrawal. One authorized operator can
run both cases and collect the evidence using the scoped access for each step.
[Installed rehearsal results][results] include the measured Python reader
stall and the remaining routine effort comparison.

## Operations preparation

Use the [registered recovery profile][registered] with provider revision
`e63865a8b02074ebc979b15e270c7b627e6fa64e`. Set `audit.delegationClosure` to
`true` in the reviewed declaration. Review and approve the exact saved plan and
its native audit policy before apply. Reserve the existing owner Workflow
templates before bootstrap. Choose neutral witness namespaces for
`audit.namespace` and `audit.jobCreatorNamespace` outside the consumer's
`apps`, `data`, `demo-support` and `demo-operations` namespaces. Set
`audit.metadataUsers` before saving the plan. Include the neutral reader and
all five FleetIQ read identities.

- `system:serviceaccount:<audit.namespace>:neutral-reader`
- `system:serviceaccount:<consumer>-apps:recovery-clock-witness`
- `system:serviceaccount:<consumer>-data:recovery-job-observer`
- `system:serviceaccount:<consumer>-data:recovery-job-pod-witness`
- `system:serviceaccount:<consumer>-apps:fleetiq-projection-reader-attempt-01-status`
- `system:serviceaccount:<consumer>-apps:fleetiq-projection-reader-attempt-02-status`

Each attempt uses the three shared read identities and its own reader-status
ServiceAccount. The consumer Job lives in `<consumer>-data` and its launcher
ServiceAccount lives in `<consumer>-demo-operations`. The first audit rule
captures native Job CREATE and PATCH requests and responses in
`<consumer>-data` before the scoped per-user metadata rule. Keep credentials
and tenant data out of audited Jobs.
Retain the provider handoff and freeze the installation release while the
attempt is active. Follow the [installed reader procedure][reader] for the
writer fence, database authority, TokenReview mapping, verified Gateway route,
and the exact admitted synthetic reader Pod. The recovery reader uses the
closed synthetic families `tenant-recovery-normal` and
`tenant-recovery-lost-response`, each with `asset/electrical.voltage/1`.
Select `projectionReader.qualification=recovery` on the account and Pod
renders and supply the reviewed immutable Python reader image on the Pod render.
Use `attempt-01` and `attempt-02` for the separate scoped status grants.

Keep the Operations configuration in a private mode-0600 file. Set
`registeredHandoff` to the verified provider `substrate-qualification.json`,
`auditPolicy` to a mode-0600 copy of the exact saved `audit-policy.json` bytes,
`operation` to the unchanged carrier `operation.json`, and `attemptDigest`
to the provider operation digest's 64 hexadecimal digits. Preparation compares
the policy to the qualified handoff's digest and exact ordered scope. For an
existing attempt, keep the original qualified handoff and audit policy to read
its status and record withdrawal. Use the approved operator's Linux
`operatorUid` and restricted `operatorGid`. Bind `apiServer` and
`publicCaSha256` to the registered loopback API and its public CA bytes.
Supply the pinned `kubectl` executable and four distinct, self-contained
`kubeconfigs`. Use embedded credentials and CA data in private mode-0600
files. The service refuses executable auth plugins, impersonation, external
credential paths and TLS overrides.
If the worker reports a local kind import alias in the Pod's image ID, record
the exact `runtimeKindImportAlias` from the worker image inventory. It must
carry the digest of the image pinned in the unchanged Job carrier.

| Config key | Reviewed Kubernetes identity |
| --- | --- |
| `target` | `<consumer>-apps/recovery-clock-witness`, with named kube-system, worker, reader ServiceAccount, fenced Deployment, HTTPRoute, CloudNativePG Cluster and Cilium policy reads. Preparation also checks the exact status Role and RoleBinding through this identity. |
| `job` | `<consumer>-data/recovery-job-observer`, with the existing exact-name Job grant |
| `pods` | `<consumer>-data/recovery-job-pod-witness`, with reviewed namespace Pod reads |
| `projection` | `<consumer>-apps/<reader-name>-status`, with exact-name Pod and log reads |

Store the original `reader` name, Pod `uid`, `serviceAccountUid`, `workerUid`
and `statusRoleBindingUid` from reviewed readback. Save the approved reader Pod
render as JSON at `reader.approvedPod`. The service checks that the original
admitted Pod has those reviewed workload fields and that its exact GET path
uses the tenant from the unchanged Job carrier. Supply the reviewed `before`
and `expected` synthetic snapshot facts.

After independently exercising and reviewing the installations, place the
actual readbacks' identities and spec fingerprints in the private
`fleetPreflight` JSON record. Its `binding` is the provider v1 attempt binding
with `readerPodUid`, `readerServiceAccountUid` and the exact `propertyPath`.
Set the witness `reviewedAt` UTC time and `cnpgCluster` name. The `objects` map
binds each exact Kubernetes GET path to its reviewed `uid` and `specSha256`.
Compute each fingerprint from UTF-8 JSON over just the live object's `spec`,
with sorted keys and compact separators. Include the ten maintenance Deployment
paths, the protected observer Deployment and HTTPRoute, the exact CloudNativePG
Cluster and the observer's two Cilium policies. Use the reviewed
`workers-maintenance` render. For this disposable fixture with analytics
disabled, omit the `fleetiq-analytics-worker` and `fleetiq-alertmanager`
Deployments to leave one slot for the observer and one for the provider
admission probe. Record `{ "kind": "absent" }` for each omitted Deployment only
after a named GET returns 404 and the witness confirms that its Pods and
database sessions are absent. The status service rechecks both names with its
scoped GET grant. Every other maintenance Deployment requires an observed zero
replica count. Retain the independent `writerFence` controls
`routineLaunchesFenced`, `oldWriterPodsGone` and `oldWriterSessionsGone` from
the existing maintenance witness. Retain the witnessed `cnpgAccess` over the dedicated
`fleetiq_rebuild_current_observer` role. Record `protectedReadAllowed`,
`databaseWriteDenied` and `unscopedNetworkDenied` only after observing them.
The service reads the installed objects, compares them with the independent
review, verifies the writers are drained and confirms the observer's reader
account mapping. The independent database and network checks remain part of
the rehearsal evidence. Record the role inventory for each identity before use.

Select attempt-specific `jobCapture`, `podCapture` and `receipt` paths under
Operations custody, along with a distinct `socket` and private
`evidenceDirectory`. Supply the reviewed `providerCheckout` and
`environmentCheckout` paths for the existing configure operation.
Stage the fixed provider `current.json` and attempt handoff under the
registered target lock as described in the [provider refresh contract][refresh].
With the staged approved roles, Operations starts the service and puts the
existing configure step on the watched preparation path:

```bash
python3 -B -m tools.minimal_demo_recovery_status "$REVIEWED_CONFIG"
python3 -B -m tools.minimal_demo_recovery_status --prepare "$REVIEWED_CONFIG"
```

Run the preparation and service concurrently with their approved custody.
The unchanged provider handoff is available to Operations as
`providerHandoff` in the private `configure-handoff.json` as soon as configure
completes, while the independent watch is still active. Use the existing
custody procedure to publish the reviewed handoff for the approved launcher
account. Readiness requires an unused exact Job name, the original initial
bookmark, the latest protected before-read and sufficient time in the original
600-second Pod lifetime. When replay is needed, Operations uses `--replay-watch` with the
original private capture. The retained or live Job UID must originate from
that watch.

## Submission and recovery

Run normal submission and the approved post-acceptance response-loss drill
serially. One operator can perform the launcher, Operations and qualification
steps using the approved authority for each action. Use the restricted Linux
account for the native Job CREATE once per case and for the existing refresh:

```bash
just kind delegation "$TARGET" refresh "$ATTEMPT_SHA256"
```

Use the scoped audit access to correlate the accepted CREATE UID with the
retained watched UID and sole owned Pod. Check the audit interval for the four
read identities used by that attempt. Include the exact nonpersisted
`authentication.k8s.io/v1/selfsubjectreviews` checks if the service authenticates
its read roles during a measured window. Time every invocation at the operator boundary.
Require an active execution verdict and pending projection promptly while the
Job runs.

For automated terminal timing in the normal case, Operations may set
`normalCompletionSignal` to `true` in the private configuration. Use a fresh
socket directory under Operations custody with operator group traversal. The
same `--prepare` process retains the original watch capture, including Jobs
accepted before the launch cutoff that appear later within the bounded watch
window. It then uses scoped reads to observe the exact Job and sole Pod.
Terminal observation stops at the fixed launch cutoff plus the reviewed Job
and termination allowances, with at least 15 seconds reserved on the original
reader.

The normal qualification arrangement waits for the Operations-owned
`normal-job-terminal.json` beside the approved socket. The file is created
once with mode 0640 and the approved operator group. The arrangement checks
the target, attempt digest, reader binding, terminal state and
`refreshStartBefore` timestamp, then invokes the existing refresh once as the
operator and times it from that boundary. The signal schedules the refresh.
The standard refresh independently verifies the original terminal execution
and projection. Operations retains the Job and Pod UIDs in a separate
mode-0600 `normal-job-terminal-evidence.json` in `evidenceDirectory`.

The first eligible protected GET must dispatch strictly after the timed
refresh's own terminal Job verification. First qualify the injected fault
against the Python recovery reader in isolation on the same Pod and exact property, with the
Job gate closed, writer fence held, unchanged Gateway route and verified TLS.
Witness an initial HTTPS 200, a real response still outstanding at the deadline,
and a fresh HTTPS 200 after release. The prior curl and Compose results cover
their respective transports. The [installed results][results] record the
timed Python reader stall. In the lost-response case, the stalled GET must
return unresolved projection with a timeout reason alongside verified
execution within 15 seconds. Time a subsequent refresh of that very attempt and verify the fresh
projection and SQL comparison.

Retain the two verdicts and independent audit correlation privately. The v1
receipt stores the verdicts and observation times. Private companion records
bind the actually observed before and after projection, winner, reader Pod
and ServiceAccount, Job UID, launch cutoff, terminal tick, dispatch and
completion to the attempt. A stalled observation can retain its dispatch
without a completion.

Use the existing [provider owner withdrawal][withdrawal] for an unused or
terminal attempt. After cutoff, the provider can close an audited attempt
without an accepted Job and publish a completed v2 receipt. Retain the original
target, operation and private proof under Operations custody if the provider
leaves the attempt unresolved. The recorder binds the completed receipt to
the exact attempt and the qualified audit policy bytes. It checks the closure
interval and available captured Job evidence. If the original configure
handoff was retained, the audit interval must match its cutoff and start in
or before the recorded second of launcher binding creation. If configure
was interrupted before publishing the handoff, the completed provider summary
and the scoped qualification evidence can establish withdrawal. Verify
removal of the original status RoleBinding and denial of its exact named Pod
and Pod-log reads. Set `providerWithdrawalReceipt`
to the provider's completed private withdrawal receipt. Set `statusWithdrawalEvidence`
to the witness record with the same reader and attempt binding as preflight.
Include the status `principal`, `namespace`, exact `roleBinding` name and
`roleBindingUid`, `roleBindingRemoved`, `namedPodGetDenied`,
`namedPodLogGetDenied`, `providerReceiptSha256` computed over the entire provider
record's UTF-8 JSON with sorted keys and compact separators, and the verified UTC
`withdrawnAt`. The v2 receipt's `auditInterval.proofDigest` identifies the provider's
private proof manifest separately.

```bash
python3 -B -m tools.minimal_demo_recovery_status --record-withdrawal "$REVIEWED_CONFIG"
```

The Operations action records verified withdrawal and preserves both verdicts.
Recheck retained access through the same provider refresh. Verify each scoped
grant and the fault have been withdrawn. Compare routine commands and handoffs
with [#138][baseline]. Rehearsal results and cutover stay open until the
complete installed evidence and separately approved target retirement are
recorded.

[registered]: https://github.com/stanimirivanov/k8s-infrastructure/blob/e63865a8b02074ebc979b15e270c7b627e6fa64e/docs/registered-kind-targets.md#qualify-a-disposable-recovery-target
[refresh]: https://github.com/stanimirivanov/k8s-infrastructure/blob/e63865a8b02074ebc979b15e270c7b627e6fa64e/docs/minimal-delegation.md#registered-read-only-refresh
[withdrawal]: https://github.com/stanimirivanov/k8s-infrastructure/blob/e63865a8b02074ebc979b15e270c7b627e6fa64e/docs/minimal-delegation.md#close-an-expired-registered-attempt
[reader]: minimal-demo-projected-reader.md
[baseline]: https://github.com/stanimirivanov/fleetiq-deploy/issues/138
[results]: https://github.com/stanimirivanov/fleetiq-deploy/issues/156#issuecomment-7446504896
