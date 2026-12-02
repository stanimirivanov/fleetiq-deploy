# Neutral HTTPS Gateway qualification

## TL;DR

Use the existing network probe on the separately approved registered disposable
target. Stage the reviewed listener and neutral fixtures, verify the baseline,
stage the candidate, recover from interruption, then repeat the comparison and
verify API cleanup and worker socket retirement. The authorized operator applies
and removes every resource. Keep the rebuild-current Job launch gate closed.

## Review and stage

Confirm the registered provider handoff and worker placement on Cilium 1.20.3.
Keep the provider admission in force. Start with the delegated apps namespace
and an unoccupied canonical worker listener at TCP 8443. The apps namespace must
contain only the three reviewed neutral policies during the probe. Agree on the
temporary Gateway namespace and public port from the registered target handoff.

In an owned private directory, record a selection with exactly these fields.
The example names and port refer to an illustrative registered target.

```json
{
  "consumer": "qual-gateway-179",
  "gatewayCertificateName": "neutral-tls",
  "publicPort": 18463
}
```

Stage an immutable, reviewed Python image on the owned worker by the existing
provider procedure. The one namespace, three ServiceAccounts, three bounded
Pods, Service, Gateway, HTTPRoute and three Cilium policies come from the
existing renderer. Select the reviewed image with its digest.

```sh
umask 077
pnpm --silent minimal-demo:network:render "$SELECTION" gateway-neutral \
  "$PROBE_IMAGE" > "$BASELINE"
pnpm --silent minimal-demo:network:render "$SELECTION" gateway-neutral-candidate \
  "$PROBE_IMAGE" > "$CANDIDATE"
jq '.items[] | select(.kind=="CiliumNetworkPolicy" and
  .metadata.name=="network-probe-neutral-client")' "$BASELINE" > "$RESTORE_POLICY"
```

Verify the rendered files and the target incarnation before applying. Create
only the reviewed temporary Namespace from the baseline first. The approved TLS
operator then stages the TLS Secret by reference to private files under that
namespace and keeps the private key in its existing custody. Use the reviewed
public CA and a leaf for `fleet.local.test`. Apply the remaining baseline objects
with the existing Kubernetes apply path and exact reviewed context. The
temporary Gateway `network-probe-neutral-https` in `<consumer>-gateway` attaches
only to its apps namespace. The exact GET `/.well-known/fleetiq-neutral-gateway`
routes to the neutral TCP 8080 backend. Only Envoy ingress and the exact neutral
peer may reach the backend. The neutral client, peer and backend Pod and
ServiceAccount names are `network-probe-neutral-client`,
`network-probe-neutral-peer` and `network-probe-neutral-backend`. Retain the
admitted fixture UIDs privately for exact cleanup.

## Scope the observer for this attempt

Use the scoped network probe observer workflow from the
[installed network gate](minimal-demo-network.md#run-the-installed-gate).
The authorized RBAC operator reviews, applies and withdraws the per-attempt
roles and bindings through the existing apply path. Use
`rbac.authorization.k8s.io/v1` with a ClusterRole and ClusterRoleBinding for the
cluster rows, and a Role and RoleBinding in each indicated namespace. Use a
unique reviewed name for each role and binding. Bind them only to the exact
short-lived observer subject in its original private custody. In each rule,
set `apiGroups`, `resources`, `verbs` and the indicated `resourceNames`.
A dash in the last column means omit `resourceNames` for that inventory read.
Use the consumer, target and object names from the reviewed render and handoff.

| Scope | API group | Resource | Verbs | `resourceNames` |
| --- | --- | --- | --- | --- |
| Cluster | `""` | `namespaces` | `get` | `kube-system`, `<consumer>-apps`, `<consumer>-gateway` |
| Cluster | `""` | `nodes` | `get` | `<target>-worker` |
| Cluster | `cilium.io` | `ciliumclusterwidenetworkpolicies` | `list` | — |
| Apps | `""` | `pods`, `serviceaccounts` | `get` | `network-probe-neutral-client`, `network-probe-neutral-peer`, `network-probe-neutral-backend` |
| Apps | `""` | `pods/exec` | `get`, `create` | `network-probe-neutral-client`, `network-probe-neutral-peer` |
| Apps | `""` | `services` | `get` | `network-probe-neutral-backend` |
| Apps | `""` | `services` | `list` | — |
| Apps | `discovery.k8s.io` | `endpointslices` | `list` | — |
| Apps | `cilium.io` | `ciliumnetworkpolicies` | `get` | `network-probe-neutral-client`, `network-probe-neutral-peer`, `network-probe-neutral-backend` |
| Apps, Gateway | `cilium.io` | `ciliumnetworkpolicies` | `list` | — |
| Apps, Gateway | `networking.k8s.io` | `networkpolicies` | `list` | — |
| Apps | `gateway.networking.k8s.io` | `httproutes` | `get` | `network-probe-neutral-route` |
| Gateway | `gateway.networking.k8s.io` | `gateways` | `get` | `network-probe-neutral-https` |

The policy lists verify the complete inventories. The apps Service list rejects
other Services selecting the backend, and the EndpointSlice list is queried
with the backend Service label. The pinned kubectl uses the named Pod exec
subresource via GET for WebSockets and POST for SPDY. Both verbs are confined
to the two reviewed names. Use standard authenticated API discovery and
SelfSubjectAccessReview for `kubectl auth can-i`. Keep Secrets, backend exec,
other Pods and resource writes outside this observer's authority. See
[Kubernetes RBAC](https://v1-35.docs.kubernetes.io/docs/reference/access-authn-authz/rbac/)
and [kubectl streaming](https://v1-35.docs.kubernetes.io/blog/2024/08/20/websockets-transition/).

Provide the observer's absolute, directly owned 0600 kubeconfig selecting
`kind-<target>`. The original custodian keeps the short-lived credential
through comparison, recovery and API cleanup. Keep it off-cluster and out of
receipts and handoff material. After the cleanup observation or abandonment,
withdraw the attempt bindings and roles and expire or revoke the credential
under the same custody. Gateway namespace removal also removes its role and
binding. Confirm withdrawal before handing off.

## Verify each stage

Supply an owned 0600 request and the scoped observer kubeconfig.

| Request field | Value |
| --- | --- |
| `phase` | `gateway-neutral` |
| `stage` | A stage from the sequence below |
| `selection` | The exact reviewed render selection |
| `target` | `{name,clusterUid,appsUid,workerUid}` from the reviewed target. Use the kind name without the `kind-` context prefix, the `kube-system` UID, apps namespace UID and worker Node UID. |
| `provider` | `{revision,cilium,handoffDigest}` with the exact provider commit, `1.20.3` and the SHA-256 digest of the registered target handoff. Verify that handoff independently and supply the recorded values. |
| `probeImage` | The exact staged image reference by digest |
| `probes` | Keys `neutral-client`, `neutral-peer`, `neutral-backend`, each with `{name,podUid,probeImage,imageId}` using the exact admitted name, UID and running `sha256:…` image ID |
| `caCertificate` | The reviewed public CA as one PEM certificate, with its line breaks |
| `previous` | The immediately preceding private probe receipt as a JSON object, omitted for the first baseline |

```sh
pnpm --silent minimal-demo:network:probe --execute --confirm-target "$TARGET" \
  --kubeconfig "$KUBE" --request "$REQUEST" > "$RECEIPT"
```

| Stage | Operator action and required observation |
| --- | --- |
| `baseline` | Apply listener-only policy. Require verified HTTPS Envoy 403 from the client and HTTP 200 from the peer. |
| `interrupted` | Apply the exact candidate policy and record the interruption receipt for its installed state. Stop the comparison before the candidate connection checks. |
| `recovery` | Reapply the rendered listener-only client policy to the same policy object. Require the original Envoy 403 and working controls. |
| `baseline` | Repeat the baseline on the same fixture and verified target. |
| `candidate` | Apply the exact candidate policy again. Require verified HTTPS 200 with the neutral response and direct Service IP and Pod IP denial from the same client. |
| `rollback` | Reapply the exact listener-only client policy, keeping the policy UID. Require the original Envoy 403 and working controls. |
| `cleanup` | Delete only the UID-verified neutral route, policies, Pods, Service and accounts. Have the authorized provider and TLS operator delete the exact Gateway. Verify its absence with the scoped observer while the Gateway namespace and its RoleBinding still exist. Then delete the dedicated namespace normally and run the probe to verify that namespace and the apps fixtures are absent. |

The probe checks both direct destinations before and after each client denial
using the separately authorized peer. It verifies TLS and preserves
`fleet.local.test:<publicPort>` as the HTTP authority while connecting to the
verified worker's private listener TCP 8443. A TLS error, refusal, missing peer
control or direct connection from the client fails the qualifying stage.

Retain previous, interrupted and failed receipts. If the run stops with the
candidate policy staged, record the interrupted stage while the exact policy is
still verifiable, then restore and verify the baseline before retrying. If a
candidate fails, restore the baseline and verify cleanup, keeping the handoff
blocked. Retain the Cilium verdict when available through the provider's
authorized observation path. Keep the verdict credential-free and bind it to
the probe stage and target UID. Keep receipts and reviewed render digests
privately off-cluster. Keep the target fenced for review if baseline recovery
or cleanup fails.

## Verify listener retirement and hand off

A finalized cleanup receipt with `outcome: "passed"` and
`handoff: "pending-listener-retirement"` confirms the comparison and fixture API
cleanup. It still requires a private provider observation of the retired
worker listener. Failed CLI checks, including final source verification and
private kubectl cache cleanup, yield `handoff: "blocked"`.

On the approved local Operations host, the provider operator uses the
registered daemon socket and existing provider identity checks. Match the
cluster UID, exact worker Node UID and running worker container identity
against the registered target and approved handoff. Record the registered
`127.0.0.1:<publicPort>` publication to worker TCP 8443 separately. Docker retains
this publication for the life of the worker. From the same authorized host,
observe the worker's network namespace with a bounded native read using the
verified worker container ID.

```sh
timeout 10s docker --host "$DOCKER_HOST" exec "$WORKER_ID" ss -H -ltn 'sport = :8443'
```

Require exit zero with no listening sockets reported. A missing observation,
a command failure or a remaining listener blocks handoff and keeps the target
fenced. A host-side Docker proxy can still accept a TCP connection on the
published port after the worker listener retires. Use the worker socket
observation for the retirement verdict.

Retain a credential-free private record with the observation time, provider
revision and verified handoff digest, cluster and worker UIDs, the worker
container ID, the retained publication, the named Gateway's absence before
namespace removal, the worker retirement verdict, and the SHA-256 digest of
the final cleanup receipt. Handoff requires both that record and the pending
cleanup receipt, plus observer withdrawal. Use the same verified target and
reviewed selection for the fresh FleetIQ reader rehearsal. If the comparison
fails or the client connects directly, retain the pinned topology and credential-free results for the
infrastructure ownership review in
[Deploy #177](https://github.com/stanimirivanov/fleetiq-deploy/issues/177).
