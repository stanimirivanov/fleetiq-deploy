# OCI qualification implementation draft

Review against [#149](https://github.com/stanimirivanov/fleetiq-deploy/issues/149).
This directory contains comparison material. `pnpm packages:check` remains
the release gate.

## Shared verifier

The caller supplies one reviewed UTF-8 JSON file containing `revision`
(the source commit), `qualification` (the caller's manifest qualification
result), and `files` (the exact chart files, four local render overlays, and
tool lock, keyed by repository path). The caller records its SHA-256 as
`sha256:<hex>`. The draft checks that digest before staging the contents.
Future integration into the existing verification caller must add source
fingerprinting, input construction, result validation and cleanup evidence.

The verifier uses the existing package and registry functions. It packages
the two charts and release envelope, checks digest pulls and archive and
render equality, and exercises missing objects, overwrite refusal, and tag
mutation. Its compact JSON records per-run OCI and archive digests.
The registry endpoint is restricted to IPv4 loopback.

## Verifier image

The [image record](../../../../charts/fleetiq-oci-qualification-draft/verifier-image.json) pins the Linux AMD64 OCI
manifest digest, build source revision, and archive checksum. The build uses
the [draft Dockerfile](Verifier.Dockerfile) with the repository lock and
checksum-verified Helm binary. Prepare an OCI archive from that clean source
with BuildKit. Supply `NODE_IMAGE` and `PNPM_VERSION` from the artifact lock and
`HELM_SHA256` from the manifest-tool lock. Stage the binary from the existing
manifest-tool cache at `target/tools/manifests/helm` in the build context.
The runtime runs as UID/GID 65532.

The image archive is kept outside Git. Stage its exact manifest digest through
the target's approved image pull path. Set `verifierImage` to that pull
repository plus the pinned digest. The chart accepts that digest on either
target.

The host comparison variants can use the existing locked Node and package
dependencies and set `OCI_DRAFT_HELM` to the checksum-verified Helm binary.

## Technology comparison

- **Native Job** — The kubelet starts the verifier after the registry probe
  passes. The Job controller provides the deadline and TTL.
- **Argo and the native Job** — Argo coordinates submission and staging
  while Kubernetes owns the same registry lifecycle. It adds executor RBAC,
  an extra deadline, and another run identity. Consider this for a larger workflow.
- **Dagger** — A Dagger service can supply a fresh registry through a client
  loopback tunnel. The Kubernetes engine has its own lifecycle and permissions.
- **Rootless Podman** — A cluster-free caller can use the same verifier with
  a rootless local registry. It needs independent lifecycle evidence.
- **Tekton** — Similar controller tradeoff to Argo. A TaskRun adds executor,
  results, and sidecar behavior to qualify.
- **Chainsaw and KUTTL** — Candidates for interruption, admission, and cleanup
  checks after a Kubernetes fixture exists. They can call the same verifier.
  Helm tests also require a Helm release.
