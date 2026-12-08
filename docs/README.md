# Documentation map

## Operating FleetIQ

Start with the [FleetIQ operator book](../book/minimal-demo/index.html) in a
browser from your checkout. It routes Compose, disposable demo infrastructure
and application, registered Job recovery, retained D06 and release maintenance.

- [Local installation](operations/local-installation.md) covers Compose setup,
  identity, trust, bootstrap, lifecycle and recovery.
- [Installed product qualification](operations/installed-product-qualification.md)
  covers disposable HTTPS/OIDC, Teltonika TCP, browser evidence and owned cleanup.
- [Minimal-demo private networking](operations/minimal-demo-network.md) and
  [PostgreSQL installation](operations/minimal-demo-data.md) cover the first
  FleetIQ-owned phases on an approved disposable target.
- [Registered Job recovery rehearsal](operations/minimal-demo-recovery-rehearsal.md)
  covers the registered target and same-Job readback.
- [Release packages](operations/release-packages.md) covers immutable OCI
  publication, producer verification and candidate and promotion contracts.
- [Private activation and recovery screen](operations/private-release-recovery-screen.md)
  compares permissions, independent custody, eligibility and cost before provisioning.
- [Registered Argo sources](operations/argo-source-graphs.md) covers role-isolated
  control graphs, locked-ref verification and live-admission limits.

## Retained D06 preparation and evidence

- [D06 qualification preparation](operations/d06-qualification.md) is the
  checklist for the proposed retained target, delegation, capacity and live gates.
- [Local Kubernetes prerequisites](operations/local-kubernetes-prerequisites.md)
  covers provider and package compatibility, publication order and D06 live gates.
- [D06 host preparation](operations/d06-host-preparation.md) and
  [Auth0 onboarding](operations/auth0-onboarding.md) cover operator-owned host,
  HTTPS and identity prerequisites.
- [D06 staged approval](operations/d06-installation-approval.md) is the
  foundation proposal and its application-release hold points.
- [Exact D06 target review](operations/d06-target-preview.md) records the dated
  offline previews, host observations and remaining installation prerequisites.
- [D06 readiness](operations/d06-readiness.md) records publication and
  verification evidence and persistent-target review inputs. The
  [earlier provider handoff](handoffs/k8s-infrastructure-d06-unblock.md) is historical.

## Architecture and contributor references

- [Architecture](../ARCHITECTURE.md) covers service and trust boundaries.
- [Packaging decision](adr/0001-local-composition.md) covers source and image authority.
- [Verification](development/verification.md) covers deterministic checks and evidence.
- [Kubernetes packages](operations/kubernetes-packages.md) covers reusable charts,
  offline preview, credentials, networking and retention boundaries.
- [Kubernetes delivery plan](exec-plans/active/kubernetes-gitops-deployment.md) covers
  D01–D14 and provider prerequisites.
- [Active delivery plan](exec-plans/active/m02-development-installation.md) covers
  remaining browser qualification and acceptance.
- [Completed work](exec-plans/completed/README.md) records the completed-plan convention.
- [Security reporting](../SECURITY.md) covers private reporting and credential handling.
- [Analytics and notification packaging](operations/analytics-notifications.md)
  covers opt-in workers, the private router, source pins and qualification limits.
