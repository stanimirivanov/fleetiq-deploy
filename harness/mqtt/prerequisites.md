# Physical MQTT campaign prerequisites

**Stop before testing.** No campaign is approved.
[Deployment #210](https://github.com/stanimirivanov/fleetiq-deploy/issues/210)
remains open and [#212](https://github.com/stanimirivanov/fleetiq-deploy/issues/212)
is blocked. Pending means confirmation is outstanding. Hardware availability
is unknown.

| Target | Tuple and tools | Physical access | Campaign approval | Custody and retrieval | Reviewed references |
| --- | --- | --- | --- | --- | --- |
| Teltonika tracker | Pending | Pending | Unapproved | Pending | Pending |
| Programmable gateway | Pending | Pending | Unapproved | Pending | Pending |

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
   its digest. Stop on mismatch. Record the witnessed access, retrieval result and review
   date privately against the same target and approval. A sample proves
   only that retrieval works.

Update each row only after review. Publish only prerequisite status and
reviewed opaque references to private records. Keep identities, identifiers,
settings, credentials, locations, private paths, evidence and approvals out of Git, CI
and logs. Keep credentials out of evidence as well.

## Handoff to physical characterization

Require both rows complete and approvals current before clearing #210.
Stop if either target changes, access or retrieval fails, or permission is
missing, expired or withdrawn. Recheck affected records before proceeding.
Neither a synthetic pass nor [TCP evidence](https://github.com/stanimirivanov/fleetiq-deploy/issues/59)
can satisfy these checks.

Campaign approval alone does not permit capture. Under #212, freeze a separate
plan for each target and attempt under the
[platform MQTT v1 contract](https://github.com/stanimirivanov/fleetiq-platform/blob/9401220b9ec5cc10521d0914055eca9a7ffb6982/contracts/hardware/mqtt/v1/README.md).
After freeze and before the run window, obtain independent private authorization
binding the plan digest, isolated-device scope, custody, window and byte cap
within the campaign limits. Confirm current permission and obtain the
authorization digest separately from the custodian before following the
[physical procedure](README.md#separate-authorized-physical-work).
