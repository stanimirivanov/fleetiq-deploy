# Go manifest verification candidate (#217)

**TL;DR** Run the installed offline gate with reviewed local inputs. Exit 0
prints the manifest receipt. No execution of workloads or activation occurs.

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
workload roles, database, ingress, preview routes and replacement quota headroom.

The preview policy counts whole millicores and MiB, checks both worker roles
and reads the Alertmanager image from the existing product lock. It refuses
external chart references before rendering and ambiguous JSON before use.

## Offline qualification

Use `go run ./cmd/stage-manifests --download "$CACHE"` with network access
to stage the reviewed public prerequisites. For disconnected staging,
use a directory of already downloaded files as follows.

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
only private copies. The installed test builds with trimpath and VCS metadata
disabled, then runs from an empty directory with an adjacent private cache.
It compares every byte of the successful receipt, refuses changed files, an
external schema reference and links before tool staging, then requires the
same receipt after each restoration. The separate schema controls exercise
reference admission after digest verification with injected snapshots.

## Evidence boundaries

The branch workflow exercises the SDK, native previews, seven database phases,
four worker phases, five scoped renders, temporary routes, Conftest carrier
and route denials, owner and upgrade workflows, projection admission, demo
network composition, Argo namespaces and seven probe schema sets. Warm-cache
controls change a tool and a schema, substitute links, require zero native
calls on refusal and run again after restoring the original bytes.

The synthetic probe image has no installed implementation in this delivery.
Its manifests test schema shape only, as in the original gate. The installed
Go verifier passes the digest-checked historical recovery source to Helm as
inert chart data. It never invokes a reader or an interpreter. Both recovery
tenants, ordinary, stalled and copied-label fixtures contribute to ten reader
resources. Reviewer grants and four admit/retire pairs contribute another
50 authorization resources. For projected volumes it requires mode 0440 (decimal
288). A comparison copy of the CEL expression accounts for the previous YAML
reader decoding 0440 as decimal 440. The rendered policy is never rewritten.

The receipt follows the inventory of `tools/manifests/check.mjs`. Its seven
data fingerprints preserve source mapping order. Closed fixture comparisons
for projection and workflow resources use deterministic Go JSON. Review
changes to those inputs and their expected digests together. A missing case,
refused input or failed cleanup exits 1 with empty stdout. Success covers
only offline manifest verification. It grants no release or installation
authority.

## Gate migration

The current `tools/manifests/check.mjs`, `tools/verify.mjs`, `tools/releases/qualify.mjs`
and publisher paths define the supported receipt and caller boundaries. Their
frozen implementations remain migration evidence during this hold. For cutover:

- Preserve the successful manifest JSON shape from `check.mjs`, including bootstrap,
  Kubernetes and tool versions, every state and specialist measurement, and
  `activation: not-performed`. Reconcile the complete verification receipt and
  source fingerprint with the existing catalogue before switching any caller.
- Switch the manifest invocations from `verify.mjs` and release qualification in
  the same reviewed cutover. The PR structural and package jobs and their reviewed
  CI renderer must use the equivalent Go checks. Manual publication is separate
  and remains subject to its own authorization and migration. Go code must not
  invoke the former runner as a fallback.

### Recorded protected callers

Run `go test -count=1 -v ./internal/verification` offline. The replay uses
recorded Git output, file bytes and synthetic sensor and job responses.
It checks merge parents or exact main dispatch, group order, unchanged
source including the staged index, receipt ownership, job and evidence
upload results, and matrix artifact identity. Recorded image projections
check both reviewed IDs, tag resolutions, source labels, packaging and
archive digests. The caller must supply independently trusted observations.
The recorded verdict requires the exact selected matrix outputs and a common
source fingerprint across jobs. Each replay must match a verifier JSON record
and its CI summary, including ordered checks and completion times. The Harness
manifest measurement must compact to the reviewed declaration order. Package
measurements must report the matching prefixed qualification digest, two
charts, three artifact roles, a loopback envelope reference and successful
round-trip controls. Other sensor measurements remain opaque. The summary
lacks a revision and run ID. Before cutover, the receiver must independently
bind each pair to the same trusted run, attempt and job and verify the actual
artifacts. Never use a matching summary alone to authorize a PR or transfer.

No CI receipt is written. These tests establish caller decisions only.
They cannot qualify the underlying commands, filesystem custody, archive
transfer, source provenance, OCI round trips or installed workloads.

The package and acceptance groups require another manifest run inside
OCI qualification. The Kubernetes pilot rechecks the fingerprint before
submission. The installed stdout fixture includes LF. The package digest
uses the separate compact declaration order reconstructed from the frozen
sensor sources. Replay checks semantic equality and pins both byte streams.
Validate this reconstruction against approved historical package evidence
before cutover. Do not substitute a digest of sorted CLI output.

The root Go test checks source coverage for all three rendered charts,
including the separately staged reader files. Run it before trusting
a newly built binary. An installation alone cannot detect checkout files
omitted by embed directives.

The Go catalogue test compares every ordered sensor list to the existing
declaration. Go tests cover routing and receipt decisions. The issue-branch
workflow tests the offline candidate only. The existing PR workflow still
selects full qualification for Go and workflow changes, including source
access, application image transfer and four live qualifiers.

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

A draft triggers the same PR jobs. Keep required checks intact until the
equivalent Go runners and their invocation paths are qualified. Missing inputs
or unrun cases remain incomplete qualification.

Before activation, rollback consists of withdrawing the offline candidate. Any
later activation needs an independently qualified compatible Go predecessor or
an explicit recovery decision. No replay of earlier mutations is provided.
