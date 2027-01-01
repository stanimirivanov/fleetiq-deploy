# ADR 0005 · Guard an existing local base restart

## TL;DR

Restart only the existing three-service base when the reviewed Compose model and running service hashes still match. Apply configuration changes separately.

Accepted for offline implementation under [#123](https://github.com/stanimirivanov/fleetiq-deploy/issues/123).
Live parity and retirement remain open in [#147](https://github.com/stanimirivanov/fleetiq-deploy/issues/147).

## Decision

Keep [ADR 0001](0001-local-composition.md) for local composition. The Kubernetes
demo has separate ownership, release selection and recovery. No provider or
release authority follows from a successful local restart.

[Native restart](../development/verification.md#native-compose-restart-experiment)
accepted foreign owners and ignored changed settings. The installed command
compares pinned Compose output to the last applied base model and checks
service hashes against the original running containers. It refuses to apply
new settings. Only the pinned executable may restart those three services.
No up, recreation, pull, trust import, volume removal or implicit repair.

Preview binds the local target, owner, original start times, images, mounts,
networks, volume metadata, reviewed inputs, private file identities and public
CA. Execution rechecks before writing intent under an SDK directory lock.
The lock serializes Go callers only. Require exclusive control of the checkout,
Docker configuration, executable files, engine and project. Compose selects
by service at execution time and cannot atomically compare container IDs.
Docker administrators and the local account remain trusted.

On lost reply retain the intent. Recovery observes unchanged identities, later
starts for all three containers and trusted HTTPS readiness. It cannot attribute
a concurrent restart, establish a new browser session or prove database contents.
A crash before dispatch can also leave an unresolved intent. Preserve it for
manual investigation. Withdraw the candidate on discrepancy. Never clear a
pending action by switching to the old caller.

## Callers and removal gate

- [Operator guide](../operations/local-installation.md#base-restart-and-interruption)
  moves from one dispatcher invocation to preview and explicit execution,
  with one additional observation on interruption.
- FleetIQ #123 owns the temporary base route in `tools/local.mjs`.
  FleetIQ #125 owns `tools/qualify.mjs` and its applied pipeline refusal.
  Keep both until an authorized disposable trial proves parity, migrates the
  qualification caller and verifies the installed command with a second
  operator. Retire the duplicate base route then. No callers retired here.
- Individual PostgreSQL, worker and proxy restarts in qualification are
  fault injections. Archive restart and the other 21 local operations stay
  with #123. No change to source preparation, build, init, up, down, trust,
  bootstrap, disposal, overlays, simulator or development transitions.

## Addendum · offline initialization under #123

The [installed init candidate](../operations/local-installation.md#installed-init-candidate)
shares Docker selection and SDK process custody with restart. Lock the
checkout for creation because the instance does not yet exist. Hold the
staging directory lock across Linux no-replace rename and parent sync.
An existing destination always blocks creation. Recovery takes the same
instance lock as restart and refuses extra state, including restart intent.
Only the private receipt binds the unchanged file identities and contents.
Treat it as local crash evidence under exclusive control of the account,
checkout and Docker configuration.

FleetIQ #123 retains the dispatcher and #125 retains qualification until
authorized clean installation, interruption and second-operator evidence
permit caller migration. No startup or trust decision follows from init.

## Addendum · offline sources under #123

Use [installed sources](../operations/local-installation.md#installed-sources-candidate)
to populate a vacant source cache from two independently supplied bundles.
Git checks objects and checks out detached commits. The installed lock
selects those commits. The offline origin is a recorded association only.
Bundle provenance and private repository access require separate evidence.

Hold the checkout lock as for init. The cache is shared across instances.
This operation never enters instance directories or changes restart records.
Use a private staging directory and retain a receipt there before the first
no-replace rename. Preserving historical ux prevents replacing the entire
cache atomically. Recovery observes both trees, including Git metadata,
under the original checkout and staging locks. Require exclusive control of
the account, Git installation, inputs and checkout throughout. This covers
process interruption, without a power-loss durability claim for Git files.

FleetIQ #123 owns the sources dispatcher and #125 owns qualification until
authorized private-source parity, interruption and second-operator trials
permit migration. Retain both. No build, image or release authority follows.

## Addendum · offline first build under #123

[Installed build](../operations/local-installation.md#installed-build-candidate)
shares the sources observation, packaging digest, Docker selection and
restart image checks. Hold the checkout, local directory and instance
locks in that order. A restart journal blocks a first build. Treat local
receipts as crash evidence under the same exclusive custody as sources.
Recheck the full trees including ignored entries, bundles, packaging
and target before each load and before publishing the verified pair.

Use the default builder on the selected Unix endpoint with a fresh Docker
configuration per load. Avoid replacing tags. Require the Buildx config
digest and independent Docker inspection by ID. Keep intent, result hash
and create-once inventory separate so a lost reply can be observed without
loading again. No atomic Docker transaction, power-loss guarantee, private
acquisition, live builder parity or caller retirement is claimed.

## Addendum · offline first base startup under #123

[Installed first up](../operations/local-installation.md#installed-first-up-candidate)
takes the checkout, local and selected instance locks in build order.
Init now also binds the original owner and database password independently
of later OIDC edits. Earlier receipts support unchanged init recovery only.
Never upgrade an earlier receipt by adopting current files.

Recheck installed build recovery, local PostgreSQL ID, pinned render and
empty project before dispatch. Keep intent and the rendered recipe for
future down even on failure. Compose cannot atomically reserve the project.
Require exclusive custody throughout. A lost reply permits observation of
the exact healthy inventory under that assumption. It cannot establish
causation. A completed receipt also binds resource identities and starts.
Keep restart blocked during uncertainty. No pull, rebuild, recreation,
CA export, trust change, live qualification or retirement follows.

## Addendum · offline public CA export under #123

[Installed trust](../operations/local-installation.md#installed-public-ca-export-candidate)
shares first up's locks and completed selection. The startup snapshot
already binds the edge ID. Pass that exact ID to Docker without changing
the serialized snapshot. Accept one bounded public certificate from the
fixed Caddy path. Require canonical PEM and a self-signed CA for export
and restart. Use the certificate DER fingerprint for operator comparison.

The private create-once file is the only persistent effect. Recovery reads
it under the instance lock and repeats authenticated readiness against the
same startup. This assumes exclusive custody and covers lost replies.
It grants no host trust, browser or login evidence. Preserve both callers
and the existing live acceptance gate.

## Addendum · offline retained down under #123

[Installed down](../operations/local-installation.md#installed-retained-down-candidate)
uses first up's locks and saves the private selection and original observation
at successful startup. Verify them against both existing digests and the
applied recipe. Never infer missing evidence from current settings. Use
only the reviewed Compose file with the applied environment. Health and
later starts can change after startup. Require the original identities,
exclusive membership and unchanged starts between preview and execution.

Record intent before plain Compose down. Retain the fence even after
observing removal. Recovery checks project absence and unused owned volume
metadata under the same exclusive custody. It cannot prove volume contents,
causation or atomicity. A crash before submission may need investigation.
A subsequent retained up needs its own contract. Keep both callers and
the live parity gate.

## Addendum · restart after first up

Enforce exclusive network membership and volume use on every observation,
including recovery. Under the instance lock verify the same applied evidence
as down. Compare the startup identity before adding the exported CA to the
restart approval. Permit later starts and require all three to advance on
recovery. Authenticate HTTPS on every successful observation.

Any Go init or startup record requires complete applied evidence. Earlier
Go receipts without the original snapshot remain blocked. Never reconstruct
that snapshot from current resources. Only installations without any Go
init or startup records retain the legacy applied recipe path. Their first
preview binds current identities without establishing startup continuity.

## Addendum · retained startup under #123

[Installed retained up](../operations/local-installation.md#installed-retained-up-candidate)
uses the same locks and exclusive custody as first up. Record individual
resource IDs and volume metadata in new startup snapshots. Preserve the
old digest format when absent. Existing completed snapshots still support
restart and down, but cannot establish individual ID freshness for reuse.
Older completed results also lack the new snapshot fields for up recovery
and CA export. Preserve them for manual review without reconstructing IDs.

After observing down, bind the original records, restart journal when
present, removal intent and exported CA in a create-once result. Chain
each new plan to that result. Keep separate numbered recipes, intents,
observations and restart journals under the instance lock. Bound history
to 16 startups including first up. Reject gaps, excess entries and partial
state. No automatic compaction, migration or cleanup.

Require the exported CA before reuse and verify HTTPS after startup.
Volume metadata cannot prove data integrity. Docker provides no atomic
reservation between inspection and Compose. Keep the existing live,
second-operator and caller retirement gates.

## Addendum · explicit initial operator under #123

[Installed bootstrap](../operations/local-installation.md#installed-bootstrap-candidate)
uses startup locks and the applied restart comparison, including current
HTTPS readiness. Compose alone cannot check the original running base
or bind a repeat to the original operator. Use its one-off backend command
with no dependencies or pulls. Keep identifiers in the child environment
and suppress both output streams. Trust Docker administrators as above.

Bind the single submission to the startup, owner, OIDC configuration and
operator. Seal the private intent and result in that cycle's down history.
Keep OIDC selection stable on reuse. A completed repeat observes the same
identity without invoking Compose run. This records the exact successful
first reply from the reviewed caller contract. An already-present reply
alone cannot identify the operator. Leave that and all ambiguous outcomes
fenced. No audit, login, live idempotence or retirement claim.

## Addendum · offline analytics under #123

The [analytics candidate](../operations/analytics-notifications.md#installed-analytics-candidate)
treats the private router file as selection only. An applied group includes
stopped containers. Under startup locks, project inspection subtracts only
the three verified members and their exact network endpoints before checking
the original base. The base receipt format and verifier remain unchanged.

Compose creates or starts that group without dependencies or recreation.
Docker stops the recorded IDs so invalid current settings cannot redirect
stop. Bind the private file by metadata only. Require exclusive custody
throughout, including the interval between inspection and submission.
The journal checksum detects accidental damage under that assumption.
Keep the latest intent and result together using locked replacement.
A pending action permits observation only. Neither Docker nor Compose
provides atomic attribution. A partial result can require investigation.

Keep base actions fenced while the group remains applied. Switching
overlays, removal, live delivery, queue persistence and retirement require
separate evidence. FleetIQ #123 and #125 retain their existing callers.

## Addendum · standalone device pipeline under #123

The [pipeline candidate](../operations/local-installation.md#installed-pipeline-candidate)
shares the analytics lock, approval and observation protocol. Keep each
group's own journal. Preserve the three-member analytics encoding. Require
all four pipeline containers, including exited ones, and the original
device bridge for an applied pipeline. Check the saved listener publication
even when stopped and the active binding when running. The journal binds
the route environment by digest so a stop needs no current route file.

Allow both optional inputs through retained cycle 16. Neither input alone
establishes membership. Reject a second applied group until the combined
operation can bind both and prove each scoped stop preserves its peer.
Exclusive custody and manual investigation of partial results still apply.

## Addendum · combined pipeline and analytics under #123

The [combined candidate](../operations/local-installation.md#installed-combined-candidate)
extends either standalone journal in place. Start with the pipeline journal
when neither exists. Refuse two journals. This keeps one locked replacement
for intent and result and fits the existing directory bound through cycle 16.
Preserve standalone ordering. Combined records put analytics first, append
the pipeline and bind the device bridge separately.

For standalone and combined up, require every observed member to have
started after all three base services. This also applies during recovery.
Keep applied stop available when current settings are broken.

Render both files together and compare any applied subset before one scoped
Compose up. Stop only the selected container IDs. Observe both groups,
including exited members, before and after each action. Preserve peer starts
and running state across dispatch and recovery. Exclusive custody remains
necessary. Preserve the journal and matching binary on rollback. No live
acceptance, data assurance or caller retirement follows.

## Addendum · archive backend under #123

[Archive preparation](../operations/history-archive.md#installed-backend-candidate)
uses a separate locked overlay journal because the backend must change.
Check the original startup digest before dispatch. During recovery require
the new backend hash, later start, reviewed image, exact storage environment
and private read-only binds. Compare the original digest using the prior
backend ID and base hash in their original sort position. Retain the real
replacement ID for endpoint checks and subsequent observations. Preserve
both peer starts, volume metadata, networks, CA and original startup records.

One scoped Compose up may interrupt the backend. A lost reply permits
observation only. Retain exclusive custody and investigate partial changes.
Keep the worker, live qualification and caller retirement separate.

## Addendum · archive worker under #123

The [worker candidate](../operations/history-archive.md#installed-worker-candidate)
extends the preparation record in place. Omit the worker field until
first intent. Keep the replacement backend ID and start in every record.
Bind the previous journal digest to each approval. Use the actual backend
ID to separate worker membership before comparing the startup digest.

Compose up targets only the worker without recreation. Docker stop and
restart target the inspected ID. Require the same egress bridge and
container across transitions. Require a first start after backend preparation,
an unchanged start on stop and a later
start on restart or resume. Observe pending effects without replay.
Preserve the extended journal and matching binary on rollback. Older
binaries reject the extra field. Caller retirement and live evidence stay
with FleetIQ #123, #147 and #125.
