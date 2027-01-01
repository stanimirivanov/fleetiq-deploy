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
