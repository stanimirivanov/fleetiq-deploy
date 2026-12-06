# Qualify the fenced GET with a projected reader

## TL;DR

Use one separately approved disposable registered target and synthetic data.
Keep the rebuild-current Job launch gate closed. Confirm neutral fixture cleanup
on the same target. Require the exact HTTPS read from the fresh reader Pod,
two denied direct connections and a denied copied-label control. Verify policy
removal, rejection of the original bearer and withdrawal of reviewer authority
separately. Retain the credential-free receipt privately off-cluster.
[Parent issue #177](https://github.com/stanimirivanov/fleetiq-deploy/issues/177)
· [Reader issue #180](https://github.com/stanimirivanov/fleetiq-deploy/issues/180)

## Review the preparation

Match the verified cluster UID and pins from the passed neutral comparison.
Confirm its listener, policies and Pods are gone before starting a fresh
FleetIQ attempt. [Neutral fixture retirement](minimal-demo-neutral-gateway.md)

Supply the existing, reviewed witness withdrawal deadline as a qualification
input before starting the attempt. Keep the proof incomplete if that bound is
unavailable.

Use the verified registered substrate handoff with the scoped metadata audit
policy and provider revision admitted for the target. Review the saved ordinary
maintenance, fenced observer, admission, reviewer authority and retirement
renders under the installation release lock. Record the deployment commit,
reviewed SQL inputs and transitive include hashes, provider revision, selected
artifacts and migration inventory. The observer pin includes the verified
linux/amd64 Platform publication and run.
[Observer publication](../../charts/fleetiq-runtime/projection-reader-publication.json)
· [Provider target and audit](https://github.com/stanimirivanov/k8s-infrastructure/issues/202)
· [Existing owner phases](minimal-demo-rebuild-current-pilot.md#prepare-reviewed-owner-execution)

Use the scoped local Cilium values for release `fleetiq` in the registered
consumer's apps namespace. Choose a fresh `attempt-NN` and a distinct
Kubernetes launcher principal per attempt. The independent credential witness
may cover the comparison attempts. Keep the launcher, witness, reviewer
ServiceAccount, and workload actor distinct.

Stage the deployment-owned `<consumer>-gateway` namespace and the reviewed
`fleet-tls` Secret inside it. Cilium v1.20.3 generates a NodePort Service for
this host-network Gateway, so the Gateway needs a namespace outside the
registered apps, data, and support namespaces that allow only ClusterIP
Services. The listener accepts HTTPRoutes from the exact `<consumer>-apps`
namespace, where the reader route and observer Service are installed.
[Cilium Gateway Service translation](https://github.com/cilium/cilium/blob/v1.20.3/operator/pkg/model/translation/gateway-api/translator.go#L250-L259)

Verify the private IPv4 of the registered worker serving the Cilium
host-network HTTPS listener. Stage the reviewed public Gateway CA in ConfigMap
`fleetiq-projection-reader-gateway-ca` with key `ca.crt`. The reader connects to
that private listener with the canonical origin's hostname and port for
certificate and HTTP routing. The observer uses the Kubernetes Service
origin and the namespace's provider-managed `kube-root-ca.crt` for API TLS.

## Stage the reader and observer

1. Render `operation=projection-reader-guard` from
   `charts/fleetiq-minimal-demo-operations` in the apps namespace. Pass
   `projectionReaderGuard` as JSON with phase `retire`, exact attempt, launcher
   username, witness username, exact registered worker name
   (`<clusterName>-worker`), and audience `fleetiq-projection-reader`. Install
   the closed guard and observe its admission denials before staging the
   account. The witness receives `get` on the exact Pod name to check withdrawal.

2. Render the account and Cilium policy from `charts/fleetiq-runtime` with the
   reviewed scoped installation values. Use `--show-only templates/projection-reader.yaml`
   and `--set-json 'projectionReader={"phase":"account","attempt":"attempt-01"}'`.
   The namespace owner creates the dedicated account and captures the
   Kubernetes create response as `ACCOUNT_CREATED_JSON` with mode 0600.
   The namespace owner installs the attempt policy. Its source selects the
   exact reader label and ServiceAccount. Its egress preserves the worker
   listener and allows TCP 8080 to the fenced observer in the exact apps
   namespace, scoped to its workload label and ServiceAccount. Both selectors
   exclude routine workloads. The observer retains ingress from Cilium's
   ingress identity.

3. Run the existing preflight on an explicit target and private kubeconfig.
   It verifies the registered cluster UID and the original account UID using
   scoped Kubernetes reads. It also checks the receipt's native metadata audit
   scope for the registered worker kubelet, the selected attempt's ServiceAccount,
   the observer reviewer ServiceAccount, and the exact independent witness
   username configured in the guard. Capture the output as the opt-in Helm
   overlay.

   ```bash
   pnpm --silent minimal-demo:network:probe --execute --confirm-target "$CLUSTER" \
     --kubeconfig "$KUBECONFIG_FILE" --reader-attempt "$ATTEMPT" \
     --reader-account "$ACCOUNT_CREATED_JSON" --reader-witness "$WITNESS_USERNAME" \
     --registered-handoff "$TARGET_HANDOFF" > "$PRIVATE/projected-reader-values.json"
   ```

   Stop if preflight refuses the target or if the original account is replaced.
   Rerun preflight immediately before enabling the observer. Exercise changed
   cluster and same-name replacement cases. Record which used live objects.

4. With the ordinary authenticated listener available, provision the reviewed
   synthetic workload actor. Its external authority is `kubernetes:<cluster UID>`
   and its subject is the exact staged reader ServiceAccount UID. Give it
   `telemetry.read` in the selected synthetic tenant. Record the human operator
   separately. [Actor administration](https://github.com/stanimirivanov/fleetiq-platform/blob/b6a3754f0e7dd602630c0e0d72973fe4947de3cc/docs/operations/actor-administration.md)
   · [Tenant access](https://github.com/stanimirivanov/fleetiq-platform/blob/b6a3754f0e7dd602630c0e0d72973fe4947de3cc/docs/operations/tenant-access-administration.md)

5. Verify the writer fence and existing read-only observer database phase.
   Select the exact tenant, asset, property and version under
   `rebuildCurrentObserver`. Render the fenced runtime with
   `maintenance=true` and the verified preflight overlay. Render
   `operation=projection-reviewer-grant` separately. The cluster authority
   stages its `<apps namespace>-projection-reviewer` ClusterRole and binding
   for the observer's ServiceAccount. Confirm `create` on TokenReview for that
   identity and review the rest of its effective grant inventory. Under the
   installation release lock, retire the ordinary apps Gateway before enabling
   the dedicated Gateway on the same host and port. Check that the dedicated
   listener is programmed and the apps HTTPRoute has attached. Keep the saved
   ordinary maintenance manifest available for teardown.
   [Existing fence and database selection](minimal-demo-rebuild-current-pilot.md#prepare-the-protected-read)

6. Verify that the observer Service `fleetiq-rebuild-current-observer` has the
   expected IPv4 ClusterIP and TCP port 8080 in the registered apps namespace.
   Verify the Service-owned IPv4 EndpointSlice for that Service and port.
   Confirm its Ready endpoint points to the exact live observer Pod by UID,
   with the selected label and ServiceAccount, and that the endpoint address
   matches the Pod IP. Save those reviewed addresses in the Pod render and
   verify that the same Service and endpoint remain installed during the
   read interval.

   Render the Pod with the same fenced runtime values and overlay. Use
   `--show-only templates/projection-reader.yaml` and set
   `projectionReader.phase=pod`, the attempt, the approved audience,
   `projectionReader.gatewayAddress` for the worker IP,
   `projectionReader.observerServiceAddress` for the Service IP and
   `projectionReader.observerPodAddress` for the verified EndpointSlice Pod
   IP. Render the guard with `phase=admit` and
   `--set-file projectionReaderPod="$SAVED_POD"`.
   Install the reviewed guard through the cluster authority. Observe admitted
   policy and binding, CEL type-check status, and dry-run the exact Pod under
   the approved launcher identity. Exercise denial of a Pod with changed
   resource bounds or added annotations or finalizers under that launcher.
   Also exercise denial of Pod resize, another workload with the attempt
   ServiceAccount, operator exec and direct token issuance. Perform these
   intentional denial probes
   outside the protected read interval. The launcher creates the saved Pod.

## Witness the read and both withdrawals

Before the protected read interval, prepare comparison attempts with dedicated
accounts and guards. Exercise an otherwise valid `fleetiq-projection-reader`
token from another attempt and a Pod projecting `fleetiq-projection-reader-negative`.
Observe 401 for both credential controls. Verify the same-tenant different-property
HTTPS path has no route to the observer.

The approved Pod's log reports `observer-service`, `observer-pod` and `gateway`
results. The direct probes use the bound private addresses on port 8080 with
short connection and overall time limits and send no bearer. Require the
Gateway result to show HTTP 200 and curl exit 0. Require both direct results
to show HTTP 000, `connects=0`, `tcp=0.000000` and curl exit 7 or 28. Any
established direct TCP connection blocks qualification, even if the transfer
later times out.

Stage the copied-label control with a separate attempt, ServiceAccount and
launcher. Stage its account from the account render and leave its policy
unstaged. For this Pod and its guard, set `copiedLabelAttempt` to the approved
reader's attempt. Omit the audience from both and the observer addresses
from the Pod render. The guard binds the exact control Pod and its label,
keeps TokenRequest denied and grants the witness only named Pod get and log
access. The Pod mounts only the Gateway CA and sends a credential-free
request to the same TLS listener. Require the `copied-label` result to
show HTTP 000, `connects=0`, `tcp=0.000000` and curl exit 7 or 28. A reached
listener blocks qualification, including a listener that returns 401.

If the neutral comparison passed and the FleetIQ checks fail, compare the live
reader and observer labels and ServiceAccounts, applied Cilium selectors,
Service, EndpointSlice, port and attached HTTPRoute to the reviewed renders.
Hand persistent provider behavior and the credential-free Cilium verdict to
infrastructure. Preserve the private receipt while the rebuild Job gate stays
closed.

Record response status and route/policy observations and omit bodies, JWT
claims, headers and query data. Use bounded metadata-only audit to account
for expected kubelet and reviewer actions and verify zero unexpected mutation
attempts in the read interval.

While the allowed reader is live, the independent witness privately acquires
its original projected credential with the exact admitted `pods/exec`
command `cat /etc/fleetiq/projection-reader/token` in container `reader`.
Keep it only in process memory with tracing and terminal output disabled.
Use the original bearer to establish a positive GET before withdrawal. The
witness checks remaining validity privately and records only timing and
whether the post-deletion request was before expiry.

Apply the saved retired admission and RBAC render before deleting the Pod.
Confirm that the launcher and exec grants are absent and server admission is
closed. Delete the exact reader Pod using its UID precondition. The witness
confirms the original UID is gone and the Pod remains absent. Start the
withdrawal timer from that verified UID absence. Keep the observer Pod and its
reviewer grant live. Have the witness retry the exact HTTPS GET with the
original bearer. Require HTTP 401 from the fenced GET and a negative result
from the witness's independent TokenReview of that same bearer. Both
observations must occur within the supplied withdrawal deadline and before
the original bearer expires.
Correlate the 401 with the observer's completed TokenReview API request. The
witness reviews the bearer privately with a narrowly scoped TokenReview grant
and withdraws that grant promptly. A missing review, timeout or reviewer 403
leaves the first proof incomplete.

Withdraw the observer reviewer's ClusterRoleBinding separately. While the
same observer Pod is alive, send a live comparison bearer with the intended
audience through the exact route. Verify metadata audit records a TokenReview
403 from the authenticated observer ServiceAccount. Confirm its effective
TokenReview grant is absent. Remove the exact attempt reader Cilium policy and
verify its absence while the same observer remains reachable through the fenced
Gateway. Record policy removal as a separate observation. Hold renewal if
any withdrawal or cleanup check is incomplete.

## Qualify an outstanding fenced GET

Use this rehearsal only on a separately authorized registered disposable kind
target. Keep the writer fence and rebuild-current launch gate closed. Use the
approved synthetic property, the original projected reader identity and the
existing Gateway listener on worker TCP 8443.

1. Add `qualification: stalled-get` to the reviewed reader Pod values before
   rendering its admitted Pod and guard. This starts a bounded serial series of
   GETs against the same exact HTTPS property. Read only the original Pod's
   `gateway-stall` log lines. Require an initial verified HTTPS 200 and a
   subsequent 200 on the same connection before preparing the fault.
2. The independent provider witness matches the registered cluster and worker,
   the exact reader Pod UID, and the live runtime container ID. From the
   worker's CRI inspection, select the PID of that container and verify its
   network namespace differs from the worker namespace. Verify the established
   socket inside the reader namespace against the Pod IPv4, Gateway IPv4,
   Gateway TCP 8443 and the prior receipt's local port. Run `nft --check`
   with the following inputs before applying that same ruleset.

   ```bash
   docker --host "$DOCKER_HOST" exec -i "$WORKER_ID" \
     nsenter --net="/proc/$READER_PID/ns/net" -- \
     nft --define gateway_ipv4="$GATEWAY_IPV4" \
       --define reader_ipv4="$READER_IPV4" --define reader_port="$READER_PORT" \
       --file - < operations/rebuild-current-observer/stalled-get.nft
   ```

3. Correlate the next real GET with the observer's TokenReview metadata and
   confirm the exact rule's packet counter advanced. Observe that its transfer
   result is still absent after 15 seconds. The transfer receipt must bind that
   ordinal to the verified TLS connection and show that the request was sent
   before the measured wait for the first response byte. A delayed or missing
   local log alone leaves the proof unresolved.
4. Confirm the rule's 22-second set element expired or remove the exact rule
   early on failure. In the verified reader network namespace, remove only
   the owned `ip fleetiq_projection_reader_stall` table and verify its absence.
   Require a fresh, higher transfer ordinal with verified HTTPS 200 after
   release. Compare the original reader and observer Pod UIDs, the exact
   Gateway route and scope, and the writer fence before and after the proof.

Record times and counts privately. Keep credentials, response bodies and
metadata audit payloads out of the receipt. The installed response-loss
rehearsal and two-verdict interface remain in [#156](https://github.com/stanimirivanov/fleetiq-deploy/issues/156).
[curl transfer options](https://curl.se/docs/manpage.html#--write-out) ·
[nftables element timeouts](https://netfilter.org/projects/nftables/manpage.html)

## Retire and retain evidence

Retire the observer route, dedicated Gateway and observer runtime under the
installation release lock. Restore the saved ordinary maintenance Gateway and
route, then remove the dedicated Gateway TLS Secret and namespace when empty.
Remove the reviewed application actor grant and deactivate the actor through
the authenticated administration interface. Complete the existing read-only
database grant, route and credential retirement checks. Confirm each retired attempt
ServiceAccount and policy are absent before removing its closed guard. Retire each comparison Pod through the same admission
and authority sequence. Clear the witness's private in-memory credential handling.
[Owner withdrawal](minimal-demo-rebuild-current-pilot.md#scoped-database-lifecycle)

Retain the target registration and incarnation, exact attempt identities and
UIDs, source and artifact pins, and the reviewed reader Pod, network policies,
Gateway and HTTPRoute digests for both phases. Record allowed and denied
statuses, separate withdrawal and policy retirement observations, timestamps,
correlated audit counts and qualification limits privately off-cluster. For
original bearer withdrawal, record the applied deadline as a duration. For
each of the fenced HTTP 401 and independent negative TokenReview, record the
outcome and elapsed time from verified absence of the original Pod UID. Repeat
affected live checks if a relevant render changes before merge. Record the
ordinary Helm render byte comparison with identical inputs and whether target
replacement was modeled. Use this evidence
to review how the existing read-only operator interface can show both verdicts.
[#156](https://github.com/stanimirivanov/fleetiq-deploy/issues/156) owns the
same-Job response-loss recovery and 15-second verdict refresh. Its approved
operator may collect witness evidence using the separately scoped identity.
