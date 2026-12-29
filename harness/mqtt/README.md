# Disposable MQTT hardware laboratory

## TL;DR

Use the default synthetic drill for generic MQTT and the [CANRover drill](canrover.md)
for exact FMS topics and controlled receipts. Never connect hardware to either run.

Run the synthetic check on a dedicated Linux Docker Engine host as an ordinary
user. It needs direct host access to internal bridge IPs, the default local
Unix socket, Compose 5.5.1, Node 24, OpenSSL 3, Python 3.11+ with TLS 1.3,
uv and private memory-backed `/dev/shm`. Disable swap or encrypt it. Use a
trusted host without other Docker users. Docker administrators can read mounts.
No installed application, OIDC, field credentials or real devices are involved.

From the deployment checkout, prepare the isolated client once and run the test.

```sh
uv venv --python /usr/bin/python3 target/mqtt-venv
uv pip install --python target/mqtt-venv/bin/python --only-binary :all: \
  --require-hashes -r harness/mqtt/requirements.txt
node harness/mqtt/lab.mjs
```

The runner checks Compose against the repository pin before accessing Docker
resources. It uses a fresh Compose project and one-day CA per protocol. It
destroys the CA key after issuance. Only the server directory enters the
broker. The internal network publishes no ports. TLS 1.2 or newer and a
trusted client certificate are mandatory on 8883. The certificate CN replaces
both the supplied username and client ID, so a second connection using the
same credential takes over its session. Issue each CN once. No administrative
listener, retained messages, broker logs or Docker logs are enabled.

## Reading the result

Require two successful summaries and exit zero. The test checks missing and
untrusted client credentials and an untrusted server using specific TLS errors.
Two clients claim the same ID. Each must still publish only its own data
and receive only its own probe receipts. A forbidden publish precedes an
allowed control. MQTT 5 must also return Not Authorized. MQTT 3.1.1 can
PUBACK a discarded write. A successful SUBACK can still filter delivery.
The expected next message at each subscriber detects cross-device leaks.

The probe uses a persistent session from its first connection (Clean Session
false or Clean Start false with 600 s expiry). With Clean Start true on the
first MQTT 5 connection the session did not resume in a trial on this pin.
The test cuts the probe socket before acknowledging a QoS 1 delivery and
gracefully restarts the broker to ensure the probe is offline. Only a fresh
alpha client connects to publish the offline message. After a second restart,
the probe must see Session Present, the original message with DUP, then the
offline message without DUP, with exact topic, bytes and QoS. These are
subscriber observations. PUBACK alone says nothing about device deletion.
Each phase must exit zero with its exact protocol and phase completion line.
To check this guard in a disposable copy, insert an immediate return at the
start of `recover()` in `probe.py`. Require a nonzero runner exit at session
recovery, no success summary and complete cleanup.

The keeper holds the bridge address and a 16 MiB tmpfs volume across broker
exits. Limits include eight connections, 64 KiB packets, one in-flight
message and up to 32 queued messages or 512 KiB per client. Exceeding limits
can lose data. The keeper sleeps for at most a day. Stopping the entire
project or rebooting the host can destroy all state. No crash durability or
capacity claim follows from a pass.

## Separate authorized physical work

Start with the [Teltonika and CANRover onboarding guide](prerequisites.md).
Complete the #210 review for the selected target before physical testing.
[Deployment #212](https://github.com/stanimirivanov/fleetiq-deploy/issues/212)
owns the per-target plan freeze, run authorization, execution and verdict.
Freeze the reviewed configuration and image, interface restrictions, device
settings and expected results first. Never reuse synthetic keys or attach a
device to a running test. Use a dedicated disconnected bench and fresh project.

1. In a private shell in this directory, disable tracing, set umask 077 and
   export `LAB_UID` and `LAB_GID` from `id -u` and `id -g`. Export `LAB_DIR`
   pointing at a new private RAM directory outside Git. Export `COMPOSE_PROJECT_NAME`
   to a unique unused name. Verify the local socket, project inventory and
   rendered model privately. Prefix every command below with
   `docker compose --env-file /dev/null -p "${COMPOSE_PROJECT_NAME:?}" -f compose.yaml`.
2. Run `up -d keeper`. Obtain its internal IP privately with Docker inspect.
   Supply `server/{ca.crt,broker.crt,broker.key}` under the private directory,
   with a serverAuth SAN matching the verified endpoint. Keep signing keys
   offline. Provision only a per-target clientAuth key, certificate and trust
   anchor over the approved channel. For the generic profile only, use CN alpha or beta and the exact
   corresponding ACL topics. Reserve probe for the independent receipt client.
3. Run `up -d --wait broker`. For a gateway on the host use the private
   bridge IP directly. For a separate target use an authorized TLS-transparent
   TCP relay bound exclusively to the isolated bench interface, firewall
   restricted to that device and port, with no routing or Internet access.
   Validate the server SAN through the relay. Stop if incompatible.
4. Disconnect the client or interrupt the bench link, leave the probe offline,
   or run `stop broker` followed by `up -d --wait broker`. Keep the keeper
   running. Record each intervention separately. A probe receipt is artificial.
   Keep bounded originals under the approved private retention policy. Never
   send raw traffic, identifiers, private paths or credentials to CI or logs.
5. Disable the relay, restore the device and revoke access. Run `down --volumes`.
   Confirm empty container, network and volume inventories filtered by
   `com.docker.compose.project`. Remove only this run's private directory.

On interruption or cleanup failure, treat the run as incomplete. Identify the
exact project by Compose working directory, labels and run window, and verify
its server bind source before repeating step 5 with those same settings.
Never prune shared resources. Start recovery with a fresh project and CA.
