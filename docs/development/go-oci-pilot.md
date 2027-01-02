# Offline Go OCI pilot

[Issue #149](https://github.com/stanimirivanov/fleetiq-deploy/issues/149)
remains open. Keep the existing package gate and protected publisher. This
candidate has no cluster client, credentials, transfer or receipt authority.

## Reproduce the image and reviewed input

Use a clean Linux amd64 checkout of the reviewed commit, Go 1.27.3, the
locked modules and the [staged native inputs](go-manifest-candidate.md).
Use a new private absolute directory outside the checkout for OUT. Run
the following offline with GOWORK and GOPROXY off.

```sh
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$OUT/verifier" ./cmd/oci-verifier
go run ./cmd/pack-verifier "$OUT/verifier" "$FLEETIQ_MANIFEST_TOOLS/helm" "$OUT/layout" > "$OUT/digest"
cmp charts/fleetiq-oci-qualification-draft/go-verifier.digest "$OUT/digest"
go build -trimpath -o "$OUT/fleetiq-deploy" ./cmd/fleetiq-deploy
"$OUT/fleetiq-deploy" verify manifests --tools-dir "$FLEETIQ_MANIFEST_TOOLS" > "$OUT/manifest.json"
"$OUT/fleetiq-deploy" verify oci-bundle "$(git rev-parse HEAD)" "$OUT/manifest.json" > "$OUT/reviewed.json"
sha256sum "$OUT/reviewed.json"
```

If pack-verifier reports that the layout is complete but digest output
failed, stop and discard any captured stdout. Preserve the directory.
Compare index.json and every blob against independently reviewed bytes
and verify the manifest digest against the chart. If you need a new
capture, fix the output destination first and use a fresh directory.
Never overwrite the layout, retry automatically or publish it.

The layout contains only the static verifier and Helm. Never upload it
from this procedure. Compare the rebuilt manifest before relying on the
chart and CLI pins. Review both pins together on any rebuild. The bundle
command labels embedded files with the supplied revision. It cannot prove
the checkout or the freshness of the sensor. Independently verify the
build source, index, clean tree, base, policy, manifest run, release
contracts and unchanged source fingerprint. Reject extra chart files.
Changed package inputs require matching reviewed builds.

Render the draft chart with pinned Helm in namespace `oci-qualification`,
`goVerifier=true`, a unique runName, verifierImage at the checked digest
and inputDigest as sha256 followed by a colon and the bundle hash.
For the second render also supply jobUID from the creation response and
reviewedBundle with Helm's --set-file. Inspect only. The Go option enables
deletion solely inside the disposable registry to prove missing digest
refusal after a tag moves. The default option keeps the old verifier pin.

## Replay retained observations

Use `fleetiq-deploy verify oci-result ABSOLUTE_DIRECTORY REVIEW_SHA256`
with reviewed.json and the independent review.json projection in one
directory. Supply the latter's sha256-prefixed digest from separate
trusted custody. Retain the original observations with it. See the
[installed test](../../internal/cli/oci_test.go) for exact JSON spelling.

- Bind Revision and InputDigest to the approved bundle. Before and After
  are unchanged source fingerprints. Namespace, Job, JobUID and Condition
  identify the completed Job. ConfigOwner and Immutable describe its input.
- Project exactly one owned Pod into Pods. Record OwnerUID, Controller,
  Phase, verifier ImageID, Exit, RegistryRestarts, VerifierRestarts and
  the unmodified termination Message. Retain the result before cleanup.
- DeleteUID is the foreground deletion precondition. JobGone, PodGone and
  ConfigGone require independent absence observations. Missing or conflicting
  evidence is incomplete. Never use the offline output for publication.

## Remaining qualification

FleetIQ maintainers must verify the live target and namespace identity,
scoped access, effective restrictions including the 256-PID Pod ceiling,
192 MiB registry, read-only mounts, scratch, CPU and peak use. Compare
fresh and warm runs with the independent Linux Docker reference on the
same source, tools, qualification and package inputs. Preserve each run's
six outcomes and artifact digests. Exercise startup and verification
failure and both interruption points around input staging. Confirm owned
cleanup, including deadline and TTL recovery. Retain operator effort,
elapsed time and maintenance costs. No caller or fixture is retired here.

Helm 4.3.1 can omit the inline manifest media type. This pilot checks
the HTTP type and hashes the original bytes. Before protected adoption,
reconcile that representation with the retained graph reader in #148,
which requires an inline type. Prove isolated PR and same-attempt
protected handoff separately. On any discrepancy withdraw the candidate,
preserve original evidence and repeat with fresh owned resources.
