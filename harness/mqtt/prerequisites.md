# MQTT device onboarding

## TL;DR

Start with CANRover. Teltonika is deferred until a tracker is available. The **Teltonika tracker** and
**CANRover**, a custom device, have independent records. Neither has an
approved physical campaign yet. A software gateway is a separate reference
publisher. Its capabilities tell us nothing about CANRover's firmware.

## Work already completed

| Evidence | What we can reuse | What to check on a device |
| --- | --- | --- |
| [Protocol research](https://github.com/stanimirivanov/fleetiq-platform/pull/721) | Broker selection and published firmware capabilities | Actual CONNECT, TLS, QoS and payload |
| [Evidence contract](https://github.com/stanimirivanov/fleetiq-platform/pull/733) | Versioned plans, case expectations and report checks | Independent observations and retrievable originals |
| [Isolated laboratory](https://github.com/stanimirivanov/fleetiq-deploy/pull/215) | Synthetic MQTT 3.1.1 and 5.0 delivery, mutual TLS, ACLs, persistent sessions and redelivery | Publisher buffering, retry identity and deletion trigger |

Software work can start now. Run the [synthetic lab](README.md) independently.
[Platform #724](https://github.com/stanimirivanov/fleetiq-platform/issues/724)
defines a provisional profile for a software gateway with a durable queue.
[Simulator #110](https://github.com/stanimirivanov/fleetiq-simulator/issues/110)
exercises that profile without assigning either device a wire format.

## Choose a target

| Candidate | Compatibility evidence | Next action |
| --- | --- | --- |
| Teltonika tracker | Model and firmware unconfirmed. [FTC305](https://wiki.teltonika-gps.com/view/FTC305_Mobile_network) documents firmware-dependent MQTT TLS. The [FMB920 AWS guide](https://wiki.teltonika-gps.com/view/FMB920_Getting_Started_with_AWS_IoT_Core) describes evaluation firmware. | Read the actual model, build, configurable broker, certificate options, codec and confirmation method. Neither example selects a unit. |
| CANRover | Custom device. Publisher role, transport, payload and storage behavior unconfirmed. | Identify the board and build, configuration method, data source, queue, event key and receipt handler. Do not assume a Teltonika codec or gateway role. |

For both targets, physical access and private retrieval have yet to be verified.
No reviewed target references have been supplied.

Copy this inventory **privately** once per device. Use `unknown` for unanswered
items. Discovery needs no traffic capture. Never put secrets in this form.

```yaml
target: Teltonika or CANRover
available: unknown
model_and_board_revision: unknown
firmware_and_settings_revision: unknown
provisioning_tool_and_version: unknown
network_and_private_route: unknown
mqtt_versions_tls_client_certificate_qos: unknown
payload_codec_and_batching: unknown
event_key_and_reboot_persistence: unknown
receipt_and_queue_deletion_rule: unknown
can_restore_settings_and_reboot: unknown
```

If the device can reach the lab over a private route and supports the broker's
mutual TLS and topic restrictions, evaluate direct publishing. Use the private
bridge for a host process or the [restricted bench relay](README.md#separate-authorized-physical-work)
for a separate unit. For cellular links confirm private routing first.
If the device needs translation or cannot retain records until a matching
receipt, evaluate a separate gateway that stores records durably before
acknowledging the upstream sender. Verify that handoff independently.
Keep the lab listener private and retain its authentication requirements.

## Private review for each target

1. **Operator** — Identify one physical unit. Record its exact model, hardware
   revision, firmware build, configuration and candidate codec versions.
   List available provisioning tools and versions, how to apply settings
   and how to restore the unit. Have the independent reviewer witness access
   to that unit and match it to the private record before any test.
2. **Owner** — Approve the named operator, custodian and independent reviewer,
   validity period, isolated private network and interfaces. Specify allowed
   disruptions individually (link loss, broker restart, device reboot),
   capture sources, permitted data and byte limit. Record exclusions and
   how to check for revocation. No permission extends to another target.
3. **Custodian** — Obtain owner approval for immutable private storage, who
   can write and read, retention deadline, disposal and retrieval procedure.
   Stage a harmless sample under that policy and give the reviewer its
   expected digest through a separate trusted channel.
4. **Independent reviewer** — Using your own approved access and the
   documented procedure, retrieve the sample from that store and compare
   its digest. Stop on mismatch. Record the witnessed access, retrieval result
   and review date privately against the same target and approval. A sample proves
   only that retrieval works.

Update each target independently after review. Publish only prerequisite status and
reviewed opaque references to private records. Keep identities, identifiers,
settings, credentials, locations, private paths, evidence and approvals out of
Git, CI and logs. Keep credentials out of evidence as well.

## From first access to installed qualification

1. **[Deploy #210](https://github.com/stanimirivanov/fleetiq-deploy/issues/210)**
   records the first independently reviewed target. Repeat the same review
   for every additional target. One device never authorizes another.
2. **[Deploy #212](https://github.com/stanimirivanov/fleetiq-deploy/issues/212)**
   uses [the FMS laboratory profile](canrover.md) and `characterization-2`
   for a confirmed direct CANRover publisher. Keep `characterization-1`
   for compatible v1 roles. Resolve any mismatch before reporting.
3. Observe CONNECT, credential and topic denials, framing, batching, QoS 1
   and event identity. Allow PUBACK and withhold receipts. Use fresh events
   for link loss, broker restart and physical reboot. Compare the retried
   key and stable bytes with the original. Observe the queue directly or by
   independent trace. Silence cannot establish deletion.
4. Send a matching controlled receipt in its own case. Record the deletion
   trigger, restore settings, revoke temporary access and verify cleanup.
   Deletion on PUBACK rules out direct recoverable delivery. Unknowns stay
   incomplete. A probe cannot demonstrate FleetIQ acceptance.
5. Reconcile one reviewed result with the selected protocol profile before
   selecting that path. [Deploy #214](https://github.com/stanimirivanov/fleetiq-deploy/issues/214)
   is deferred pending the new installation procedure and #213. Require a
   fresh `installed-2` plan for direct CANRover or `installed-1` for compatible
   v1 roles through durable storage, the actual receipt and Inspect. Field support needs separate field evidence.

Recheck access, retrieval and current approvals for the selected target on
every attempt and after any change. Never rely on expired or withdrawn
permission, [TCP results](https://github.com/stanimirivanov/fleetiq-deploy/issues/59)
or synthetic results as physical MQTT evidence.

Campaign approval alone does not permit capture. Under #212, freeze a separate
plan for each target and attempt under the appropriate contract. Direct
CANRover uses [v2](canrover.md) with the custody rules of the
[platform MQTT v1 contract](https://github.com/stanimirivanov/fleetiq-platform/blob/9401220b9ec5cc10521d0914055eca9a7ffb6982/contracts/hardware/mqtt/v1/README.md).
After freeze and before the run window, obtain independent private authorization
binding the plan digest, isolated-device scope, custody, window and byte cap
within the campaign limits. Confirm current permission and obtain the
authorization digest separately from the custodian before following the
[physical procedure](README.md#separate-authorized-physical-work).
