# Prepare minimal-demo Argo delegation

## TL;DR

Render the reviewed apps and releases Namespace declarations and the separate
provider delegation JSON offline. Reconcile only the two named Namespaces
through an Infrastructure-approved namespace bootstrap operator. Pass the
original rendered delegation file to the pinned provider preview and lifecycle
actions.

## Review and render

Use this procedure after the provider's [namespace delegation gate][namespace-gate]
on the owned disposable minimal-demo target. The gate creates the apps Namespace
with the selected consumer label and baseline Pod Security labels. The FleetIQ
Argo render adds the composition and owner labels and retention annotation to
that declaration. The FleetIQ network render continues to produce its apps,
data and demo-support declarations.

| Value | Producer |
| --- | --- |
| Consumer and exact WorkflowTemplate name | Separately reviewed selection for this run |
| Apps Namespace and its baseline workload labels | Provider namespace delegation gate |
| Apps composition and retention | FleetIQ private network composition sets `app.kubernetes.io/part-of=fleetiq` and `argocd.argoproj.io/sync-options=Prune=false,Delete=false` |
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
and self-contained credentials for the approved bootstrap operator. Before
each namespace write, privately match the dedicated context, API endpoint and
CA to kind's configuration for the original owned target. Check the live
`kube-system` Namespace UID and worker Node UID against that attempt's
bootstrap and staging records. Inspect the exact apps or releases Namespace
by name. Record its UID, `metadata.resourceVersion`, consumer label and owner
label. For apps, also record the baseline Pod Security policy, the
`app.kubernetes.io/part-of` label and the `argocd.argoproj.io/sync-options`
annotation, including their absence where applicable. For releases absence,
record the confirmed absence instead.

Prepare one 0600 request per Namespace. Replace the illustrative values with the
reviewed consumer, exact Namespace name, cluster UID, worker UID, authenticated
operator username and observed Namespace identity. Use the example below when
the passing delegation gate created apps for this attempt and the three FleetIQ
metadata keys are absent. Review the namespace against the gate and the rendered
FleetIQ declaration before approving this request.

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
    "managedBy": null,
    "providerBaseline": true
  }
}
```

For the approved provider baseline, the command adds the exact FleetIQ
composition, retention and owner metadata in a single patch after the server
checks the reviewed UID and resource version. The provider labels and unrelated
metadata are preserved. If apps already has the rendered composition and
retention and only ownership is missing, omit `providerBaseline` and keep
`managedBy` set to `null` to approve only the owner label.

Set `expected` to `null` only for an approved absent releases Namespace. For an
already owned Namespace, omit `providerBaseline`, set `expected.managedBy` to the
consumer and use the reviewed UID and resource version. A match produces a
receipt without writing. The command checks the exact target incarnation and
authenticated operator before observing the selected Namespace. A replacement,
conflicting metadata, unexpected presence or absence, stale version, or API
failure stops the procedure. Verify current state with the owner and obtain
fresh approval before retrying. Keep the original receipt privately.

```sh
pnpm --silent minimal-demo:argo:reconcile-namespace --execute \
  --confirm-target "$TARGET" --state-root "$STATE_ROOT" \
  --request "$PREPARATION/namespace-request.json" > "$PREPARATION/namespace-receipt.json"
```

## Preview the exact provider input

From the original bootstrap and gate checkout at
`db9f01b7db30a4a72581781af35c04f38f9a1ec7`, run
`make delegated-argo-asset-check`. Use the same selected consumer, Docker context,
state root and HTTPS port established at cold bootstrap. Pass the rendered file
without editing it. The preview reports the delegation digest, reviewed worker
images and `execution: not-performed`.

```sh
uv run --locked --offline python -m scripts.minimal_argo install \
  --consumer "$CONSUMER" --docker-context "$DOCKER_CONTEXT" --state-root "$STATE_ROOT" \
  --https-port "$HTTPS_PORT" --delegation "$PREPARATION/argo-delegation.json"
```

Review the preview and retain its exact `requiredWorkerImages` inventory. Use
[the pinned phase staging procedure][staging] from the coordination checkout
for the separately approved Argo image staging. Run install, initial resume,
status and recovery from the original gate checkout under
[the pinned provider lifecycle procedure][lifecycle].

[namespace-gate]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/minimal-delegation.md
[provider-contract]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/delegated-argo.md#namespace-and-ownership-contract
[lifecycle]: https://github.com/stanimirivanov/k8s-infrastructure/blob/db9f01b7db30a4a72581781af35c04f38f9a1ec7/docs/minimal-argo-lifecycle.md
[staging]: https://github.com/stanimirivanov/k8s-infrastructure/blob/4d7b0b10d2f7e674324cf57675c71d4a663163ab/docs/minimal-preparation.md#stage-reviewed-images
