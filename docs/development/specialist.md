# Synthetic specialist sign-in

Run `node tools/specialist/qualify.mjs` with the repository Node version,
OpenSSL and a local Linux Docker daemon at /var/run/docker.sock. Preload
the Keycloak 26.8.2 digest in qualify.mjs and the Node image in
local/artifacts.lock.json. Use an isolated test host. The fixture never pulls
images. A normal run removes its labeled containers and private scratch
directory even on a failed assertion. After a host crash discard the test host.

The driver and issuer share a loopback-only network. A temporary certificate
is trusted only in the driver container. No callback listener or host port
is opened. The test stops at the HTTPS redirect, checks state and issuer,
and redeems the code with the verifier and generated confidential secret.
It checks each access token with authenticated introspection, revokes one
and checks its sibling. No raw diagnostics, tokens or passwords are evidence.

## Handoff to the broker

Use the exact issuer `https://127.0.0.1:9443/realms/specialists` within the
fixture namespace. The only redirect is `https://localhost:8443/callback`.
Match issuer and subject exactly. The customer can authenticate to the
fixture provider and must fail specialist admission. The static subjects
in realm.mjs are test inputs, never a live authorization decision.

The provider token targets only the broker. The broker still needs live
session and roster checks, FleetIQ registration and a separate delegated
history credential. Do not send this token to Grafana or the history reader.
This synthetic exercise provides no production realm, MFA, customer access
or changes to native FleetIQ sign-in.

## Foreground panel contract

Run `node --test tools/tests/panel.test.mjs` to exercise the isolated
[panel adapter](../../tools/specialist/panel.mjs). No Grafana installation,
signed connector, browser route or production authority is included.

Construct one adapter per fixed panel and login on the trusted server.
Supply the opaque broker login, exact Viewer mapping, reviewed query and
a synchronous renderer. The renderer must erase values on `null`. Only
a complete authorized traversal can emit an array. An empty array means
no hot observations. Preserve event basis, quality and lossless values.
Do not cache results or send the login, continuation or token to the browser.

Only the trusted connector can translate a verified interactive request
to `refresh('foreground')`. That argument cannot authenticate a browser.
Invoke `close()` on disconnect, revocation, navigation or logout. Create a
new adapter after login. A replacement refresh aborts the previous signal.
The adapter passes it as the third argument to the broker read and ignores
late replies. The [broker](https://github.com/stanimirivanov/fleetiq-deploy/issues/271)
must propagate cancellation to its transport before installed qualification.

The synthetic limit is four pages of at most 100 observations and 1 MiB
per page. A continuation beyond that bound clears the panel. Narrow the
time range instead of presenting a partial result. The
[private reader](https://github.com/stanimirivanov/fleetiq-platform/issues/813)
authorizes each page and its release. [Connector qualification](https://github.com/stanimirivanov/fleetiq-deploy/issues/241)
must still prove the signed foreground binding, wire compatibility, actual
upstream cancellation and visible panel clearing through Grafana. Discard
the adapter to roll back. Native FleetIQ is unchanged.

## Signed connector admission

Before any query test, run the [isolated Grafana check](specialist-connector.md).
The unsigned control must produce an explicit signature refusal. Keep the
connector disabled until the separate signed build and interaction checks pass.
