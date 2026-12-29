# Go manifest verification candidate (#217)

**TL;DR** Offline development only. No successful receipt or activation.

The first FleetIQ Go CLI is a development candidate for `verify manifests`.
The full qualification remains unavailable. The command exits nonzero and does
not produce the successful manifest receipt until all native, policy and fixture
checks have been ported and independently qualified.

## Tooling decision

The module uses Go 1.27.3 on Linux amd64. YAML document decoding uses the pinned
Go YAML v3 dependency with duplicate-key rejection. Existing chart, composition
and tool-lock declarations remain the source of truth. The candidate embeds the
reviewed preview declarations and lock at build time. It stages that data in
private temporary directories with no source checkout dependency. The existing
binary and schema pins remain in force.

The intended installed command is `fleetiq-deploy verify manifests`. A reviewed
staged cache at `manifest-tools` beside the installed executable is the default.
An explicit `--tools-dir ABSOLUTE_PATH` chooses a different staged cache. The
verification route does not acquire remote assets or activate resources. It uses
D1's all-or-nothing verified snapshots, with a 256 MiB per-binary, 16 MiB per-schema
and 1 GiB aggregate cap. The selected Linux amd64 declaration contains four tools
and twenty schemas. The D1 adapter validates cache-root custody and reverifies
every selected member on every invocation, regardless of earlier success.

After verification, `OpenToolset` copies snapshots to private absolute execution
paths and checks schema references before any version probe. Version arguments
are pinned. D2 enforces each invocation's 120-second and 16 MiB output caps,
process-group cleanup, cancellation, strict JSON decoding and redacted errors.
A parent deadline covers the complete operation. No ambient credentials, PATH
fallback, plugin search or remote schema location is supplied. D1 and D2 were
reviewed together in SDK PR #41. The module uses commit
`10c86200e4caa3615b39563f412339d7c0f9a387`.

The preview renderer stages the two existing charts and exact local compositions,
requests real Helm lint/template, Kustomize and Kubeconform operations, and
preserves the six ordinary and three analytics states. It checks every schema
result, exact resource inventory, bootstrap ownership/retention/quota policy,
workload roles, database, ingress, exact preview routes and replacement quota headroom. There is
additional product policy in the original gate. A candidate measurement cannot
establish full manifest qualification.

The preview policy counts whole millicores and MiB, checks both worker roles
and reads the Alertmanager image from the existing product lock. It refuses
external chart references before rendering and ambiguous JSON before use.

## Offline qualification

Download the public URLs from `tools/manifests/tools.lock.json` into a separate
source directory. Name archives after the tool key and schema sources after
`file`, including both unmodified CRD YAML sources. Stage to a new directory
under a trusted parent. The staging command verifies archive and executable
digests and both CRD and extracted schema digests.

```sh
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
go run ./cmd/stage-manifests "$SOURCES" "$CACHE"
FLEETIQ_MANIFEST_TOOLS="$CACHE" go test -tags=native -count=1 -v ./internal/manifests
```

Use absolute paths. The native tests require the staged cache and mutate
only private copies. The candidate reports partial progress on stderr.

## Gate migration

The current `tools/manifests/check.mjs`, `tools/verify.mjs`, `tools/releases/qualify.mjs`
and publisher paths define the supported receipt and caller boundaries. Their
frozen implementations remain migration evidence during this hold. For cutover:

- Independently qualify ordinary and analytics policy. Finish scoped data identities,
  and specialist cross-resource routes. Retain the existing negative cases.
- Port the minimal-demo network and probe phases, Argo namespaces, data and
  rebuild carrier/observer/owner scenarios (including real Conftest), worker
  phases, projection observer/reader/admission controls, and workload database
  grant and upgrade workflows. Preserve exact inventory and refusal cases.
- Replace procedural legacy probe content and tests before shipping the complete
  candidate. The current preview data bundle excludes the scripted projection-reader template and its
  recovery executable and refuses nonempty projection selections. The chart's projection-specific render must be ported
  before claiming that fixture's coverage.
- Retain the D1 and D2 adapters at the `CheckCandidate` entry point.
  Add native valid and refusal fixtures from the existing inventory, including
  warm alterations, links, schema references, no missed render, version mismatch,
  no redacted diagnostic leakage, and temporary cleanup. Repeat with the installed
  artifact under `GOWORK=off`, using only staged approved prerequisites.
- Preserve the successful manifest JSON shape from `check.mjs`, including bootstrap,
  Kubernetes and tool versions, every state and specialist measurement, and
  `activation: not-performed`. Reconcile the complete verification receipt and
  source fingerprint with the existing catalogue before switching any caller.
- Switch the manifest invocations from `verify.mjs` and release qualification in
  the same reviewed cutover. The PR structural and package jobs and their reviewed
  CI renderer must use the equivalent Go checks. Manual publication is separate
  and remains subject to its own authorization and migration. Go code must not
  invoke the former runner as a fallback.

All ten verification groups in `tools/verification-catalogue.mjs` retain these
conditions. Only the manifest sensor is in #217's scope.

| Group | Guarantees that remain required |
| --- | --- |
| structural | Toolchain, harness, style, policy, manifests, release contracts, secrets, dependency advisories |
| manifests | Toolchain, policy, complete offline manifest sensor |
| packages | Toolchain, policy, release contracts, real owned-registry OCI package proof |
| packages-kubernetes | Toolchain, policy, release contracts, manifests, opt-in Kubernetes OCI qualification |
| docker | Toolchain, policy, installation, analytics routing, demo lifecycle and cleanup |
| product | Toolchain, policy, installed authenticated product including browser/OIDC evidence |
| product-keycloak | Toolchain, policy, real Keycloak product refresh |
| simulator | Toolchain, policy, installed simulator proof |
| development | Toolchain, policy, development reload |
| acceptance | All checks enumerated by the existing acceptance catalogue, with complete unchanged-source evidence |

The existing pull-request workflow triggers legacy interpreter tooling even for
this Go-only change. Preserve the required checks. Keep
the PR unopened until the equivalent checks and their invocation path are
reviewed. A draft PR would also trigger that workflow. Missing native inputs or
unrun cases remain incomplete qualification. Do not publish, deploy, activate
or advance an existing consumer pin from a candidate result.

Before activation, rollback consists of withdrawing the offline candidate. Any
later activation needs an independently qualified compatible Go predecessor or
an explicit recovery decision. No replay of earlier mutations is provided.
