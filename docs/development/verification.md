# Verification and evidence

## TL;DR

Run `pnpm check` and, after `pnpm local build`, `pnpm qualify` and `pnpm qualify:product`.
For focused offline manifest qualification, install the pinned prerequisites with
`pnpm manifests:install` and run `pnpm verify manifests`.
`pnpm installation:check` is the focused, offline D06 namespace/bootstrap gate;
its sensor also runs inside the existing manifests check.
A focused pass is not a complete acceptance pass. Missing prerequisites, failed
commands, changed source bytes or failed cleanup produce a nonzero exit.

## Guides and sensors

| Intent | Deterministic sensor |
| --- | --- |
| Exact source/base/tool versions | Artifact lock validation, Git checkout and image/OCI-label inspection |
| Private backend and database | Rendered Compose policy plus actual container port inspection |
| Restricted application containers | Rendered UID, read-only, capabilities, security options and bind-mount policy |
| HTTPS and routing | Trusted/untrusted/wrong-host TLS probes, SPA/API/static assertions |
| No silent identity downgrade | Complete config checks, entrypoint validation and explicit reset override |
| Cookie/Origin/Host/no-store | Synthetic upstream through the real HTTPS edge, then restored real backend |
| Device-to-browser acceptance | Separate product inventory, real OIDC/TCP/worker/browser flow, map disposal, analytics-to-receiver recovery and mandatory owned cleanup |
| Owned cleanup | Context, owner labels, project names and post-cleanup resource inventory |
| Durable restart | Database marker and public CA comparison after service restart |
| No secret exemptions | Pinned Gitleaks across candidate files, index and incoming history; allow comments ignored |
| CI does not omit checks | Exact reviewed workflow renderer plus mutation fixtures |
| Formatting and dependency policy | Biome CI, frozen lock install and pnpm advisory audit |
| Bootstrap intent is not ownership | Native Kustomize/strict schemas for exactly three namespace/quota pairs; closed ownership/Pod Security/retention/quota policy, with no live execution or adoption claim |
| Kubernetes package fitness | Real Helm/Kustomize rendering, pinned local Kubeconform schemas and parsed manifest policy with rejection fixtures |
| Immutable publication | Pinned Helm OCI push/pull/render in an owned registry, exact archive/manifest hashes, missing/retag/overwrite rejection |
| Candidate is not activation | Closed Ajv contracts, active-path rejection, registered protected-ref Argo source-graph checks and independent admission-context fixtures |

The executable catalogue is in `tools/verification-catalogue.mjs`. Groups are structural, manifests,
packages, docker, product, simulator, development and acceptance. The opt-in
`packages-kubernetes` group has a separate local receipt path and follows the
[package qualification guide](../operations/release-packages.md#opt-in-local-oci-qualification).
Reports include group/check outcomes, source fingerprints,
Git head and timestamps. Docker measurements name the real images and checks,
but contain no raw command output, cookies, provider subjects or configuration.
All acceptance requires unchanged candidate file bytes before/after execution.

The secret sensor scans isolated worktree/index snapshots plus incoming Git
history. CI supplies the event's ancestor base SHA; local checks scan all history
when no base is supplied. Gitleaks ignore files and per-line allow directives
cannot silently bypass scanning. Missing scanners fail closed.

## Scoped workload database manifests

The deployment maintainers own the
[offline workload database sensor](../../harness/manifests/workload-database-check.mjs).
Run `pnpm verify manifests` and inspect the `manifests` check in its
`.verification/` receipt. On success, `workloadDatabase` records the selected
workload and phase counts.

If tools or schemas are missing or fail checksum verification, rerun
`pnpm manifests:install`. For chart or role failures, check the selected
workloads, maintenance phase, and role flags against the
[identity contract](../operations/workload-database-identities.md). For workflow
failures, check the rendered example against the checked-in SQL, immutable
ConfigMaps, and reviewed step order in that same guide.

The same manifest gate runs the [rebuild carrier and route policy](../../harness/manifests/rebuild-current.rego)
with pinned Conftest. It checks both the plain and registered Helm carriers
against their approved inputs and paired Cilium policies. Each carrier holds
only `operation.json`. The registered fixture checks the target identity,
observer and launch window together. The gate also checks the two opt-in
database phases for exact roles and HBA admission. The owner execution fixture
composes both versioned templates with immutable reviewed inputs and SQL. It
checks their single psql entrypoints, bounded Workflow and Pod deadlines, leaf mutexes,
reviewed SQL projections and relative includes, and paired exact-attempt routes.
Native rejection fixtures cover unstaged inputs, wrong batches, unreviewed SQL
mounts, Workflow-level mutexes, additional execution and invalid route selections. Kubeconform validates each
approved render. Diagnose offline failures against the [rebuild pilot guide](../operations/minimal-demo-rebuild-current-pilot.md).

## Limits and review

Repository-owned policy can be changed by a PR. It cannot prove its own
independence; configure required checks/reviews externally. These settings and
the CI source-read secret are owner-managed and unverified by this repository.

The product group separately requires real HTTPS/OIDC sign-in, CSRF and tenant
isolation, TCP-to-property evidence, browser live recovery, correction and owned
cleanup. See [installed qualification](../operations/installed-product-qualification.md).
Infrastructure receipts still cannot attest authenticated acceptance. Neither
proves production restore, throughput, availability, image vulnerability SBOM
analysis or full build reproducibility.

Run behavioral fixtures with `pnpm test`. Test-file concurrency is bounded to two
so native renderers, scanners and loopback Git fixtures do not exhaust the host;
all assertions and existing deadlines remain required. They include policy mutation tests;
installation behavior is exercised against Docker by the docker group.
Linux structural CI and infrastructure CI use the same runner.

## Native Compose restart experiment

For [#147](https://github.com/stanimirivanov/fleetiq-deploy/issues/147), the
disposable fixture ran the following commands with Compose 5.5.1 and the
rendered base recipe. The fixture supplied a controlled HTTPS issuer and bound
only its public trust certificate into the reviewed backend.

```bash
COMPOSE_DISABLE_ENV_FILE=1 docker --context "$context" compose \
  --project-name "$project" --file "$applied" --dry-run restart
COMPOSE_DISABLE_ENV_FILE=1 docker --context "$context" compose \
  --project-name "$project" --file "$applied" restart
```

Dry-run reported `Restarting` and `Started` for each service and left start
times and volumes unchanged. The clean restart retained all three container
IDs, the PostgreSQL marker and volume, and the edge's certificate volume and
public CA SHA-256 fingerprint. The fixture paused PostgreSQL to hold the restart
in flight. The client exited 130 on SIGINT after the engine sent PostgreSQL
its stop signal. The fixture released PostgreSQL and waited for the engine to
settle. Repeating the native command recovered readiness, the marker, the same
CA and a fresh authenticated OIDC session over trusted HTTPS.
Owned cleanup removed the test installation and left the independent canary
container and volume intact.

The same fixture demonstrated that the native command restarts a same-project
and same-service container with a foreign owner and different config-hash
label. The command also accepted an alternate context name for the same engine
and a recipe with changed identity settings. It restarted the containers with
their previous settings. An explicit context, project and recipe path cannot
bind these checks to execution. [Pinned Compose container selection](https://github.com/docker/compose/blob/v5.5.1/pkg/compose/containers.go#L69-L82)
· [Pinned restart behavior](https://github.com/docker/compose/blob/v5.5.1/pkg/compose/restart.go#L35-L58)

[ADR 0005](../adr/0005-base-restart.md) records the Go candidate decision.
The experiment above predates the installed command and supplies no live
acceptance for it. Run the following from the repository root with Go 1.27.3.

```bash
go build -trimpath -o target/tools/fleetiq-deploy ./cmd/fleetiq-deploy
go test -count=1 ./internal/cli ./internal/restart
FLEETIQ_TEST_COMPOSE="$HOME/.docker/cli-plugins/docker-compose" go test -count=1 -tags=composeoffline ./internal/restart
```

PR CI runs installed argument and missing-instance refusals, synthetic Docker
and Compose responses through the restart operation, and loopback TLS. The
additional tagged test verifies the pinned binary and renders without an engine.
For separate live qualification follow the [operator steps](../operations/local-installation.md#base-restart-and-interruption).
Record the exact inputs, operator time, interventions, before and after IDs,
start times, database marker, public CA fingerprint and authenticated HTTPS
session. Exercise changed context, daemon, ownership, stale overlay, an
interrupted restart and recovery. Require unchanged unrelated canaries after
owned cleanup. Missing checks or failed cleanup leave parity open.

The dispatcher remains supported. It checks the recorded context and daemon,
project resource ownership, and selected overlays. A base restart renders from
current settings and can apply those settings after restarting. The installation
gate exercises `pnpm local restart` and requires the explicit applied-overlay
refusal with unchanged pipeline container IDs and start times. The other lifecycle
operations remain tracked under [#123](https://github.com/stanimirivanov/fleetiq-deploy/issues/123).

## CI prerequisites and evidence recovery

pnpm 12 installs a native executable. Its exact pinned global installation must
run its own setup scripts. Bootstrap explicitly allows only `pnpm@12.10.0`
with npm's strict script policy; do not add `--ignore-scripts` to that bootstrap
command. This does not enable lifecycle scripts for application dependencies. The shared adapter discovers native PATH/adjacent npm executables
and JavaScript/Corepack entries without a shell; only an exact successful version
probe qualifies a launcher. Broken or mismatched launchers fail closed.

When a verification job starts, it finalizes metadata-only CI evidence even if
dependency installation, image transfer or source fetching fails. A success requires both successful preceding steps and a complete group receipt for the
current GitHub SHA, all inventoried checks passed, and equal source fingerprints.
A shell step returning zero without running verification cannot pass this gate.
The uploader explicitly includes hidden files for only `.verification/*.json`;
missing artifacts remain errors. Never widen that path to private installation
state, environment dumps or command logs.

### PR and full qualification

Every PR runs Harness (including native offline manifest and policy checks) and
an actual Helm OCI round trip. The selection job compares the checked-out GitHub
merge commit with its exact PR base. Documentation and Kubernetes-only changes
use those two receipts. The isolated development verifier and HMR inputs also
require development qualification. Compose, image pins, common tooling, workflow
and unclassified changes require all four live qualifiers. A mixed change uses
the broadest applicable route. The job summary records the route and why it was
selected. Use **Deployment verdict** as the status check for this workflow.
It requires both fast job receipts and any selected live receipts. Routine PRs
that only need offline receipts have a three-minute end-to-end target.

When live qualification is selected, CI builds the reviewed backend and edge
once. It transfers both Docker images and their inventory through the same-run
artifact. Each selected job fetches that artifact by ID and verifies its archive
SHA-256, checkout revision, image IDs and provenance labels against the reviewed
pins. Selected Docker, product, simulator and development jobs run in parallel.
A missing receipt, a failed selected job or a different image artifact fails the
verdict. The verification artifacts identify the exact qualified bytes.

Before deploying a demo, dispatch **Deployment verification** on `main` with
`source_revision` set to the exact reviewed main commit. The workflow rejects
other refs and mismatched commits and requires the complete live suite. Record
the passing run and its image inventory with the selected Compose candidate.
Use the independent Kubernetes rehearsal and its published-digest evidence for
the Kubernetes target.

The application source fetch and the development job's separate source-object
fetch need the owner-configured repository secret `FLEETIQ_SOURCE_READ_TOKEN`
with contents:read on both locked source repositories. The credential is
available only to those fetch steps. A missing prerequisite leaves verification
incomplete. See [installation](../operations/local-installation.md).

GitHub Actions use reviewed major tags. Runtime tools, images and application
source commits retain their exact version/digest pins. Change the authority in
`tools/ci.mjs` and render it together with the workflow; mutation tests protect
mandatory gates, major action versions and evidence collection.

The Docker group also inventories `demo-lifecycle`: the pinned simulator, normal
installation and real browser provisioning prove readiness ordering, retained
down/up state, foreign-owner/context rejection and owned reset with unrelated
resource canaries. It does not claim map/Inspect acceptance. Browser CA trust is
confined to disposable qualification state.

The Docker group also inventories analytics-routing: the pinned real Alertmanager
and a synthetic-only receiver exercise firing/resolved, unreachable router and
restart with owner-checked cleanup. No installed milestone outcome is implied.


## Published simulator acceptance

`pnpm qualify:simulator` is the separate `simulator` group. Its mandatory
`installed-simulator` check runs the reviewed producer through normal Compose,
real OIDC, projection, map-point selection and Inspect, then proves rejection of
an unknown identity, unchanged accepted data and owned cleanup. CI invokes this
same command and records `ci-simulator` evidence; a missing or incomplete receipt
cannot become a successful qualification. Existing Docker/product groups remain
mandatory. The same simulator check now stops the owned ingestion service,
captures a three-record offline backlog, and compares the private checkpoint,
identity and replay inputs across actual demo down/up. Resume must deliver every
source timestamp with exact authenticated history/provenance, and a completed
resume must leave accepted-message totals unchanged. The normal demo service
keeps its read-only input mount; only this disposable qualification adds an owned
writable replay directory, removed by reset. Private inputs, packet bytes and
checkpoints are never evidence artifacts.

Real idle/lifetime qualification additionally uses monotonic persistent playback:
three source captures 20 seconds apart, then 33 captures every 10 seconds through
320 seconds. One-second queue polling releases the first capture promptly; empty
ticks transmit nothing. It observes only established ingestion socket identities inside the
restricted producer namespace (no proxy, traffic capture or changed server limits).
For each timed producer only, the harness stops the owned replay worker and
checks that the same container resumes before browser history verification.
The live session sends its durable ACK before claiming the replay row. If the
recovery worker wins that claim, the live owner must close the socket. Isolating
these claims lets the probe measure TCP deadlines without that competing cause
of retirement. Normal playback, outage recovery and fault checks keep their
existing worker topology. The timing check makes no claim about concurrent
replay contention.
The idle case must witness closure after 15 seconds and a replacement; the lifetime
case must retain the original socket to the 300-second boundary before replacement.
In the lifetime case, a short empty observation can be bracketed by the same
socket identity within five seconds. A longer gap or a different socket within
that bracket fails acceptance. Early churn, accelerated playback, short runs
or missing ACK/history/checkpoint/cleanup evidence also fail. Timing diagnostics
report relative milliseconds. Socket identities remain transient. The extra
real-time qualification takes approximately six minutes.
No physical-device or broader simulator-scenario outcome is implied.


The browser fixture build runs
`node --test local/qualification/product/export-response.test.mjs local/qualification/product/inspect-response.test.mjs` against real
Chromium and synthetic loopback HTTP. It consumes an export receipt in the UI, crosses a
document lifecycle boundary, and verifies qualification without relying on an
evicted CDP response body or replaying the export PUT. Status, selected job,
download filename, coverage, row/byte limits and Parquet checks remain required.
The Inspect cases likewise evict hot/restored response bodies after UI consumption.
They require the exact same-origin request URL/status and an independent bounded
authenticated read of the immutable interpretation; the installed witness still
checks the selected route and rendered provenance. Wrong restore selection, denied
reads and different evidence fail. The Inspect action is never repeated.

## Explicit development qualification

SIM-PR20 has a separate `development` inventory. Prepare network-only reviewed
source objects with `pnpm development:sources`, build the normal artifacts, then
run `pnpm qualify:development`. This group cannot replace structural, Docker,
product or simulator acceptance. The full route runs each independently. No development
image changes the reviewed artifact lock or passes reviewed image admission.

The smoke requires absent `.local/dev-sources/ui` and `platform` directories.
It creates owned disposable clones, installs frozen UI dependencies without
source credentials, trusts the disposable public CA only inside Chromium, and
checks authenticated HTTPS, SSE, a real source edit through HMR without document
reload, logout, and sample/foreign-origin rejection. It then rebuilds the backend
and matching executors, preserves and resumes a pending producer queue, returns
to reviewed images, and proves owned cleanup. Existing developer clones are
never adopted or reset. See [developer reload](../operations/simulator-demo.md#explicit-unqualified-development-reload)
for manual preparation, recovery, and the source scanner ownership boundary.

## Installed simulator fault envelope

SIM-PR18 adds a qualification-only second registered device; normal demo startup
still creates one. The installed simulator gate requires all eight explicit fault
actions, a two-member/six-capture product fleet, a 12-login disconnect workload
alongside a healthy three-capture producer, and preflight queue-overflow rejection.
A shared start barrier coordinates the concurrent producers. All use the normal
restricted image and private ingress; qualification inputs are mounted read-only.

Fleet execution must report at most 64 KiB queued bytes, six queued records,
256 MiB process RSS, 64 sampled descriptors and five seconds of user+system CPU.
The two-member workload must reach two active client attempts; the neighbor uses
one slot alongside the disconnect producer. These are measured producer workload
bounds, not installed throughput or backend-resource guarantees. FD peaks are
sampled, and producer CPU excludes preparation as defined by the reviewed runtime.

Authenticated history must contain every required source timestamp and no output
from malformed, unregistered or before-write-disconnected records. Duplicates and
optional after-write acceptance remain explicitly allowed. Terminal ingestion
diagnostics require all persisted turns decoded: the pinned live executor rejects
bad input before enqueue, so no poisoned replay record is invented. Relative to
a measured fleet baseline, require eight registered handshakes and four valid data
turns, plus at most one valid after-write turn. The reconnect workload adds exactly
12 empty handshake turns and no decoded data; overflow adds no frames on either
device. The real browser opens each device's selected historical interpretation
in Inspect. Closed receipts/diagnostic
shapes reject private fields; public evidence contains fixed checks and numeric
resource peaks only. Every producer is owner-checked before removal, then the
parent lifecycle must reset its owned installation and retain unrelated resources.

## Opt-in Keycloak browser qualification

Run `pnpm verify product-keycloak` with the pinned tools and a local Linux
Docker daemon at the reviewed revision. The disposable Compose product fixture
uses the digests recorded in the verification evidence for the published
backend and edge, Keycloak, PostgreSQL and the Playwright base. It creates a
fresh FleetIQ realm, a confidential client with the exact HTTPS callback, and
an authorized browser session using the canonical HTTPS issuer and PKCE S256.
The fixture launches the published distroless backend image using an
interpreter staged from the pinned PostgreSQL image. The fixture launcher
reads secrets from scoped private mounts and starts the released executable.

The fixture captures a baseline for the exact synthetic property in that
session. It advances the disposable projection before the timed refresh. The
read-only refresh checks controlled terminal-Job evidence first, then requests
a fresh protected GET through the runner's private I/O and the original
browser session. The host passes the browser the time remaining before the
14.5-second evidence cutoff. The final 500 ms of the 15-second host budget are
reserved for returning the verdict. The fixture holds a successful protected
reply until after the host deadline before sending it over the private pipe.
The host reports verified execution and an unresolved projection with a timeout
reason. After discarding the correlated late reply, the host requests a fresh
protected GET for the original attempt and exact property through the same
browser session.
Routine PR tests exercise deadline expiry and reject replies for stale refreshes,
different attempts and different properties.

Verification evidence records the full host durations and separate verdicts for
the on-time, timed-out and recovery refreshes, the elapsed time until the host
discarded the late reply, and owned cleanup. Public phase files carry markers.
The session, credentials and snapshot stay private.

This Compose result qualifies the browser transport through Playwright and
the host refresh budget with controlled Job evidence. The routine operator
entry point still needs a connection to the operator's ordinary browser.
The installed writer fence and same-Job causal proof remain in
[#156](https://github.com/stanimirivanov/fleetiq-deploy/issues/156).
