# FleetIQ rebuild-current private status custody

## TL;DR

Operations runs one systemd status client for a reviewed attempt on an authorized
disposable Linux host. The approved second operator runs the provider's existing
`just kind delegation "$TARGET" refresh "$ATTEMPT_SHA256"`. The rehearsal uses a
test-audience credential and the original native Job observation. The protected
FleetIQ GET and product acceptance are tracked in [#156][installed].

## Authorize and stage

Use only the authorized disposable Operations host and registered Kubernetes test
target. Record the host boundary and the live `kube-system` UID. Select the
provider checkout by reading [provider-revision][pin] and verify its exact
`HEAD` before using its launcher. Use the same reviewed target and digest for
the native Job and custody proof. Preserve the native observer, original Job
UID and 120-second launch cutoff throughout.

Operations installs the reviewed [socket][socket] and [service][service] units
and the Python files from the same FleetIQ commit. Install the code under
`/opt/fleetiq/rebuild-current-status` with root ownership and no unprivileged
writes. Use Linux with systemd credentials and Python 3.12 or later, and install
the reviewed kubectl binary in the unit's PATH. Stage the reviewed client
configuration and target kubeconfig as root-only files in
`/etc/fleetiq/rebuild-current-status`.

- `fleetiq-status` is a dedicated unprivileged Linux user. Its primary group
  `fleetiq-status-refresh` is shared with the one approved operator. The
  service-only supplementary group `fleetiq-status-private` reads the native
  Job observer export.
- Only the designated issuer belongs to `fleetiq-status-issuer`. The
  systemd socket at `/run/fleetiq-rebuild-current-issuer.sock` can activate
  the client. The client itself owns the separate read-only endpoint
  `/run/fleetiq-rebuild-current-status/refresh.sock`.
- The approved operator can read
  `/var/lib/fleetiq-rebuild-current-status/receipt.json` through the refresh
  group. Client and Operations write authority stays private. Use a protected
  local filesystem for this directory. Staging and file sync run under the
  refresh deadline. Publication reserves 500 ms for the final same-directory
  rename and a separate 200 ms for the reply. A late stage leaves the previous
  receipt intact. Qualification assumes a responsive Linux local filesystem
  for the atomic commit syscall. A filesystem or kernel stall after the syscall
  starts falls outside that bound. Host administrators, including rootful
  Docker users, are trusted. Check the operator's group, capability, sudo and
  Docker authority before claiming this boundary.

The root-owned `client.json` has the following fields.

| Field | Reviewed value |
| --- | --- |
| `version` | Integer 1 |
| `target`, `kubeSystemUid`, `attemptDigest` | Registration key, live cluster UID and 64 lowercase hex characters from the operation digest |
| `operatorUid`, `issuerUid` | Two distinct non-root numeric identities, separate from the service UID |
| `preparation` | A freshly generated 64-character lowercase hex review identifier, shared privately with the issuer |
| `serviceAccount` | Exact `namespace`, `name` and `uid` of the test ServiceAccount |
| `audience`, `expiresAt` | Test audience and approved absolute expiry ceiling (UTC ending in `Z`) |
| `job` | Original Job `namespace`, `name`, `uid`, `cutoff` (UTC ending in `Z`), and absolute `evidence` path |

The service's private `target.kubeconfig` grants GET on the exact
`kube-system` Namespace for live identity checks. The provider and native Job
observer credentials remain with their original authorities. The original
observer exports an exact native `batch/v1` Job GET to a root-owned regular
file, published atomically in a protected directory and readable by the
service. Use a service-visible path outside the client-writable state directory,
operator home, `/tmp` and `/var/tmp`. For example, use
`/var/lib/fleetiq-custody-proof/job.json`, with the directory owned by
`root:fleetiq-status-private` at mode `0750` and the file owned by the same
identities at mode `0640`. The systemd unit enables `ProtectHome` and `PrivateTmp`.
The client checks the original Job identity, provider attempt label,
creation timestamp before the cutoff, and successful completion. A failed
Job condition alone does not establish a container exit code. The provider's
independent qualification accounts for the exact Job and its owned Pod.

Publish the provider handoff under its registered lifecycle lock after live UID
verification. Use the paths above and the approved numeric operator and service
UIDs. Follow the [merged provider handoff contract][provider] for the protected
current identity, reference formats, permissions and invalidation on cluster
replacement.

## Issue, deliver and recover

Use a distinct Kubernetes issuer identity with GET on the exact namespace
identity and test ServiceAccount, plus TokenRequest CREATE for only that
ServiceAccount. An independently authorized owner prepares an inert Secret
and verifies the exact name and UID used as the TokenRequest bound object.
The witness uses its own Linux identity and kubeconfig with GET on the exact
`kube-system` Namespace, GET on the inert bound Secret by name, and TokenReview
CREATE authority. Give the witness GET on the exact rehearsal namespace as
well. When the Secret is absent, kubectl checks that namespace before treating
the object as missing. The witness verifies the live cluster UID before
submitting the token.
Test the correct and a wrong audience under this authority. Keep the witness's
material in its private memory or on a private process channel throughout the
rehearsal.

The [issuer module][issuer] is imported by the authorized Operations rehearsal
process. Supply the preparation fields from `client.json`, dropping the two
Linux UID fields and `job.evidence`. Keep the Job's original namespace, name,
UID and cutoff in `job`. Supply the exact recipient UID, issuer kubeconfig,
bound Secret name and UID, and a stable attempt journal path. The
journal parent is owned by the issuer with mode `0700`. Keep that path for the
same attempt through retirement and any reviewed renewal.

1. `Issuer.prepare()` activates the unit and verifies the systemd MainPID,
   InvocationID, kernel UID and reviewed binding over the retained connection.
2. `Issuer.issue()` checks the cluster and ServiceAccount UID and performs one
   bound TokenRequest for 600 seconds with the UID in the API request metadata.
   Select the reviewed absolute ceiling
   so the API's actual expiry fits it. `review_credential()` submits a
   TokenReview under the standalone witness identity.
3. `Issuer.deliver(lose_ack=True)` sends only on the already verified
   connection. `Issuer.confirm()` recovers the acknowledgment from the same
   systemd invocation without resending the credential.
4. `Issuer.resume()` restores only metadata under the same journal lock.
   Confirmation, resume and reviewed renewal preserve the exact original Job
   UID and cutoff. A replacement process cannot issue or deliver from the
   resumed journal. An
   unavailable confirmation leaves custody uncertain. Retire the uncertain
   credential before reviewing renewal.

Use the existing provider command as the approved second operator after the
previous command exits. Measure the complete refresh including the atomic
receipt update against the 15-second command watchdog. The test credential
establishes custody while the product projection remains unresolved.
With the client stopped, repeat the same command and verify the retained
execution observation time. For a failed or timed-out write, verify the
custody failure and compare the prior complete receipt byte for byte. Test
missing and mismatched references and evidence, another attempt, and that
the ordinary operator UID lacks issuer socket, credential-read and client
control access.

## Retire and retain evidence

Operations stops the receiving service and activation socket; an authorized
Kubernetes owner withdraws the exact original issuer grant and deletes the
exact bound Secret with UID protection. Verify all three conditions
independently.

1. The original client is stopped and its live refresh socket is unavailable.
2. The original issuer cannot mint for the approved ServiceAccount and attempt.
3. The independent witness verifies the exact original Secret UID is absent
   and the API rejects the original credential for its reviewed audience before
   natural expiry. Record the rejection time and the effective expiry.

`Issuer.retire()` invokes the three independent Operations actions and their
checks even when an earlier action fails. Pass `verify_revocation` as a callback
that forwards the in-memory original credential over the private witness
channel. The process under the witness UID calls
`review_revocation(kubeconfig, preparation, bound_secret, credential)` and
returns its credential-free evidence unchanged. Keep the issuer alive through
this review. A resumed issuer can reuse rejection evidence already recorded
before expiry. If an action or check remains incomplete, keep the exact private
journal and retry safe actions under their own authorities. The journal holds
renewal until all checks are verified.
Retirement of status custody preserves the separate native Job observer grant
and withdrawal procedures.

When observation is being withdrawn, Operations uses `publish_withdrawal()`
with the same receipt and binding, the approved service UID and operator group,
and verified retirement metadata. It atomically publishes the withdrawal time
and preserves any verified execution observation. A subsequent refresh reports
the end of live observation.

Retain only metadata in private audit and evidence. Record the intended and
observed recipient UIDs, PID and systemd InvocationID, host authority and
isolation, exact provider pin, attempt binding, issuer availability, witness
identity/audience, expiry, timings, refusal and retirement results. Report
redacted recipient and custody evidence in [provider #207][evidence].

## Offline checks

From the repository root, run the focused Linux tests and unit verification.

```sh
python3 -B -m unittest discover -s operations/rebuild-current-status
systemd-analyze verify operations/rebuild-current-status/fleetiq-rebuild-current-status.service \
  operations/rebuild-current-status/fleetiq-rebuild-current-status.socket
```

These checks exercise the local protocol and file behavior. Qualification
requires the separately authorized host, real systemd identities, registered
Kubernetes target, original Job, scoped TokenRequest and independent TokenReview.

[installed]: https://github.com/stanimirivanov/fleetiq-deploy/issues/156
[pin]: ../../operations/rebuild-current-status/provider-revision
[socket]: ../../operations/rebuild-current-status/fleetiq-rebuild-current-status.socket
[service]: ../../operations/rebuild-current-status/fleetiq-rebuild-current-status.service
[issuer]: ../../operations/rebuild-current-status/issuer.py
[provider]: https://github.com/stanimirivanov/k8s-infrastructure/blob/fd4e20060ad0355f84c89baba75544788c7b0a68/docs/minimal-delegation.md#registered-read-only-refresh
[evidence]: https://github.com/stanimirivanov/k8s-infrastructure/issues/207
