# Neutral HTTPS Gateway qualification

## TL;DR

Use the existing network probe on the separately approved registered disposable
target. Stage the reviewed listener and neutral fixtures, verify the baseline,
stage the candidate, recover from interruption, then repeat the comparison and
verify cleanup. The authorized operator applies and removes every resource. Keep
the rebuild-current Job launch gate closed.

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
`network-probe-neutral-peer` and `network-probe-neutral-backend`.

## Verify each stage

Supply an owned 0600 request and the existing scoped probe kubeconfig. The probe
uses namespace, worker, policy, fixture, Service and EndpointSlice reads,
Gateway and HTTPRoute reads, and named exec only on the neutral client and
peer. It never has to read the TLS Secret or exec into the backend.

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
| `cleanup` | Delete only the UID-verified neutral route, policies, Pods, Service and accounts. Retire the temporary Gateway and its dedicated namespace using the authorized provider and TLS operator. Verify the canonical socket has closed and run the probe to verify the exact fixture inventory is absent. |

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

Proceed to the fresh FleetIQ reader rehearsal only after the cleanup receipt
marks the comparison eligible, the retired socket has been verified, and the
registered target and reviewed selection are handed off unchanged. If the
neutral comparison fails or the client connects directly, retain the pinned
topology and credential-free results for the infrastructure ownership review
in [Deploy #177](https://github.com/stanimirivanov/fleetiq-deploy/issues/177).
