# Qualify the fenced GET with a projected reader

## TL;DR

Use one separately approved disposable registered target and synthetic data.
Keep the rebuild-current Job launch gate closed. Run one bounded reader Pod
per attempt through the installed exact HTTPS route. Prove withdrawal of the
original Pod-bound bearer and withdrawal of the observer's reviewer grant as
two separate events. Retain the credential-free receipt privately off-cluster.
[Issue #177](https://github.com/stanimirivanov/fleetiq-deploy/issues/177)

## Review the preparation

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
   The namespace owner installs the matching Cilium policy.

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

6. Render the Pod with the same fenced runtime values and overlay. Use
   `--show-only templates/projection-reader.yaml` and set
   `projectionReader.phase=pod`, the attempt, the approved audience and
   the verified worker IP in `projectionReader.gatewayAddress`. Render the
   guard with `phase=admit` and `--set-file projectionReaderPod="$SAVED_POD"`.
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
The allowed attempt must receive 200 on the exact HTTPS GET. Observe 401 for
both credential controls. Verify the same-tenant different-property HTTPS
path has no route to the observer. Record response status and route/policy
observations without recording bodies, JWT claims, headers or query data.
Use bounded metadata-only audit to account for expected kubelet and reviewer
actions and verify zero unexpected mutation attempts in the read interval.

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
confirms the original UID is gone and the Pod remains absent. Keep the observer
Pod and its reviewer grant live. Replay the original bearer before expiry
through the same exact HTTPS GET. Correlate 401 with the observer's completed
TokenReview API request. A separately authorized witness with a narrowly
scoped TokenReview grant privately reviews the same original bearer and
records the negative authentication result only. Withdraw the witness grant
promptly. A missing review, timeout or reviewer 403 leaves the first proof
incomplete.

Withdraw the observer reviewer's ClusterRoleBinding separately. While the
same observer Pod is alive, send a live comparison bearer with the intended
audience through the exact route. Verify metadata audit records a TokenReview
403 from the authenticated observer ServiceAccount. Confirm its effective
TokenReview grant is absent. Hold renewal if either withdrawal is incomplete.

## Retire and retain evidence

Retire the observer route, dedicated Gateway and observer runtime under the
installation release lock. Restore the saved ordinary maintenance Gateway and
route, then remove the dedicated Gateway TLS Secret and namespace when empty.
Remove the reviewed application actor grant and deactivate the actor through
the authenticated administration interface. Complete the existing read-only
database grant, route and credential retirement checks. Delete each retired attempt ServiceAccount and policy before
removing its closed guard. Retire each comparison Pod through the same admission
and authority sequence. Clear the witness's private in-memory credential handling.
[Owner withdrawal](minimal-demo-rebuild-current-pilot.md#scoped-database-lifecycle)

Retain the target registration and incarnation, exact attempt identities and
UIDs, source and artifact pins, saved configuration digests, allowed and denied
statuses, both withdrawal observations with timestamps and correlated audit
counts, and qualification limits privately off-cluster. Record ordinary raw
render parity and whether target replacement was modeled. Use this evidence
to review how the existing read-only operator interface can show both verdicts.
The same-Job response-loss recovery, 15-second verdict refresh and second-operator
proof remain in [#156](https://github.com/stanimirivanov/fleetiq-deploy/issues/156).
