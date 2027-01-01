# Local development installation

## TL;DR

Build reviewed sources, initialize private configuration, configure a real HTTPS
OIDC provider, start, export/trust the public local CA, then explicitly bootstrap
the first operator. Only the chosen loopback HTTPS port is reserved. Do not use
this development composition as a production installation.

## Prerequisites and first build

Use Node 24.18.0, pnpm 12.10.0 and Docker Linux containers with Compose 5.5.1.
Start a local Linux Docker engine. In CI the checksum-verified Compose
installer is available as `node tools/install-compose.mjs`.

```bash
pnpm install --frozen-lockfile
pnpm secrets:install
pnpm local sources
pnpm local build
pnpm local init development
```

Git must be authenticated for the private platform repository. Source preparation
uses isolated ignored checkouts at exact commits. Existing sibling working trees
are untouched. The `ux` source role now fetches the canonical `fleetiq-ui`
repository into `.local/sources/ui`, retaining the existing immutable commit pin.
Historical `.local/sources/ux` clones, including local edits, are neither adopted,
retargeted nor deleted. Rerun `pnpm local build` after this packaging-lock change;
old image inventory fingerprints are deliberately invalidated. The first backend build can be lengthy; subsequent builds reuse
BuildKit layers and bounded Rust caches. Do not prune unrelated caches.

### Installed sources candidate

For offline rehearsal of [#123](https://github.com/stanimirivanov/fleetiq-deploy/issues/123),
use a matching disposable Linux amd64 Git checkout under exclusive control.
Use trusted `/usr/bin/git`, owner-controlled parents as for init below,
and `umask 077`. Keep the reviewed lock and ignore rules. Supply two
self-contained local Git bundles under ignored `target/`, named
`platform.bundle` and `ui.bundle`. Each must advertise the exact locked
commit as a direct ref. Use ordinary files only, no symlinks or submodules.
Keep bundles and individual files within 2 GiB. No login or Docker required.
Use synthetic inputs for offline testing with a matching fixture binary.

```bash
fleetiq-deploy local sources
fleetiq-deploy local sources --execute DIGEST
```

Replace DIGEST only after comparing the destination, both canonical origins,
commits and bundle hashes with the approved inputs. Preview checks advertised
refs. Execution checks the objects and creates detached `platform` and `ui`
under `.local/sources`. Expect `prepared reviewed sources` and the digest.
Existing destinations or a previous `.prepare` block another run. Never move
aside local edits to force a retry. Siblings and historical `ux` stay untouched.

On a lost reply leave both bundles and the checkout in place. Before any
other Git action run `fleetiq-deploy local sources --recover DIGEST`.
Expect `recovered reviewed sources` only for the original complete pair.
Even an index refresh can invalidate the receipt. On refusal preserve all
state including `.prepare` for investigation. The two renames are separate.
Never build from a partial pair. Use a fresh disposable checkout after review.
This adds a preview and possible observation to the single legacy invocation.
Keep the existing installation and qualification callers until live parity
and second-operator acceptance under #123 and #125.

### Installed build candidate

Use the installed sources candidate first. Retain the bundles, receipts,
detached checkouts and matching packaging unchanged. This first build needs
a vacant `.local/images.json`, no previous build intent or result and no
restart journal or startup, bootstrap or down records in any instance.
The entire `cycle-` prefix is reserved, including incomplete or malformed
names. Preserve unexpected records for investigation. Interrupted private
init staging without these records may remain. Build never replaces existing builds.
Use trusted Linux amd64 Git, `/usr/bin/docker`, system Buildx with metadata
support and a local Linux Unix socket. Keep exclusive control of the
checkout, account, Docker configuration, builder, cache and daemon.

For offline testing use only the synthetic Docker executable compiled into
the fixture setup by `go test ./internal/cli -run TestInstalledSources`.
Real execution requires separate authorization. It can fetch public bases
and dependencies, run build steps and populate the daemon and caches.

```bash
fleetiq-deploy local build
fleetiq-deploy local build --execute DIGEST
```

Compare both commits, four pinned base manifests, pnpm version, packaging
digest, destination, Docker context, socket and daemon before substituting
the preview digest. Expect two untagged loads, backend then edge, with
isolated Docker configuration. Success prints `built reviewed images`, both
verified config IDs and the digest. No startup or trust decision follows.

For a lost reply run `fleetiq-deploy local build --recover DIGEST` with
the original digest. Expect `recovered reviewed images` and the same IDs.
On refusal preserve the checkout, build-intent, build-result, images.json,
any remaining staging directories and daemon state for investigation.
Partial effects require manual review. Never delete records, prune caches
or rerun the legacy build to clear uncertainty. Preview and possible
observation add steps to the existing single invocation. FleetIQ #123 and
#125 retain installation and qualification callers until live parity,
interruption, second-operator evidence and migration are verified.

### Installed init candidate

For a separately authorized disposable rehearsal under [#123](https://github.com/stanimirivanov/fleetiq-deploy/issues/123),
replace only the init step above. Start at the matching Linux amd64 checkout
with the same Docker CLI, pinned Compose, local Unix context and exclusive
control described under [base restart](#base-restart-and-interruption).
Use an owner-controlled checkout with no group or other writable ancestors
(except trusted system sticky directories). Keep the reviewed
`local/config.example.json` unchanged. The instance must be absent and the
Compose project empty, including stopped containers, networks and volumes.

```bash
fleetiq-deploy local init development
```

Check the destination, project, context, socket, daemon fingerprint and
planned files. Preview writes no instance state. Set `DIGEST` to the final
64 hexadecimal characters only after reviewing the preview.

```bash
fleetiq-deploy local init development --execute "$DIGEST"
```

Exit 0 reports initialization. Continue with private configuration below.
Exit 2 indicates invalid syntax. On exit 1 or a lost reply, preserve all
private files. Before editing anything, check the original result.

```bash
fleetiq-deploy local init development --recover "$DIGEST"
```

Recovery confirms only the unchanged initial files and private receipt
under the same target. If the destination is absent, leave any private
`.init-*` staging directory untouched. Restore the original inputs and
preview again before a fresh attempt. If the destination exists and recovery
fails, stop and involve FleetIQ maintainers. Never adopt a staged directory,
clear restart records or switch callers to force recovery.

## Private instance configuration

Edit `.local/instances/development/config.json`:
- `httpsPort`: a free integer from 1024 to 65535; default 58443.
- `oidc.issuer`: exact provider HTTPS issuer, including its realm path.
- `oidc.clientId`: confidential browser application registered at the provider.
- `oidc.authority`: stable FleetIQ external-identity namespace, not a tenant ID.

Replace `oidc-client-secret` in the same private directory with the actual
single-line confidential client secret. Do not put the secret in config.json.
The generated database password is random and must remain unchanged after
initialization unless PostgreSQL credentials are rotated explicitly.

Initialization creates the instance directory with mode 0700. Mounted secret files
are readable inside their containers. Keep the parent private and do not copy
configuration into a public/shared folder. Docker administrators remain trusted.

Register exactly:
- Redirect URI: `https://localhost:58443/api/v1/auth/callback`.
- Post-logout return: the same origin, if your provider requires registration.

Check the backend's published identity contract when configuring a provider.
A different selected port changes the origin and redirect URI. The provider
must expose discovery/token/JWKS endpoints reachable by the backend over trusted
HTTPS. Browser requests use server sessions, not provider tokens in JavaScript.
The issuer/client/authority are validated before startup; discovery or signature
errors remain backend failures. Workload-bearer mode is not part of this composition.

### Installed first up candidate

Use only the synthetic installation in
`go test -count=1 -run TestInstalledSources ./internal/cli` for offline checks.
The following operator path requires separate live authorization. Use a
fresh instance from this version of init, full private configuration,
mounted files still at mode 0644 inside the 0700 directory, installed
sources and first build with unchanged inputs. Keep the pinned PostgreSQL
image available locally on the original daemon. Reserve the loopback port
and keep exclusive control as for restart. No existing project resources,
extra instance files, overlays or earlier startup records are accepted.

```bash
fleetiq-deploy local up development
fleetiq-deploy local up development --execute DIGEST
```

Compare the preview's owner, project, context, socket, daemon, three image
IDs, issuer, client, authority, loopback binding, networks and volumes.
Substitute the last preview field only after review. Execution retains
`applied-compose.json` before starting the three services. Expect
`observed healthy base containers`. Public CA export, trust approval,
HTTPS verification, login and bootstrap remain separate and unproved.

On interruption use `fleetiq-deploy local up development --recover DIGEST`
with the original digest. This only observes and records the result.
Preserve private state, recipe, daemon resources and any abandoned init
staging. On refusal stop and involve FleetIQ maintainers. Do not retry
execution, clear intent or switch callers. Preview adds one step to the
dispatcher path, with an additional observation on interruption. FleetIQ
#123 and #125 retain both callers pending live parity and operator trials.

### Installed retained down candidate

Use the same synthetic check and exclusive control as first up. Live use
requires separate authorization. Start from a completed first up with
private `up-applied.json` evidence. Earlier receipts alone cannot authorize
removal. All three original containers must still run, even if unhealthy.
Broken current settings and OIDC secret contents do not block stopping.
Keep the original owner, database password, reviewed Compose file, local
images, daemon, base networks and volumes intact. Resolve pending restart
first. Stop on partial inventory, foreign consumers or overlay state.

```bash
fleetiq-deploy local down development
fleetiq-deploy local down development --execute DIGEST
```

Compare project, owner, context, socket, daemon and applied startup.
Use the final preview field only after reviewing removal of postgres,
backend, edge and both networks. Expect `observed base removal` with
database and certificates volumes retained. Keep all private records.

On lost reply use `fleetiq-deploy local down development --recover DIGEST`
with the same digest. This observes only. Preserve unresolved state for
FleetIQ maintainers. Never retry execution, clear intent or switch callers.
Preview adds one step and interruption adds one observation. Retained
startup and volume disposal remain separate. FleetIQ #123 and #125 retain
the dispatcher and qualification caller pending live and operator trials.

### Installed retained up candidate

Use only the synthetic first-up checks under the same exclusive custody.
Export the CA before down. Complete down or recover its original reply
before requesting another preview. Restore complete OIDC and the reviewed
build inputs. Keep the same owner, daemon, local images, public CA and
both original unused volumes. Remove no evidence.

```bash
fleetiq-deploy local up development
fleetiq-deploy local up development --execute DIGEST
```

Check the retained down record, CA file hash, target, images and OIDC
settings in the new preview. Use only its final digest. Expect new
containers and networks and verified HTTPS. Restart and down now use
the latest completed startup. The exported CA stays in place.

On interruption use `fleetiq-deploy local up development --recover DIGEST`
with that same digest. Recovery observes without dispatch. Preserve all
state and involve FleetIQ maintainers on refusal, missing individual IDs
in older receipts or the 16-startup limit. Never clear a pending record,
switch callers or discard volumes. No live login or data recovery claim.

### Installed public CA export candidate

Use the same synthetic check and live authorization boundary as first up.
After a completed or recovered first up, before any restart, keep the same
inputs and exclusive control of the checkout,
engine and instance. Leave the export destination absent.

```bash
fleetiq-deploy local trust development
fleetiq-deploy local trust development --execute DIGEST
```

Preview reads the owned edge's public certificate and verifies a 204 from
`/health/ready` over loopback HTTPS for `localhost` with that root alone.
Check the project, owner, context, socket, daemon, container ID, port,
destination and SHA-256 certificate fingerprint against independent
expectations. Only then substitute the final preview field for DIGEST.
Execution repeats verification and creates
`.local/instances/development/root-ca.crt` once. Expect the same fingerprint
and `Host trust unchanged`. Review the exported certificate independently.
Any OS or browser import requires a separate explicit decision.

If the reply is lost, use `fleetiq-deploy local trust development --recover DIGEST`
before restart. It verifies the original startup, HTTPS and existing bytes
without writing. It cannot prove who created the file. On missing or
changed evidence stop and preserve state for FleetIQ maintainers. Never
overwrite the destination or fall back to the dispatcher. After success
the [installed restart](#base-restart-and-interruption) can use this CA.
Preview adds one step and recovery adds one observation if interrupted.
FleetIQ #123 and #125 retain the dispatcher and qualification callers until
authorized live parity and second-operator trials.

## Installed bootstrap candidate

Offline scope only. After installed up and public CA export, keep exclusive
control of the instance, checkout and Docker target. Use the private
`bootstrap.json` format below in the instance directory, mode 0600,
one regular file owned by you, at most 16 KiB. Check the actor, provider
authority and external subject privately. The authority must match the
applied OIDC configuration. Use synthetic values for offline trials.

```sh
fleetiq-deploy local bootstrap development
fleetiq-deploy local bootstrap development --execute SHA256
fleetiq-deploy local bootstrap development --recover SHA256
```

Replace SHA256 with the preview digest after checking the project, daemon
fingerprint, HTTPS endpoint and proposed action. Keep the digest private.
Execution rechecks the healthy owned base and sends the identifiers only
through the one-off backend environment. Docker administrators can see them.
Startup never submits this command. Expect a recorded reply for the same
identity. A fresh preview after restart or retained up permits observation
without another submission. Keep the OIDC issuer, client and authority fixed.

Use the third command only for a lost reply. Recovery checks the current
preview and completed record. If the backend reply was lost, already
present or ambiguous, preserve all files and stop. Have the installation
owner investigate the original audit before further action. Never delete
an intent, fall back to the dispatcher or infer login from HTTPS readiness.
A completed local record cannot prove database contents.

This adds preview to the single dispatcher call. FleetIQ #123 retains
the dispatcher and #125 retains qualification until live parity, interrupted
recovery and a second operator trial establish the replacement.

## Start, trust and bootstrap

```bash
pnpm local up development
pnpm local trust development
```

The trust command exports **only** `root-ca.crt` into the instance directory.
Review its SHA-256 fingerprint with your OS certificate tooling, then import
that certificate into your distribution/browser trusted roots after review.
Never export `root.key`. Never disable TLS verification or use a browser
ignore-certificate-errors launch option.

Open the configured HTTPS origin. Before first privileged use create a private
`bootstrap.json` next to config.json with exactly:
```json
{
  "actorId": "initial-operator",
  "authority": "development-oidc",
  "subject": "the-exact-provider-subject"
}
```

```bash
pnpm local bootstrap development
```

The authority must match config.json and the subject must come from the real
provider. Bootstrap is an explicit one-shot command; it is never performed by
startup or a health probe. It creates the immutable initial operator audit and is
idempotent for the same identity. Tenant provisioning is a subsequent operation.

## Stop, recovery and artifact updates

`pnpm local down development` stops/removes containers and networks while
preserving database and CA volumes. Starting the same instance again reuses
them. See [base restart and interruption](#base-restart-and-interruption) before
choosing a restart path.

### Base restart and interruption

The installed Go command is an offline candidate under [#147](https://github.com/stanimirivanov/fleetiq-deploy/issues/147).
Use the following steps only for a separately authorized disposable rehearsal.
Until parity, FleetIQ maintains `pnpm local restart development` for existing
installations. Never switch between these paths during recovery.

Start in a controlled Linux amd64 checkout matching the installed binary.
Use the reviewed local Docker CLI at `/usr/bin/docker` and Compose 5.5.1 at
`$HOME/.docker/cli-plugins/docker-compose`. Use a local Unix context selected
in Docker settings. Remove ambient Docker and Compose overrides. Require a
private 0700 instance under owner-controlled directories without group or
other write access, a healthy base with normal browser OIDC, the previously
reviewed public `root-ca.crt` and exclusive access through recovery.

Both networks must have exactly their two expected endpoints. Each volume
must have only its expected consumer, including stopped containers. Go
instances require complete startup evidence including `up-applied.json`.
An older or partial Go receipt blocks restart. Preserve it for investigation.
A legacy installation without any Go init or up records can still preview
using its applied recipe and current identities. It cannot prove continuity
since startup.

```bash
fleetiq-deploy local restart development
```

Review the project, context, daemon fingerprint, HTTPS origin, selection and
CA digests and the three services. Preview writes no instance state. Stop on
exit 1 for changed ownership, inputs, trust, target, overlays or unhealthy
services. Exit 2 means invalid syntax. Restore the original reviewed inputs
or use the selected overlay’s lifecycle. Never edit the applied recipe.

Use the final 64 hexadecimal characters printed after `--execute` as `DIGEST`.
After approval run once with that value.

```bash
fleetiq-deploy local restart development --execute "$DIGEST"
```

Exit 0 prints `observed restart DIGEST healthy, database volume and CA retained`.
Check the database marker and perform a fresh trusted browser login separately.
On interruption or unresolved state, preserve the private instance including
`restart-state.json`. Let the engine settle and check the same attempt.

```bash
fleetiq-deploy local restart development --recover "$DIGEST"
```

Recovery only observes and records the result. It never resubmits. If any
service did not advance, identity changed or readiness is incomplete, stop
and involve FleetIQ maintainers. Do not retry execution, tear down, remove
the record, change trust or replace a volume to clear a pending operation.
See [ADR 0005](../adr/0005-base-restart.md) for proof limits and callers.

Readiness is `/health/ready` (204 No Content) and includes PostgreSQL. The edge's local probe
only checks its listener; installation qualification separately checks real
backend readiness through HTTPS. API paths do not fall back to HTML.

A host-port conflict is a normal startup error: choose another free port in
config.json and update provider redirect registration. Host PostgreSQL 5432 is
never touched. A failed start can be stopped with the down command even if
identity configuration is not yet valid. Recovery uses the last validated
rendered Compose recipe; it does not need credentials or a fresh image build.

To update artifacts, review the exact new source commits/base image manifests
in `local/artifacts.lock.json`, rebuild and rerun both gates. Reverting a pin
does not reverse schema migrations. Back up important data and assess migration
compatibility before rollback; no automated database downgrade is provided.
Do not delete volumes as a repair shortcut. User-instance destructive cleanup is
deliberately not an automated command in this slice.

## CI and qualification

Configure repository secret **FLEETIQ_SOURCE_READ_TOKEN** with contents:read access
only to the private platform repository. Do not grant write or administration
permissions. CI passes it only to source preparation, never to the image build, Docker
build arguments or images. Do not paste it into issues or logs.
Until the owner configures this secret the hosted image-build job cannot pass;
local authenticated builds are independently usable.

`pnpm check` and `pnpm qualify` are required for this slice. Qualification
uses a unique owned project, free port and real artifacts. Its identity mode is
explicitly unconfigured and its synthetic proxy test is not a sign-in test.
Only its own containers, networks and volumes are removed. Metadata stays in
`.verification/`; private configuration, source checkouts and caches are not
uploaded as CI artifacts.

## Source-fetch diagnostics

CI uses `FLEETIQ_SOURCE_READ_TOKEN` for the locked private source repositories.
Use a fine-grained personal access token with Contents:read and automatic
Metadata:read for both selected repositories, `fleetiq-platform` and `fleetiq-ui`.
No write permission or classic token is required. A configured secret name alone does not prove access. Check its
expiration and any organization authorization privately; never paste its value.

Source fetching reports the source key, clone/fetch operation, exit status and
a fixed failure category. It does not print raw Git/credential-helper stderr,
URLs with credentials, tokens or environment contents. Categories are diagnostic
hints rather than proof of the underlying cause: private GitHub repositories
can return not found when permissions are insufficient.

- `repository-access-unavailable` / `authentication-failed`: check the source
  selection and token's repository access/validity; do not substitute a deploy
  repository-only job token or weaken repository validation.
- `revision-unavailable`: verify the exact locked commit is reachable. Do not
  replace the pin with a branch to make CI pass.
- `network-or-timeout` / `tls-trust-failed`: check runner networking and
  approved trust configuration; never disable TLS verification.
- `tool-unavailable` / `command-failed`: inspect runner prerequisites
  privately. Unknown output stays suppressed rather than being treated as safe.

Fresh `--no-checkout` clones are populated only at the reviewed commit before
cleanliness is checked. Existing dirty or foreign clones are refused; do not
reset them as an automatic retry. This preserves local edits and source identity.

A blobless clone can download promised file objects during checkout, after the
explicit clone and fetch succeed. All three operations therefore receive the
same per-command credential helper; it is not written into Git configuration.
A checkout authentication failure after successful clone/fetch is not a reason
to broaden token permissions. The regression fixture serves a real authenticated
partial clone over loopback HTTP and proves both the missing-helper rejection
and successful checkout with the helper. It uses synthetic credentials only.

### Opt-in device pipeline

Create `pipeline.json` in the private instance directory with exactly these
fields (use your existing admitted package and active device/channel routes):

```json
{
  "identityPolicy": "registered-identifiers",
  "port": 55027,
  "tenantId": "tenant-a",
  "channelId": "teltonika-tcp",
  "packageId": "vendor.teltonika",
  "packageVersion": "1"
}
```

Run `pnpm local pipeline-up development`. The listener binds only to IPv4
loopback on the host through a dedicated device bridge. Replay and PostgreSQL
stay on the internal database network. Registered identifiers route traffic but do not
authenticate devices. Ingestion, replay, semantic processing and projection use the locked backend
and wait for backend readiness. Provision the artifact, admission and routes through the
backend before sending traffic. The command reports process startup.

Use `pnpm local pipeline-stop development` to stop the pipeline processes and
`pnpm local pipeline-up development` to resume. Use
`pnpm local down development` before switching installation overlays. The
database volume retains accepted messages and replay checkpoints.


To run the device pipeline with analytics and notification delivery, also
provision the private Alertmanager configuration described in
[analytics notifications](analytics-notifications.md), then run
`pnpm local pipeline-analytics-up development`. Use the existing
`analytics-stop` or `pipeline-stop` command to stop the corresponding group.

### Installed pipeline candidate

For offline qualification of a completed Go startup with normal OIDC,
use the private owner-only `pipeline.json` above. Select a port distinct
from HTTPS. Review the project, target, four processes and loopback port
in each preview. Use that command's digest only.

```sh
fleetiq-deploy local pipeline-up development
fleetiq-deploy local pipeline-up development --execute UP_DIGEST
fleetiq-deploy local pipeline-stop development
fleetiq-deploy local pipeline-stop development --execute STOP_DIGEST
```

Keep exclusive control of the checkout, instance and daemon. After a lost
reply use the same command with `--recover` and the original digest.
Recovery only observes. Preserve `pipeline-state.json` and investigate
partial state without replay. Stop targets the original container IDs
even with a broken selection. Restore the original selection before resume.
Stopped members still block base changes and overlay switching.

### Installed combined candidate

For offline qualification prepare both the pipeline inputs above and the
[analytics inputs](analytics-notifications.md#installed-analytics-candidate).
Start from a completed base or either standalone group, even if stopped.
Keep the applied inputs unchanged. Preview all seven services, the target
and the loopback port. Registered identifiers do not authenticate devices.

```sh
fleetiq-deploy local pipeline-analytics-up development
fleetiq-deploy local pipeline-analytics-up development --execute BOTH_DIGEST
fleetiq-deploy local analytics-stop development
fleetiq-deploy local analytics-stop development --execute ANALYTICS_DIGEST
fleetiq-deploy local pipeline-stop development
fleetiq-deploy local pipeline-stop development --execute PIPELINE_DIGEST
```

Either stop can run first. Review each new digest separately. Expect only
the named group to exit. Its peer keeps the same IDs, networks, starts and
running state. Use the combined command to resume. A fresh preview of the
requested state reports observation without dispatch. Standalone starts
and base changes stay blocked.

Keep the original overlay journal, or `pipeline-state.json` for a fresh
combined start. On interruption use the same action with `--recover` and
the original digest. Expect observation with unchanged base. Investigate
partial outcomes under exclusive control without replay or journal edits.
FleetIQ #123 and #125 retain existing callers pending live TCP, delivery,
durable work and second-operator evidence.


## Optional archive worker

The archive overlay selects one tenant and mounts private object storage inputs.
Start it only after upgrading to the compatible producer and migrating the
database. See [the archive worker guide](history-archive.md) and its
[offline backend prerequisite](history-archive.md#installed-backend-candidate).

## Opt-in local synthetic demo identity

SIM-PR3 provides a standalone demo issuer; provisioning and Compose integration
follow in SIM-PR4–7. Normal `pnpm local up` still requires complete operator OIDC
configuration and never selects this issuer implicitly. This is an isolated
synthetic account, with all local users/processes trusted, not a production login.

After installing the pinned Node/pnpm tools and OpenSSL, initialize once:

```bash
node tools/demo-identity.mjs init simulator-demo
node local/demo/issuer.mjs .local/demo-identities/simulator-demo
```

Run the issuer in a separate terminal. It binds only `127.0.0.1:59443`; an occupied
port fails startup. Configuration is fixed in `local/demo/identity.yaml`:

- Issuer: `https://issuer.fleetiq.test:59443`.
- Browser origin: `https://fleet.fleetiq.test:58443`.
- Exact callback: `https://fleet.fleetiq.test:58443/api/v1/auth/callback`.

The operator must map **both names to 127.0.0.1** in host DNS/hosts configuration
and review the generated public `ca.crt` before explicitly trusting it in the
host/browser. The issuer leaf certificate covers exactly both names. No command
modifies a trust store. For the Node preflight, point `NODE_EXTRA_CA_CERTS` at that
reviewed public certificate, then run:

```bash
node tools/demo-identity.mjs preflight simulator-demo
```

Without DNS, issuer availability or CA trust this command fails. An isolated
browser trust profile used by qualification does not install host/browser trust.
The UI origin and callback are reserved here; the UI/Compose demo is not yet
started by these commands. Later Compose wiring must resolve the **same issuer
URL and port** through a private network alias and mount only the public CA into
the backend trust bundle. Never substitute a container-only issuer URL, publish a
backend/database port, or disable certificate verification.

The private directory is mode 0700; credentials, signing/cookie keys, CA/leaf
private keys and certificate files are mode 0600. Export only the public CA for
review/trust. Never share `identity.json`, keys, cookies, codes or tokens in Git,
logs, issue evidence or command arguments. The stable synthetic subject and exact
client registration are retained in private state for later seed/bootstrap work.
Initialization reuses only complete validated state and refuses partial, linked,
foreign, permissive or inconsistent state without overwriting it.

Restarting the issuer retains client, cookie and signing keys. Its in-memory
sessions, grants and authorization codes deliberately expire at restart; browser
and seed must reauthenticate. Session lifetime is 15 minutes, interaction/access
and ID-token lifetime five minutes, and authorization-code lifetime one minute.
The provider's development-adapter warning is expected for this explicitly
nonpersistent local issuer. Certificates expire after 30 days: stop and review
replacement of the isolated identity before expiry; no automatic key rotation,
trust changes, reset or adoption is provided. SIGINT/SIGTERM closes the listener.
