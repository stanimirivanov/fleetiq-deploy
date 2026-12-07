# Prepare minimal-demo Argo delegation

## TL;DR

Render the reviewed apps and releases Namespace declarations and the separate
provider delegation JSON offline. Reconcile only the two named Namespaces
through an Infrastructure-approved namespace bootstrap operator. Pass the
original rendered delegation file to the pinned provider preview and lifecycle
actions.

## Review and render

Use this procedure after the provider's [namespace delegation gate][namespace-gate]
on the owned disposable minimal-demo target. The existing FleetIQ network render
continues to produce the baseline apps, data and demo-support Namespaces. The
Argo renderer reuses the same apps Namespace and adds the reviewed owner label.
The data and demo-support Namespaces keep their existing producer and policy.

| Value | Producer |
| --- | --- |
| Consumer and exact WorkflowTemplate name | Separately reviewed selection for this run |
| Apps Namespace and its baseline workload labels | FleetIQ private network composition |
| Apps owner label | FleetIQ Argo render assigns `app.kubernetes.io/managed-by` the exact consumer |
| `<consumer>-releases` Namespace | FleetIQ Argo render sets `k8s-infrastructure.io/consumer` and `app.kubernetes.io/managed-by` to the exact consumer |
| `workloadNamespaces`, `approvedTemplates` | FleetIQ Argo render selects only `<consumer>-apps` and the one reviewed template name using the [provider delegation input][provider-contract] |

With pinned dependencies, run `pnpm manifests:install` and `pnpm verify manifests`.
Under `umask 077`, place the reviewed JSON selection in a fresh private directory
outside Git. It contains exactly `consumer` and `approvedTemplate`. This example
reserves a neutral name for controller qualification.

```json
{"consumer":"qual-fleet","approvedTemplate":"reviewed-release"}
```

```sh
umask 077
pnpm --silent minimal-demo:argo:render "$PREPARATION/argo-selection.json" namespaces > "$PREPARATION/argo-namespaces.json"
pnpm --silent minimal-demo:argo:render "$PREPARATION/argo-selection.json" delegation > "$PREPARATION/argo-delegation.json"
```

Review the declarations, including the apps Pod Security enforcement `baseline`
at `v1.35`. The provider file contains the selected names only. Keep the
private network selection, kubeconfig, namespace UIDs and preparation receipts
in operator custody. Selecting a name establishes the provider allowlist. Obtain
separate approval to stage or submit a Workflow.

## Reconcile a separately approved namespace

FleetIQ produces the reviewed declarations and delegation file. Infrastructure
Operations approves the namespace bootstrap operator for the exact target and
mutation. Routine FleetIQ and Argo identities remain limited to their delegated
namespace permissions. Kubernetes must authorize the selected bootstrap
operator to read the target and perform the single approved mutation.

Use the canonical private provider state root selected at cold bootstrap and
the pinned Kubernetes client `v1.35.0` on Linux. The command binds
`$STATE_ROOT/.local/$TARGET.kubeconfig` with context `kind-$TARGET` for the
entire invocation. The kubeconfig must contain the trusted kind loopback API
and self-contained credentials for the approved bootstrap operator. From the
verified target, record the `kube-system` Namespace UID and owned worker Node
UID. Inspect the exact apps or releases Namespace by name. Record its UID,
`metadata.resourceVersion`, consumer label, owner label and, for apps, the
baseline Pod Security policy and `argocd.argoproj.io/sync-options` annotation
`Prune=false,Delete=false`. For releases absence, record the confirmed absence
instead.

Prepare one 0600 request per Namespace. Replace the illustrative values with the
reviewed consumer, exact Namespace name, cluster UID, worker UID, authenticated
operator username and observed Namespace identity. The example approves adding
the missing apps owner label.

```json
{
  "consumer": "qual-fleet",
  "namespace": "qual-fleet-apps",
  "clusterUid": "00000000-0000-0000-0000-000000000001",
  "workerUid": "00000000-0000-0000-0000-000000000002",
  "operator": "namespace-installer",
  "expected": {
    "uid": "00000000-0000-0000-0000-000000000003",
    "resourceVersion": "61",
    "managedBy": null
  }
}
```

Set `expected` to `null` only for an approved absent releases Namespace. For an
already owned Namespace, set `expected.managedBy` to the consumer and use the
reviewed UID and resource version. A match produces a receipt without writing.
The command checks the exact target incarnation and authenticated operator before
observing the selected Namespace. It creates releases if approved absent, and it
adds only a missing apps owner label with server-side UID and resource-version
checks. A replacement, conflicting owner, unexpected presence or absence, stale
version, or API failure stops the procedure. Verify current state with the owner
and obtain fresh approval before retrying. Keep the original receipt privately.

```sh
pnpm --silent minimal-demo:argo:reconcile-namespace --execute \
  --confirm-target "$TARGET" --state-root "$STATE_ROOT" \
  --request "$PREPARATION/namespace-request.json" > "$PREPARATION/namespace-receipt.json"
```

## Preview the exact provider input

From the reviewed provider checkout pinned in the operator book, run
`make delegated-argo-asset-check`. Use the same selected consumer, Docker context,
state root and HTTPS port established at cold bootstrap. Pass the rendered file
without editing it. The preview reports the delegation digest, reviewed worker
images and `execution: not-performed`.

```sh
uv run --locked --offline python -m scripts.minimal_argo install \
  --consumer "$CONSUMER" --docker-context "$DOCKER_CONTEXT" --state-root "$STATE_ROOT" \
  --https-port "$HTTPS_PORT" --delegation "$PREPARATION/argo-delegation.json"
```

Review the preview before any provider preparation or lifecycle mutation. Follow
[the pinned provider lifecycle guide][lifecycle] for separate authorizations,
controller image staging, install, status and recovery.

[namespace-gate]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/minimal-delegation.md
[provider-contract]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/delegated-argo.md#namespace-and-ownership-contract
[lifecycle]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/minimal-argo-lifecycle.md
