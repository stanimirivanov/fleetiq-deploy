# Minimal-demo runbook draft inventory

Source lines refer to the reviewed local infrastructure-edition draft of
`book/minimal-demo/index.html` at SHA-256
`7490e5067bd5a480800acca5e434912567a2d156509cdabf4038be19a1352a5c`.
The [operator book](../../book/minimal-demo/index.html) links to the maintained
procedures. This inventory records the disposition of all 36 shell blocks and
one JSON block from the draft for [issue #193][entry].

| Block | Source line | Draft action | Disposition |
| --- | --- | --- | --- |
| 01 | 258 | Check host tools and Docker | Keep `make doctor` and reference the provider prerequisites. Infrastructure owns repeatable native host and toolchain preflight [#230][host]. |
| 02 | 278 | Clone, pin and prepare the provider | State the full reviewed pin and keep `make bootstrap`. Operations obtains a clean checkout and prepares the dependency cache. |
| 03 | 290 | Export target inputs and create private directories | Describe the reviewed target selection and private state paths. Infrastructure owns repeatable input handling [#230][host]. |
| 04 | 319 | Enter the bounded tooling scope | Reference the pinned host-admission scope procedure. Operations approves and provides the actual scope. |
| 05 | 322 | Define the provider helper and read scope and source | Use the native provider entry points and `source-digest`. Infrastructure owns structured scope and source preflight [#230][host]. |
| 06 | 346 | Assemble the admission JSON | Reference the schema and approved inputs. Infrastructure owns repeatable request preparation [#230][host]. FleetIQ Deploy supplies the demo selection and budgets. |
| 07 | 369 | Preview admission | Reference `host_admission_cli preview` under host admission. Its result checks the request structure. |
| 08 | 375 | Extract boot ID and save the observation | Reference supported `host-id` and `observe` actions. Infrastructure owns private, attempt-bound evidence capture and input reuse [#230][host]. |
| 09 | 408 | Pull the pinned node image and inspect the bridge | Reference the immutable provider profile and daemon prerequisites. Operations authorizes preparation. |
| 10 | 416 | Create the shared bridge | Route a missing bridge to the Docker owner for separate preparation. |
| 11 | 419 | Build argument arrays and preview bootstrap | Reference the single offline `minimal_bootstrap qualify` call at the chosen port. Infrastructure owns repeatable target inputs [#230][host]. |
| 12 | 428 | Execute capped bootstrap and assign receipt path | Reference the approved live `qualify` call and retain its original private bootstrap receipt and journals. |
| 13 | 453 | Parse immutable node IDs | Preserve exact identities in the provider receipt. Infrastructure owns verification and consumption of the inventory before staging [#231][stage]. |
| 14 | 475 | Define a scoped kubectl helper | Use scoped, dedicated-kubeconfig diagnostics from the provider guides when required. Operations retains custody. |
| 15 | 496 | Verify network assets and preview | Keep `make network-asset-check` and reference the `network qualify` preview and inventory. Infrastructure owns structured inventory handling [#231][stage]. |
| 16 | 505 | Loop over images and nodes | Reference the provider's separately approved native single-image procedure. Infrastructure owns verified phase staging [#231][stage]. |
| 17 | 525 | Execute the provider network gate | Reference the approved `network qualify` invocation and keep the network receipt. |
| 18 | 562 | Preview database controller assets and stage images | Keep `make database-asset-check` and the provider preview. Infrastructure owns per-node staging of its exact inventory [#231][stage]. |
| 19 | 567 | Execute the database controller gate | Reference the approved `database qualify` invocation and keep the database-controller receipt. |
| 20 | 646 | Preview delegation and stage worker images | Reference `minimal_delegation qualify` preview and its worker inventory. Infrastructure owns exact-worker staging [#231][stage]. |
| 21 | 649 | Execute the delegation and retention gate | Reference the approved `minimal_delegation qualify` invocation and keep the neutral Job, authority and retention evidence. |
| 22 | 701 | Preview the short measurement window | Reference `resource_peaks collect` preview and reviewed duration and interval. |
| 23 | 713 | Capture resource peaks and assign the receipt filename | Reference the live collector action. Operations supplies a fresh private receipt path. |
| 24 | 763 | Read Pod UID and runtime IDs | Leave the scoped native Pod read in provider counter diagnostics. |
| 25 | 765 | Compare Docker, cgroup and filesystem counters | Use provider collector evidence for the routine path and linked native diagnostics for discrepancy investigation. Infrastructure owns the evidence contract. |
| 26 | 800 | Read apps and releases Namespace identities | Use reviewed namespace inputs. FleetIQ Deploy owns expected identities and labels [#194][inputs]. Infrastructure checks its authority requirements. |
| 27 | 807 | Reconcile the apps owner label | Require guarded, reviewed reconciliation from FleetIQ Deploy [#194][inputs]. Operations applies any approved change. |
| 28 | 814 | Create the releases Namespace from a heredoc | Reference the existing workload namespace renderer. FleetIQ Deploy owns providing the separate reviewed releases Namespace [#194][inputs]. |
| 29 | 830 | Generate the Argo allowlist and preview | Keep `make delegated-argo-asset-check` and reference the provider preview. FleetIQ Deploy owns the reviewed delegation input [#194][inputs]. |
| 30 | 852 | Install dormant controllers and read status | Reference provider `install` and `status` as separate actions. Require observed closed Workflow admission and zero owned controller Pods. |
| 31 | 864 | Resume controllers for the first time | Reference the separately approved provider `resume` and its quiescence and readback checks. |
| 32 | 889 | Start the collector in the background | Require a bounded first sample before the measured cycle. Infrastructure owns the coordination [#232][cycle]. |
| 33 | 900 | Suspend and verify stopped controllers | Reference approved provider `suspend` and separate `status`. Require terminal Workflows and observed controller termination. |
| 34 | 906 | Resume after the measured suspension | Reference a separate approved `resume`. Verify restored controllers and a later sample. |
| 35 | 909 | Wait for the collector PID | Require durable end-of-window evidence. Infrastructure owns cancellation and completion handling [#232][cycle]. |
| 36 | 918 | Qualify the captured cycle | Reference the scoped `minimal_argo qualify` call with the original peak receipt. Require a complete bracketing window [#232][cycle]. |
| 37 | 1013 | Delete the exact target | Reference direct `minimal_bootstrap down` with the original selection and separate destroy approval. Registered retirement uses its own saved destroy plan. Operations keeps evidence in custody. |

[entry]: https://github.com/stanimirivanov/fleetiq-deploy/issues/193
[host]: https://github.com/stanimirivanov/k8s-infrastructure/issues/230
[stage]: https://github.com/stanimirivanov/k8s-infrastructure/issues/231
[inputs]: https://github.com/stanimirivanov/fleetiq-deploy/issues/194
[cycle]: https://github.com/stanimirivanov/k8s-infrastructure/issues/232
