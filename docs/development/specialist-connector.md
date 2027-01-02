# Synthetic Grafana connector admission

This offline check tests installation of a reviewed private data source.
It never connects to a running FleetIQ instance. Use a disposable Linux
amd64 host with Node 24, a local Docker socket and the Node image from
`local/artifacts.lock.json`. Preload Grafana OSS 13.4.1 at
`grafana/grafana@sha256:5733544633c2af3000acf7cb689848aaa9a87f8562d15e3f27b3f0f1341263a7`.
The checker does not pull images or publish ports.

## Run the control first

```sh
node tools/specialist/check-connector.mjs --negative-control
```

Expect `unsigned-rejected`. Grafana must report `signatureMissing` for the
fixture and exclude it from its plugin inventory. A startup failure, API
failure or absent fixture fails the check. Never enable unsigned plugins.

## Check the maintainer build

The integrations maintainer supplies an extracted, immutable, reviewed
Linux amd64 distribution. Use [Grafana private signing](https://grafana.com/developers/plugin-tools/publish-a-plugin/sign-a-plugin/)
for the sole synthetic root `https://localhost:8443/`. This matches the
[broker](specialist-broker.md) origin. Keep signing access outside the
fixture. Never pass a signing token to these tools.

Deployment supplies a separately reviewed JSON file with four fields.
Use the exact plugin ID in `id`, signing organization slug in `org`,
numeric three-part release in `version` and lowercase SHA-256 of the signed
`MANIFEST.txt` bytes in `manifestSha256`. Obtain that digest from the approved
handoff independently of the files under test. Never derive trust from
an arbitrary directory or a pin shipped alongside it.

```sh
node tools/specialist/check-connector.mjs /path/to/dist /path/to/reviewed-pin.json
```

Only run reviewed code. The utility checks the manifest digest, private
scope, single URL, package entries, checksums and backend metadata. It
copies the approved bytes into private scratch space. It refuses links,
special files, unexpected files, over 4096 files or over 256 MiB. Use plain
ASCII package paths with letters, digits, underscores, dots or hyphens.
Each component must start with a letter, digit or underscore.

Grafana validates the signature using its bundled key in an isolated
container. A separate driver checks the configured root URL, Grafana
version, exact data source and private signature status over loopback.
Only the driver and disposable server receive a generated admin login.
The output contains the version and outcome. Retain the successful
`private-loaded` outcome with the reviewed pin and Git revision.
Failures exit nonzero. Discard failed evidence. The checker removes its
labeled containers and scratch files on exit. Discard the isolated host
after a crash or cleanup failure.

## Boundaries and rollback

This is an inventory check. It cannot certify backend execution or
Viewer access. [Issue #241](https://github.com/stanimirivanov/fleetiq-deploy/issues/241)
still requires the signed connector, a fixed broker destination, an
interactive Viewer, direct query and browser evidence, history parity,
paging, background denial, visible clearing, disconnect and reauthentication.
Do not enable a shared service on the strength of the control or inventory
result. Stop the fixture and withdraw the candidate to roll back.
Native investigation views remain available.

## Candidate build

Use the [FleetIQ History build and SDK probe](../../plugins/history/README.md)
before requesting a private signature. The `--unsigned-build` control stages the
four candidate files and requires Grafana to reject that exact plugin ID.
Neither unsigned control qualifies an installed connector.
