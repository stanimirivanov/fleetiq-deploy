# Native Job draft

The chart renders one resource at a time and is used with `helm template`.
Use the approved context and dedicated qualification namespace. Confirm the
live cluster and namespace identities before any writes.

1. Render with `runName`, `verifierImage`, and `inputDigest`. A unique run
   name renders the Job. Create it and capture the server-assigned UID.
2. Render with the same values plus `jobUID` and
   `--set-file reviewedBundle=<reviewed.json>`. This renders the immutable
   ConfigMap with a Job owner reference. The Pod waits for that ConfigMap.
3. Read the result only from the successful verifier in the expected owned
   Pod. Check the input digest and preserve the result before deleting the Job
   with a UID precondition. Confirm absence of the Job, Pod and ConfigMap.
   The Job deadline and TTL bound abandoned runs.

The registry uses Distribution's `inmemory` driver with a 192 MiB container
memory cap. The cap covers stored objects and registry overhead. Its root
filesystem and the cover over the image's declared `/var/lib/registry` volume
are read-only. The verifier checks that the catalog is empty before publishing.
The fixture binds the registry to Pod loopback.

The local capability probe covered the empty catalog, mounts, and effective
memory and Pod PID limits. The full OCI run still measures registry memory
and verifies lifecycle and cleanup on each target. The Docker-free target is
tracked in [infrastructure #99](https://github.com/stanimirivanov/k8s-infrastructure/issues/99).
