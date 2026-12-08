# Disposable Infrastructure edition verification

[Deploy #195][proof] remains open. The [operator book][book] now uses the
supported preparation, staging, namespace reconciliation and cycle commands.
One authorized run from clean private state through owned retirement remains
pending. The separate [registered Job rehearsal][registered] keeps its own
provider profile and evidence.

## Procedure rehearsal

The [operator command](../../book/minimal-demo/index.html#procedure-rehearsal)
uses an empty private directory, the pinned provider sources and the existing
offline fixtures. It runs the bootstrap, network, database, delegation, Argo
install and removal previews. The FleetIQ renderer supplies the namespace
list and delegation. The Argo preview supplies the reviewed worker image list
to the staging fixture, and the cycle preview consumes that staging receipt
and verifies the exact same delegation digest.

The staging and cycle fixtures exercise stale approval refusal and evidence
retention on interruption. The attempt succeeds when `result.json` reports
`status: passed` and all phase checkpoints exist. Each checkpoint records
`mode: procedure-rehearsal`, `liveAdmission: false` and
`installedAcceptance: false`. These verdicts record a rehearsal of the
procedure. The live qualification for [Deploy #195][proof] remains a separate
run on the admitted capped profile.

## Offline verification on 2026-12-08

| Check | Result |
| --- | --- |
| Operator book | Static HTML, relative links and pinned provider document paths and anchors passed. |
| FleetIQ namespace contract | All 47 focused renderer and namespace reconciliation tests passed with pinned Node v24.18.0, including the provider-created apps handoff, conflicting metadata, and stale approval. Scoped Biome passed with pnpm 12.5.1. The offline manifest checker validated both rendered Namespace schemas. |
| FleetIQ structural verification | The initial runbook revision passed `pnpm check` with Node v24.18.0 and pnpm 12.5.1, including all 494 tests and the pinned native renderers. |
| Hosted OCI qualification | The hosted Linux package round trip remains pending. |
| Provider gate pin | The cold-bootstrap source digest was `sha256:23fda69df2225a3bd444caaefaf18e5a2a12c4dde11cee7109633f6c58541475`. Provider gate previews used empty synthetic state, including the FleetIQ-rendered delegation for the Argo preview, and reported `execution: not-performed`. |
| Provider coordination pin | All 42 preparation, image staging and measured cycle tests passed against the committed pin using fixtures. The checksum installer verified kind v0.31.0 and kubectl v1.35.0 in private scratch. |

The focused FleetIQ checks used `node --test tools/tests/minimal-demo-argo.test.mjs`
and `pnpm exec biome check` on the two changed JavaScript files. The initial
manifest check used the pinned Helm, Kustomize, Kubeconform and Conftest binaries.
Local Git exclusions kept the unrelated private files outside structural
verification's candidate inputs.

## Read-only host assessment

At 2026-12-08T06:30:23Z, one `/proc/meminfo` read showed
`MemAvailable` of 7,738,296 kB (7.38 GiB). The absent nodes and host floor
alone require 16 GiB before browser and tooling allowances. The current tooling
cgroup is unbounded, `/tmp` is tmpfs, and the ordinary operator cannot read the
daemon mount namespace, process file descriptors or host containerd socket
needed for the physical-store checks. The daemon had the pinned node image and
shared bridge. An ext4 filesystem was present. A compliant attempts root and
physical accounts still need to be reviewed.

These are observations from preflight. There is no live admission receipt or
approved disposable target. Operations owns selecting a host with sufficient
memory, accounted ext4 paths, an enforced tooling scope and specifically
authorized read access, then reviewing a fresh provider admission before asking
for bootstrap approval. Container and cluster mutations, a measured cycle and
owned retirement remain unrun.

## Operator decisions and remaining manual steps

- Operations reviews the target, actual host reservations and bounded timing,
  then captures the prep, staging and action approvals described in the book.
  The pinned provider guide still uses inline Python for deriving the tooling
  cgroup and disk physical IDs. Infrastructure owns the remaining maintained
  command gap for those inputs. [Host preparation][preparation]
- Operations transfers the documented producer inventory field per phase,
  verifies placement, and approves its emitted digest. FleetIQ Deploy selects
  the reviewed template and renders namespace inputs. The Infrastructure-approved
  bootstrap operator checks the original cluster, worker and each Namespace
  identity or absence before its own reconciliation approval. [Phase staging][staging] ·
  [Namespace procedure][namespace]
- Operations checks quiescence, records the two prompted cycle approvals, and
  compares the linked receipts. Before and after separate teardown approval,
  Operations compares exact node, volume, loopback listener and unrelated
  resource observations. [Cycle and retirement procedure][retirement]

For the eventual run, record the two revisions, selected target and original
identities, phase verdicts, exact approval decisions, receipt paths and any
unexpected or undocumented step in the private attempt record. Operations retains
the original bootstrap receipt, owner journals, successful and incomplete
receipts, and retirement observations. Publish sanitized findings and owner
links in [Deploy #195][proof]. Keep kubeconfig, credentials, raw provider output
and private state in Operations custody.

[proof]: https://github.com/stanimirivanov/fleetiq-deploy/issues/195
[book]: ../../book/minimal-demo/index.html#disposable
[registered]: https://github.com/stanimirivanov/fleetiq-deploy/issues/156
[preparation]: https://github.com/stanimirivanov/k8s-infrastructure/blob/4d7b0b10d2f7e674324cf57675c71d4a663163ab/docs/minimal-preparation.md#prerequisites-and-reviewed-values
[staging]: https://github.com/stanimirivanov/k8s-infrastructure/blob/4d7b0b10d2f7e674324cf57675c71d4a663163ab/docs/minimal-preparation.md#stage-reviewed-images
[namespace]: ../operations/minimal-demo-argo.md
[retirement]: https://github.com/stanimirivanov/k8s-infrastructure/blob/4d7b0b10d2f7e674324cf57675c71d4a663163ab/docs/minimal-argo-lifecycle.md#interrupted-cycles-and-teardown-evidence
