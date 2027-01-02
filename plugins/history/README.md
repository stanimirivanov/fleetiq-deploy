# FleetIQ History data source

This unsigned synthetic candidate targets Grafana OSS 13.4.1 on Linux
amd64. It uses the Grafana Go SDK v0.303.3. The plugin ID
`fleetiq-history-datasource` assumes the signing organization slug
`fleetiq`. Confirm ownership before signing. If the slug differs, revise
the ID across metadata, backend, broker, tests and provisioning first.

## Build and verify

Use Node 24.18.0 and Go 1.27.3. Run from the deployment repository root
with a clean output directory. Move previous builds aside before rebuilding.
The nested module keeps the SDK out of the installation CLI.

```sh
go -C plugins/history mod download
go -C plugins/history mod verify
go -C plugins/history test -race -count=1 ./...
node tools/specialist/build-plugin.mjs
node tools/specialist/plugin-probe.mjs
node tools/specialist/check-connector.mjs --unsigned-build
```

The build produces `target/fleetiq-history-datasource/`. The separate
`target/history-probe` test driver must never ship in the plugin. The
driver starts the actual executable through the SDK protocol, dispatches
two pages through the [foreground bridge](../../tools/specialist/foreground.mjs)
and checks exact values, quality and replay refusal. The last command needs
the [pinned offline Grafana fixture](../../docs/development/specialist-connector.md)
and must return `unsigned-rejected`. Never set an unsigned plugin exception.

## Private contract

Use [provisioning.yaml](provisioning.yaml) only after signed admission.
It fixes organization 1 and the read-only UID `fleetiq-history`. Keep
Grafana private, turn off result caching and query logging, disable
anonymous access and auto-registration, and expose no generic query
endpoint. Do not configure a URL or credentials. The process opens only
the broker's Unix socket at `/run/fleetiq/history.sock`. A test host may
supply an absolute private parent in `FLEETIQ_HISTORY_SOCKET_DIR`.
Restrict the directory to the broker and its dedicated plugin worker.
Do not share it with other plugins or untrusted processes.

For each authenticated interactive refresh, the trusted server calls
[foreground](../../docs/development/specialist-broker.md#foreground-plugin-handoff)
and posts the generated body to the private Grafana `/api/ds/query`
with its supplied Viewer header and cancellation signal. The browser
must never receive the query model, raw Grafana envelope, request ID,
broker session, continuation or delegated credentials. Do not persist
the request ID in a dashboard. A normal Explore query cannot mint one.

Only one Viewer query with ref ID A can consume the short-lived binding.
An empty table means an authorized empty interval. Denial returns no
frames. Health checks deliberately report that an interactive Viewer
is required and never contact the broker. The broker owns the time
window, device and signal. The plugin emits a table with exact strings
for milliseconds and values, event basis, property, quality, value kind
and nullable source unit. This avoids numeric rounding. Clear visible
values on error, cancellation, navigation, logout and denied access.

## Handoff

[Deployment #241](https://github.com/stanimirivanov/fleetiq-deploy/issues/241)
requires the approved private signature for `https://localhost:8443/`,
an independent package pin and signed admission. Verify the actual
Grafana Viewer request and browser, including clear-on-denial, background
refusal, reconnect, cancellation and authorization changes. The SDK
probe cannot establish those checks. Do not enable installed access
until qualification and authorization are complete. To disable, stop
the bridge, withdraw the provisioning entry and plugin, and restart
the isolated instance. Native FleetIQ investigations remain available.
