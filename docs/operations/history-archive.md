# Local archive worker

**TL;DR** Keep keys in private files. The installed Go candidate separates
backend preparation from worker actions. Use synthetic fixtures only.
Keep the current caller for authorized qualification.

Use the reviewed backend producer that includes `fleetiq-server archive-worker`.
The local source lock and its verified build provenance select the application
image. Upgrade the backend and migrate the database before enabling the worker.
The locked worker source and reviewed publication are recorded in the
[packaging plan](../exec-plans/completed/m06-archive-packaging.md).

## Private configuration

Under the existing private instance directory, create `archive.json` with
exactly four settings.

```json
{
  "tenantId": "tenant-a",
  "endpoint": "https://archive.example/",
  "bucket": "fleet-evidence",
  "region": "us-east-1"
}
```

The endpoint uses HTTPS with a trusted certificate and an origin-only URL.
Provision the bucket separately. Give the storage identity permission to read
and conditionally create objects in the tenant's archive namespace. Keep the
single-line access key and secret in `archive-access-key` and
`archive-secret-key`. The instance directory must be private and the files
must be readable by the container UID. Keep both files inside that directory
with group and other writes disabled. Compose renders only their mount paths.

## Operation

Run `pnpm local archive-up <instance>` to select the overlay. The worker waits
for backend readiness, checks schema compatibility and processes one explicit
tenant under its lifecycle policy. The backend receives the same private storage
mounts for authorized restores. The worker has no host port and uses the private
database network plus an egress bridge. The bridge grants network connectivity
rather than per-destination enforcement.

Run `pnpm local archive-stop <instance>` to stop background archiving and
`pnpm local archive-restart <instance>` to restart it from the applied recipe.
The selection and lease remain durable after an interruption. Normal
`pnpm local up` starts the base services. To switch installation overlays, use
`pnpm local down <instance>` before selecting the next profile.

Archive publication leaves hot payloads intact. Reclamation requires separate
explicit platform approval and execution. Archive-provider failure leaves work
recoverable through its lease and retry rules.

## Verification

The deployment gate exercises the real worker's checked-schema startup,
graceful stop and restart with synthetic private mounts and an inactive archive
policy. The platform producer regression exercises interrupted durable
publication against PostgreSQL and S3. The [installed lifecycle runbook](history-lifecycle-qualification.md) describes the private provider and bounded recovery checks.

## Installed backend candidate

Offline scope under #123 story 19. Use synthetic fixtures only. Require
exclusive custody of the checkout, engine and private instance, a healthy
Go base with exported CA and normal OIDC, and no applied overlay. Keep
the instance directory at `0700` and `archive.json` private. Supply both
key files as above. The CLI checks
file metadata and readability for UID and GID 10001. The reviewed entrypoint
checks the single line inside each mount.

```sh
fleetiq-deploy local archive-prepare development
fleetiq-deploy local archive-prepare development --execute PREVIEW_DIGEST
```

Check the project, target, CA and selection digest before execution.
The backend alone is recreated, interrupting service. Expect trusted HTTPS
and a verified replacement with storage mounts. No worker starts.
After interruption or to recheck success, observe the same attempt with
`fleetiq-deploy local archive-prepare development --recover PREVIEW_DIGEST`.
Keep the digest, matching binary, private files and archive-state.json.
A partial change or lost intent requires investigation. Never delete
the journal, switch callers or retry execution to clear a pending change.
Even after success, base actions and other overlays remain fenced.

FleetIQ #123 retains the existing lifecycle caller and #125 retains
qualification through worker parity, authorized live storage and retained
data checks, and independent operator acceptance.

## Installed worker candidate

Start from completed preparation on the same exclusive synthetic target.
Preview each action separately and check the target, CA and selection.
Keep the digest for that action until its result is confirmed.

```sh
fleetiq-deploy local archive-up development
fleetiq-deploy local archive-up development --execute UP_DIGEST
fleetiq-deploy local archive-stop development
fleetiq-deploy local archive-stop development --execute STOP_DIGEST
fleetiq-deploy local archive-restart development
fleetiq-deploy local archive-restart development --execute RESTART_DIGEST
```

Up creates or starts only the worker. Stop retains its container and
egress bridge. Restart starts the stopped worker or interrupts a running
worker. A fresh up or stop preview can report observation only when the
recorded state already matches. Keep both private files unchanged, even
while stopped. Every action requires the healthy prepared backend.

After interruption use the same action with `--recover` and its original
digest. Recovery only observes. Preserve the journal and matching binary
for investigation if any identity, start or mount differs or the effect
is missing. Once a worker intent exists, preparation recovery is closed.
Storage, lease recovery and retained payloads still require live evidence.
