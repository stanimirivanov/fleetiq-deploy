# Read back an interrupted FleetIQ migration

This experimental, offline command checks whether a lost reply can be
attributed to the original migration. It reads recorded evidence and prints
a conditional proposal or a hold. A report cannot authorize a retry, a Job,
a transaction, a phase change, activation or publication.

## Run the installed command

Use the [retained candidate directory](go-candidate-readback.md) and its
independently authenticated review digest. Include the following flat files
as regular files under the same read-only custody. Get the two additional
SHA-256 digests independently from the protected intent and observation
sources. Computing trust inputs from a supplied bundle defeats this check.

```sh
fleetiq-deploy verify migration attended "$ABSOLUTE_DIRECTORY" \
  "$REVIEW_SHA256" "$INTENT_SHA256" "$OBSERVATIONS_SHA256"
```

Use `unattended` for the same decision without an operator present. Neither
mode prompts. The mode is independent of the reviewed candidate profile
(`normal` or `scoped-database`).

- `request.json` holds the original release request (64 KiB maximum). Its
  exact bytes, reviewed candidate and commit, environment, cluster, expected
  current receipt and time bounds must agree with the original selection.
- `intent.json` holds `fleetiq-migration-intent.v1` (64 KiB maximum).
  It binds the review, schema and reviewed progress version to the original
  request, request digest, candidate, principal, intent, attempt, send,
  migration phase revision, cluster, database, data and WAL volume claims,
  and the reviewed SQLx migration version and checksum.
- `observations.json` holds `fleetiq-migration-observations.v1` (2 MiB
  maximum). Bind it to the intent digest. Supply independently observed
  storage identities, ledger, atomic transaction and any acknowledgement
  or previously verified effect. An observed ledger must match the complete
  successful inventory. Distinguish `observed`, confirmed `absent` and
  `interrupted`. Schema or acknowledgement alone cannot prove attribution.
- Include protected progress and takeover evidence in the observations.
  Preserve the ordered completed phases (explicitly empty for a first
  migration), the pending phase and the original version. Require a current
  request, a separately approved replacement, exclusivity, fencing, an
  accounting of workflows, Jobs, Pods, sessions and prepared transactions,
  and closed database, launch and activation paths. A missing safeguard
  prevents a proposal even when the effect matches.

See the [exact JSON fields](../../internal/release/migration.go) and
[synthetic example](../../internal/release/migration_test.go). No collector,
signer or live state check is provided. Keep credentials out of evidence.

## Interpret the result

Exit 0 returns a `fleetiq-migration-readback.v1` proposal for the original
attempt at the reviewed version. Recheck the request, phase, ledger and fence
before any separately authorized continuation. Exit 3 returns a hold with
reasons, evidence references, prohibited actions and the next read. Never
infer permission from `matching` alone. Exit 1 signals invalid inputs or
failure to deliver a report. Exit 2 signals bad usage. Discard partial output.
On a write failure, restore stdout and repeat only the offline verification
with the original evidence and digests. Never repeat the migration.

On Linux amd64 with Go 1.27.3, preverified modules and strace, reproduce
the installed controls from the source root with

```sh
GOWORK=off GOPROXY=off GONOPROXY=none go test -count=1 ./internal/release
CGO_ENABLED=0 GOWORK=off GOPROXY=off GONOPROXY=none go test -count=1 -v \
  -tags=migrationoffline -run '^TestMigrationEffects$' ./internal/release
```

The trace test prints synthetic inputs and native reports. It checks for
dispatches and writes independently of the result, changes the database,
each volume and ledger visibility separately, then restores each control.
For rollback restore the prior source, module files, paired offline verifier
digests, installed binary and selection together. Retain the original evidence.
