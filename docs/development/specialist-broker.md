# Isolated specialist broker

Run `node --test tools/tests/broker.test.mjs` on the repository Node version
with OpenSSL. Each test creates fresh ephemeral signing and TLS keys, a
[synthetic roster](specialist-roster.md) and a loopback TLS 1.3 authority.
There is no installed route, default enrollment or real provider connection.

## Boundaries

1. Compose `ingress` with a fresh `broker` and a trusted fixed dashboard
   renderer. The handler accepts only a login, the exact issuer callback,
   the dashboard and same-origin POST logout. Forward only the returned
   Viewer header over an isolated link. Never forward cookies, user headers,
   a caller-selected URL or upstream response headers. Disable all other
   Grafana ingress, independent sessions, auto-signup and anonymous access.
2. Keep the opaque binding in the host-only HTTPS cookie. Send only the
   challenge, nonce and state with the authorization request. The synthetic
   exchange peer represents the confidential [Keycloak adapter](specialist.md).
   It must redeem the code exactly once with the verifier and validate issuer,
   client, nonce, subject, independent session and expiry. The test peer
   simulates code redemption. The separate Keycloak exercise tests real OIDC.
3. The authority must commit the exact registration to
   [Platform #812](https://github.com/stanimirivanov/fleetiq-platform/issues/812)
   before replying. Match the original actor by trusted authority and exact
   subject, never a request actor. Refuse uncertain commit, identity revision
   changes, conflicting retry or closed session. Every response binds the
   SHA-256 digest of the exact request bytes, random challenge and issuance
   over authenticated TLS. The synthetic peer acknowledges these operations
   in memory. It does not establish durable PostgreSQL integration.
4. Sign the base64url claims segment with the isolated Ed25519 key only
   after acknowledgement. Keep both segments server-side. The authority
   must verify the pinned key, profile, active custody, eligibility generation,
   expiry and exact tenant grant independently for the
   [reader](https://github.com/stanimirivanov/fleetiq-platform/issues/813).
   No refresh, offline access or shared result cache. Forward only the
   server-bound foreground page to `read`. Do not expose it as a browser
   route. [Connector qualification](https://github.com/stanimirivanov/fleetiq-deploy/issues/241)
   must bind the interactive request and clear visible results on denial.

## Recovery

Remove local access before requesting durable closure. Never redirect on
uncertain closure. Stop the instance to invalidate pending and active access
on custody loss, key compromise or adapter changes. Withdraw old trust,
close affected bindings at the authority and rotate credentials before a
fresh sign-in. Keep the witness outside the restore set. No test establishes
production recovery, signed plugin compatibility or installed Grafana behavior.
Discard the isolated fixture to roll back. Native FleetIQ is unchanged.

## Foreground cancellation

Pass the panel's optional third argument unchanged to
`read(login, query, signal)`. A pre-cancelled read never dispatches a page.
Cancelling during history transfer closes that request's TLS connection.
The existing five-second limit still applies. Cancellation never authorizes
release of a buffered reply. Status checks already in flight finish under
their own deadline so a concurrent denial still invalidates the login.
A cancelled page by itself does not end a healthy session.

The loopback fixture observes the server socket close during an incomplete
response. This does not establish that the database stopped processing, or
that an installed Grafana disconnect reaches the adapter. Verify both
boundaries before enabling the [connector](https://github.com/stanimirivanov/fleetiq-deploy/issues/241).

## Foreground plugin handoff

For the isolated synthetic pilot, create one
[bridge](../../tools/specialist/foreground.mjs) per fixed panel. Supply the
same broker used for login, a reviewed query and an absolute Unix socket
path in a fresh directory owned by the process with mode 0700. Only the
broker and its trusted Grafana worker may share this directory. Never
publish this interface on TCP.

The trusted server invokes `foreground(login, signal, dispatch)` only for
an authenticated interactive refresh. Bind the signal to the client lifetime.
Send the generated headers and body to the private Grafana query API
with the supplied abort signal. Do not forward browser headers, query
models or arbitrary destinations. Do not log, cache, save or expose query
bodies. The single-use request ID belongs only on the server. Pass back
only reviewed frame fields after the final broker check. Clear values
on cancellation, denial or logout.

The plugin sends one empty POST to `/history` with `X-FleetIQ-Request`
and `X-FleetIQ-Viewer`. First use consumes the ID, even on Viewer mismatch.
The binding ends when dispatch finishes, on disconnect, after 30 seconds
or when the bridge closes. The broker owns all paging and login checks.
An authorized result is a JSON array, including an empty array for no
observations. Denial carries no data. Discard in-flight responses on error.
Call `close()` before removing the private directory.

Run `node --test tools/tests/foreground.test.mjs` for the socket contract.
This adds no installed ingress. The signed plugin and actual browser
handoff remain under [#241](https://github.com/stanimirivanov/fleetiq-deploy/issues/241).
Rollback closes the bridge and retains native investigations.
