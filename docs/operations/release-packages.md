# Immutable release packages and admission

## TL;DR

Run `pnpm check` and `pnpm packages:check` before merging package/contract changes.
The second command needs Linux Docker and pinned native manifest tools.
Publication is a maintainer-only manual main workflow. It publishes OCI artifacts;
it never selects an environment, moves an activation branch or deploys anything.
Candidates and promotion requests have separate contracts and independent review,
provenance and live-admission requirements.

## Opt-in local OCI qualification

Use the prepared `fleetiq-oci-local` handoff, the pinned `kubectl` version
from the manifest tool lock, and a clean reviewed checkout. Use the
handoff's private scoped kubeconfig for context `kind-fleetiq-oci-local`.
That caller needs exact reads of `kube-system` and `oci-qualification`,
Job create/get/delete, ConfigMap create/get, and Pod list in the Restricted
qualification namespace. Use its approved pull repository for the exact
[AMD64 verifier digest](../../charts/fleetiq-oci-qualification-draft/verifier-image.json).

```bash
pnpm verify packages-kubernetes \
  --kubeconfig "$QUALIFICATION_KUBECONFIG" \
  --cluster-uid "$QUALIFICATION_CLUSTER_UID" \
  --namespace-uid "$QUALIFICATION_NAMESPACE_UID" \
  --verifier-image "$QUALIFICATION_VERIFIER_IMAGE"
```

Supply the absolute kubeconfig path, both UIDs, and the complete
`repository@sha256:…` reference from the reviewed handoff. A successful
run prints `oci-packages-kubernetes: passed` and a receipt path under
`target/oci-qualification-runs/`. Inspect the input digest, all six OCI
checks, artifact hashes and confirmed cleanup there. An incomplete receipt
and a nonzero exit indicate failure. If immediate cleanup is unconfirmed,
the Job deadline and TTL bound abandoned runs.

Compare with `pnpm packages:check` on the same revision and trusted base.
Match source fingerprints, manifest qualification digests and the check
outcomes. Each fixture records its own archive and OCI digests. Helm
archive timestamps and fixture addresses can differ across runs. The
Docker gate remains authoritative for verification and publication.
Docker-free qualification is tracked in [#161](https://github.com/stanimirivanov/fleetiq-deploy/issues/161).

## Package publication

After merge, an administrator/maintainer may dispatch `publish-release.yml` with
the exact **current main SHA**. Initiating and rerun actors must both currently
have maintain/admin permission. The source must be a merged same-repository PR;
the latest authoritative PR CI must have passed on a checkout whose tree equals
the merged source. The CI run title records the tested merge checkout SHA.

Publication uses a detached exact-source checkout. Release-boundary verification
resolves the fetched `refs/remotes/origin/main` once to an ancestor commit; it
requires no local `main` branch. An explicit trusted `FLEETIQ_BASE_SHA` remains
supported. Missing or unrelated bases fail with fetch/base guidance, without a
`HEAD` fallback. Candidate activation restrictions apply to untracked, staged
and committed changes against the resolved base.

The read-only authorization job has no registry-write permission. Its dependent
publisher reruns structural and real OCI qualification, checks clean source and
exact successful source-bound receipts, then repeats authorization before pushing.
Its job token can write packages, but cannot write repository contents or promote
an environment. Authentication lives in a private temporary Helm registry file,
removed in `finally`; global Docker/Helm credential stores are untouched.

Three OCI Helm artifacts are published beneath
`ghcr.io/stanimirivanov/fleetiq-deploy`:

- `fleetiq-runtime`: backend and static edge chart.
- `fleetiq-data`: retained CloudNativePG data chart.
- `fleetiq-release`: metadata-only chart containing `release.json`, the package
  BOM. It renders zero Kubernetes objects and has no install/migration hooks.

Versions are `0.1.0-r<SHA>.run<RUN>.attempt<ATTEMPT>`. An existing discovery tag or
an ambiguous absence check aborts. Every package is pulled by OCI digest, its
archive hash compared and rendering checked against reviewed source. The BOM
records chart OCI/archive hashes, source, tool-lock hash and qualification hash.
The enclosing package digest is recorded externally in the publication receipt.
Helm 4.3.1 is the pinned OCI renderer; no additional uploader is needed.

An interrupted publication may leave unselected artifacts. There is no atomic
multi-chart transaction and no deletion/rollback of published packages. Rerun
with a new GitHub attempt; success is recorded only after every read-back passes.
Registry administrators can still retag/delete artifacts: digest selection and
live verification detect unavailable/changed inputs, while retention controls
must be configured externally. Tags never grant promotion authority.

Reports are retained as `release-package-reports-<run>-<attempt>` for 90 days:
`publication.json`, `package-bom.json` and `qualification.json`. Publication is
independent of a full release BOM. A full BOM needs actual D02/D03 image receipts
and qualified provider/tool/template inputs; no accepted release is fabricated.

## Canonical UI producer after the repository rename

Current UI source and image identities are `stanimirivanov/fleetiq-ui` and
`ghcr.io/stanimirivanov/fleetiq-ui@sha256:...`. The `ux` release role and existing
record formats remain stable; they are not aliases permitting arbitrary producer
repositories. Closed schemas and runtime verification reject the former
`fleetiq-ux` source, image and mixed identities for new selections.

Historical receipts and the previously published old-name digest remain unchanged
in the D06 readiness record. GitHub repository redirects do not rewrite OCI labels,
BuildKit provenance or source-bound receipts. Do not broaden redirect handling,
retag old bytes or edit reports to make them pass current producer checks.

Merge [UI issue 76](https://github.com/stanimirivanov/fleetiq-ui/issues/76) and
[deployment issue 19](https://github.com/stanimirivanov/fleetiq-deploy/issues/19),
then publish the exact eligible merged UI main source using the existing manual
workflow. Resolve its actual run/attempt/digests and rebuild the inert release BOM;
repeat full artifact verification before any candidate admission. This rename PR
publishes no image/package and changes no active environment selection.

## Full release and producer verification

Use the [release contracts](../../contracts/releases/README.md). For a real full
release BOM, run:

```bash
pnpm releases:verify-artifacts <release-bom.json>
```

Provide `FLEETIQ_SOURCE_READ_TOKEN` through the process environment with
**contents:read, actions:read and pull requests:read** on all three producer
repositories. This is broader than the existing Compose contents-only credential;
configure it explicitly when verifying actual releases. Never put it in commands
or issue bodies. Private GHCR reads need granted package access and environment
variables `FLEETIQ_REGISTRY_ACTOR`/`FLEETIQ_REGISTRY_READ_TOKEN`. Public packages
can be read anonymously. These are read credentials, not promotion credentials.

Verification checks the exact successful manual main publisher workflow/run/attempt,
current maintainer identities, merged source review, GitHub artifact digest,
bounded in-memory ZIP reports, receipt/qualification hashes and live OCI manifests.
Archive limits are 128 MiB compressed, 256 MiB expanded and fewer than 32 MiB
per JSON report, matching the producers' individual report boundary.
UX uploads both original qualification and publication report directories. Only
`<trusted-run>-<trusted-attempt>/` supplies its accepted reports. The directory is
derived from the independently selected publication identity, never an arbitrary
candidate path. Every archive member still undergoes path/type/expansion checks;
missing directories, nested selected reports and duplicate selected names fail.
There is no fallback to qualification or another attempt. Backend/package archives
retain their existing unique-basename rule.
Runtime config must name the selected producer/revision; the backend migration
inventory must match published qualification bytes. Package archive/BOM hashes
must match the publication receipt. Candidate fields cannot supply this evidence.
BuildKit provenance is not described as a signed identity attestation.
Blob redirects are limited to GitHub's documented package storage host and receive
no forwarded registry credential; see [GitHub network requirements](https://docs.github.com/en/actions/reference/runners/github-hosted-runners).

Reports remain under ignored `target/release-evidence/<bom-hash>/run-*`.
A fully successful run prints the repository-relative path to
`artifact-verification.json`. Retain that file with its sibling producer reports,
which preserve the publisher's exact bytes. Copy the digest-bound evidence into
the future durable release store before producer artifact expiry (UX currently
retains reports for seven days). This directory is not the durable environment ledger.
Expired/missing GitHub evidence fails closed; no offline trust bypass exists.

## Configure local GHCR read access

Use a GitHub **personal access token (classic)** with `read:packages`, issued by
an account with access to the selected private packages. GitHub documents this
requirement in its [Container registry authentication guide](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry).
A repository contents-only fine-grained token is not a GHCR credential.

Set the actor and token in the terminal that will run verification. Prompt for
the secret instead of typing it into a command or storing it in Git:

```bash
export FLEETIQ_REGISTRY_ACTOR='stanimirivanov'
read -r -s -p 'GHCR read token: ' FLEETIQ_REGISTRY_READ_TOKEN
printf '\n'
export FLEETIQ_REGISTRY_READ_TOKEN
pnpm releases:verify-artifacts <release-bom.json>
```

`FLEETIQ_SOURCE_READ_TOKEN` is separately required for the private GitHub producer
APIs described above. Do not reuse a registry-only token for those APIs unless it
also has the required source permissions. Never echo either variable.

Process variables reach only that terminal and subsequently launched child
processes; setting them in another terminal does not update an already-running
agent. Remove the registry token after verification:

```bash
unset FLEETIQ_REGISTRY_READ_TOKEN
unset FLEETIQ_REGISTRY_ACTOR
```

Alternatively, an operator using the existing GitHub CLI credential may add its
package-read scope with `gh auth refresh --hostname github.com --scopes read:packages`
and complete browser authorization. The CLI credential remains in its own store;
it does not automatically populate the verifier's environment variables. Approved
local orchestration can pass it in child memory without printing or writing it.
Do not change global Docker credentials merely to run artifact verification.

## Candidate and promotion admission

For offline review use the [installed Go candidate verifier](../development/go-candidate-readback.md).
Its report cannot replace live readback.

During candidate preparation, use `pnpm releases:verify-artifacts` for the
reviewed release BOM and
[protected-source readback](argo-source-graphs.md#prepare-and-verify-a-source)
for the reviewed phase commit. Both commands report the saved receipt path
on success. Review those receipts alongside the exact release and phase
selection before proposing the inert candidate. The tests use two synthetic
protocol inputs. One uses minimal phase manifests and a BOM without a workflow
template. The other adds a runtime policy object and a synthetic template
reference. Both exercise receipt retention and refusal of corrupted bytes,
unapproved producer sources and changed or unlocked refs.

Live parity for the reviewed ordinary deployment and scoped database workflow,
and migration of their callers and receipt consumers, remain deferred until the
registered protected ref exists and current reviewed UI producer reports are
available. The registered ref is absent and the reviewed UI reports have expired.

`pnpm releases:check` checks schemas and candidate/active Git boundaries. It does
not establish live eligibility. `admitCandidate` also requires adapter-obtained
cluster incarnation, current receipt, reviewed phase commits/trees, exact
producer/input verification, clean reviewed selection and bounded validity.
Installation needs an observed empty target. Upgrade needs a current receipt and
reviewed maintenance. Policy records that backup is required; its actual receipt
is produced after drain, rather than invented in a pre-execution candidate.

`admitPromotion` requires an eligible candidate, separate registered release
principal, owned release lease, exact protected activation ref and expected/current
Git revision, and the next pre-reviewed phase commit. A new request ID cannot
inherit completed phases. Continuation requires the same active request, candidate,
principal and completed phase prefix; a completed/foreign request cannot replay.
Maintenance may precede drain. Migration requires verified drain for an upgrade,
a verified backup receipt and separate irreversible approval; activation cannot
skip migration. It returns a proposed CAS, never writes it. Recovery-required
state blocks normal promotion; recovery needs the later dedicated path.

Exported admission functions are contract boundaries, not authentication systems:
context must come from registered trusted adapters, never user JSON. D06 supplies
live cluster/current-receipt/empty-target observations; D07 supplies backup proofs;
D08 supplies workflow authority, protected phase promotion and durable replay
tracking. Until then, no CLI claims live admission or deployment success.
Workflow execution needs a real template; guided contracts allow null until D08.

## Deterministic gates and external controls

Structural CI checks schemas, candidate/active separation and adversarial fixtures
on Linux. A read-only Linux PR job uses a UUID-owned, loopback-only,
digest-pinned registry with bounded resources. It pushes/pulls charts and the
release envelope, compares renders, rejects missing objects/existing tags,
moves the discovery tags for X to a second package Y with different rendered
content, and prepares X again with an empty Helm content cache. It compares
the exact rendered files to reviewed X and refuses Y's reviewed payload.
Removing X's selected runtime manifest then refuses preparation while Y can
still be prepared. Owned cleanup is mandatory.

The structural gate also invokes the supported `verify-artifacts` CLI with a
persisted release BOM and fixture GitHub and registry responses. It checks the
retained inventory bytes and records the actual manifest requests. After the
selected chart disappears, the verifier must refuse without a discovery-tag
lookup or successful receipt, while Y still verifies. The separate `verify-sources`
CLI fixtures independently refuse a changed protected revision and a modified
phase blob. These checks do not publish to GHCR or contact a cluster.

No Argo Application/ApplicationSet is accepted yet. D06 must register and validate
the real source graph against protected `environments/<environment>/active` refs;
main/candidate tracking and arbitrary revision overrides are forbidden. Workload
charts cannot create Argo source graphs. This temporary guard is not evidence
that provider onboarding has happened.

Owner-managed prerequisites remain unverified: required PR checks/reviews,
protected main/activation refs, separate activation principal, package permissions
and retention, producer read permissions and durable evidence storage. D05 does
not change these settings, dispatch publication, register a provider or deploy.
