# Verify a retained FleetIQ candidate

## TL;DR

Use an independently authenticated review digest to check the retained candidate offline. A successful check establishes consistency with that digest. It does not establish current deployment or publication state.

For a lost migration reply, see [migration readback](go-migration-readback.md).

Build with Go 1.27.3 on Linux amd64. From a release-preparation session
with a **separately authenticated** review digest, run

```sh
go install ./cmd/fleetiq-deploy
fleetiq-deploy verify candidate "$ABSOLUTE_DIRECTORY" "$REVIEW_SHA256"
```

The digest is sha256 followed by a colon and 64 lowercase hex characters.
Obtain it out of band from the reviewer responsible for the complete
observation set. Never compute the trust input from the proposed bundle.
Anyone can manufacture a consistent synthetic bundle and its digest.
The command checks consistency against that pin. It cannot authenticate
the reviewer, query GitHub or prove current branch or cluster state.

## Prepare a flat read-only directory

- Provide candidate.json and release.json under the existing candidate and
  release-bom contracts. Preserve exact bytes. Include infrastructure and
  tools files and, for scoped-database, workflowTemplate. The last is the
  reviewed operations/workload-database/base/workflow.yaml at the package
  source. Keep all files regular and the directory under trusted custody.
- Include the four gitops/local files by basename, plus runtime.yaml and
  data.yaml from the two reviewed activation manifests.yaml blobs.
- Provide package.zip, backend.zip and ux.zip as retained publisher artifacts.
  Preserve publication.json and qualification.json, backend migrations.json
  and package package-bom.json. UX reports are under RUN-ATTEMPT/. The
  offline profile requires regular ZIP entries. No extraction to disk occurs.
- Store every OCI object for the envelope, both charts and both full image
  indexes by lowercase digest hex without prefix. Each graph allows 512
  references, 1 GiB per object and 4 GiB total. Preserve original bytes.
- Provide review.json in the exact case of the Go review, protection and
  run fields in [check.go](../../internal/release/check.go),
  [source.go](../../internal/release/source.go) and
  [publication.go](../../internal/release/publication.go).
  See [the executable example](../../internal/release/installed_test.go)
  for both shapes. Reject missing or inconclusive upstream evidence before
  issuing a pin. No collector or approval issuer ships here.

The reviewer must verify the FleetIQ candidate commit, its clean checkout,
candidate digest, all ordered phase names, commits and trees, input sources,
cluster identity and current receipt or observed empty target. Refuse recovery
holds. Set Product to fleetiq and Profile to normal for guided selection
or scoped-database for the forward-only workflow with required backup,
migration phase and runtime network policy. Observed and ValidUntil are
UTC timestamps within the candidate lifetime. Set MaxLifetimeSeconds from
the independently registered policy. Keep ValidUntil within artifact retention.

Before and After describe the locked local activation ref around readback.
Record the same exact protection response digest in PolicyDigest. Complete
requires an independently checked untruncated Git tree, verified commit,
tree and blob identities, no parameter overrides, hidden controls or extra
active files. Files maps the four registration and two full active paths
to 100644 followed by a colon and the prefixed SHA-256 of each file.
Runs maps package, backend and ux to independently collected GitHub observations.
Verify one nonexpired matching artifact, merged same-repository main review,
workflow, run and attempt, actor, triggering actor and merger permissions.
Retain upstream evidence separately. Missing or stale evidence blocks use.

## Retain Helm representation evidence

Helm 4.3.1 can omit the top-level `mediaType`. In that case the reviewer
must include `HelmTypes` in the independently authenticated review.json.
Map each full digest-qualified GHCR reference (release, runtime and data)
to the single observed response Content-Type
`application/vnd.oci.image.manifest.v1+json`. Verify each response against
its selected digest and retain the original bytes and transport evidence.
Never infer the observation from a filename, request header or chart type.

Existing selections with three explicit valid inline types need no new
field. If present, the map must cover exactly those three references.
Older readers reject the new field. Upgrade the receiver before issuing
such reviews. Missing, invalid or conflicting evidence blocks adoption.
Restore the original reviewed directory and pin and compare the entire
receipt, or withdraw the selection and obtain a fresh independent review.
Never edit a manifest, switch stores or resolve a tag to recover.
Live Job parity remains separate under FleetIQ #149.

## Verify the package receipt

The package ZIP must retain the schema 1 `packages` verifier record for the
selected revision. The reader requires equal SHA-256 source fingerprints,
ordered start and finish times no later than the review observation, and
passing toolchain, policy, release-contracts and oci-packages checks in that
order. It verifies the recorded loopback reference, distinct artifact digests,
render and refusal controls, digest preservation, inactive state and the
digest of the ordered manifest qualification. An outcome alone or a Job
termination message cannot replace this record.

The reviewer must independently establish source custody and the protected
workflow attempt. Matching fingerprints show reported consistency only.
Loopback artifacts belong to qualification. The published archives and
BOM have their own digest checks. Backend and UX evidence remain separate.

## Consume the report

Require exit zero, one fleetiq-candidate-readback.v1 record, the independently
expected review, profile, source, release and artifact identities and unexpired
evidence. Retain the report alongside the complete immutable bundle. Discard
output on any failure. A new review requires a new pin. For recovery restore
the exact retained bytes or withdraw the candidate.

This offline report grants no publication, migration, sync or activation.
The installed path adds a preparation and review option. The historical
verify-artifacts and verify-sources callers and their two live receipt formats
remain separate. No live consumer switches until the locked ref, current
reviewed UI reports and real Docker and Kubernetes comparison are available.
The manifest build now uses the merged SDK 3dfaff7 for archive and OCI checks.
Run go test -count=1 -v ./internal/release for installed refusal and restoration.
