# Kubernetes package contracts

## TL;DR

D04 supplies two reusable Helm charts and an **offline-only** local preview.
It installs nothing. D05 owns reviewed artifact/promotion selection; D06 owns
provider compatibility, live activation, credentials and observed qualification.
Never deploy the preview's synthetic image digests or documentation IP addresses.

## Package ownership

| Package | Owned resources | External prerequisites |
| --- | --- | --- |
| fleetiq-runtime | Checked-schema backend, UX edge, private Services, ServiceAccounts, HTTPS Gateway/route and NetworkPolicies | Producer images; trusted GatewayClass/controller and certificate; OIDC and database credentials/trust |
| fleetiq-data | Retained CNPG Cluster and network policy | Provider-owned CNPG operator/CRDs, retained StorageClass, separate owner/runtime credentials |
| local-preview Kustomize | Dedicated restricted namespaces and quotas | Nothing is activated; namespace ownership is qualified in D06 |

Helm owns workload parameters. Kustomize composes namespace policy without
patching Helm-owned fields. There are no controllers, CRDs, Argo Applications,
cluster RBAC, generated Secrets, migration hooks or bootstrap SQL in these packages.
The same chart sources support later local and non-local selections.
For the separate minimal-demo namespace, private TCP and support-network composition,
see [minimal-demo private networking](minimal-demo-network.md) and the
[minimal-demo database phases](minimal-demo-data.md). The demo uses the local
`fleetiq-minimal-demo-operations` chart for temporary routes and the provider's
checked bootstrap Job input. OCI publication covers the two workload charts.
The [offline rebuild-current pilot](minimal-demo-rebuild-current-pilot.md)
documents the opt-in carrier, matching route and open cutover prerequisites.

## Offline qualification

```bash
pnpm install --frozen-lockfile
pnpm manifests:install
pnpm verify manifests
pnpm check
```

Installation fetches reviewed checksum-pinned Linux x64 tools and schema
snapshots into ignored target/tools/manifests. Validation then uses real Helm
lint/template, Kustomize build and strict Kubeconform with only local schemas.
Missing tools/schemas fail; there is no PATH, remote schema or cluster fallback.
The canonical manifest receipt records source identity, tools, resource counts
and state outcomes without rendered configuration or child diagnostics.

The fixture harness validates one complete named composition: fleetiq-local and
fleetiq-data, release fleetiq, host fleet.local.test. It is not an arbitrary
environment authorization tool. D05 adds reviewed selection and D06 introduces
qualified environment inputs before any deploy command or Argo Application.

## Runtime inputs and trust

Chart defaults are deliberately incomplete. Each closed values.schema.json is
the input contract. Supply exact digest images, public DNS hostname, provider
GatewayClass, existing certificate Secret and complete OIDC configuration for
ordinary startup. Application containers use UID/GID 10001, read-only roots, no
capabilities, bounded resources and memory-backed /tmp. Ordinary workloads
disable ServiceAccount token automounting and mount no ServiceAccount tokens.

The backend executes serve --check-schema. Existing namespace-local Secrets
supply DATABASE_URL and the OIDC client secret; neither enters chart values.
The runtime database URL must use its non-DDL login, sslmode=verify-full and
sslrootcert=/etc/fleetiq/database/ca.crt. Reference a separately provisioned public
CA ConfigMap for that mount. The optional OIDC public CA is mounted independently
and augments normal TLS trust. Secret contents and certificate validity cannot
be verified offline. D06 must prove them against actual services.

The opt-in `rebuildCurrentObserver.tokenReview` selection is confined to the
fenced current-property GET during maintenance. The observer authenticates that
request through Kubernetes TokenReview. It mounts its dedicated observer
ServiceAccount's rotating Pod-projected API token and the provider-managed
`kube-root-ca.crt` for verified API TLS. A separately staged grant authorizes
that ServiceAccount only to create TokenReviews. The observer's Kubernetes
authentication is isolated from ordinary OIDC startup.
[Projected reader qualification](minimal-demo-projected-reader.md)

The gateway owns HTTPS. Its ordinary mode admits only the selected namespace/Pod
identity. Explicit Cilium mode admits the reserved ingress identity to the private
edge listener only. Browser port and Gateway listener port are independent inputs;
OIDC egress follows the actual HTTPS issuer port. See the
[qualified-local handoff](local-kubernetes-prerequisites.md) for the provider contract.
The private UX listener remains unpublished. The edge preserves the producer's same-origin API/cookie
contract. Its readiness listener binds loopback: probes use the producer's wget
command rather than an unreachable kubelet HTTP probe. Backend startup/readiness
uses /health/ready, liveness /health/live, and termination has a bounded grace.

## Data credentials and retention

CNPG's imageName retains a PostgreSQL version tag **and** a mandatory sha256 digest;
the tag conveys version metadata while the digest selects immutable bytes.
Tag-only and bare-digest PostgreSQL references fail the chart contract.
CNPG initdb creates the database owned by the migration login. Supply its existing
kubernetes.io/basic-auth Secret and a **different** existing runtime password
Secret in the data namespace. The runtime role has no ownership, elevated roles,
DDL privileges or migration-owner membership. Provision reviewed DML/ledger-read
grants after explicit migration, as required by the upstream runtime contract;
this chart does not grant those privileges or run application migrations.
The backend's connection-URL Secret lives in the runtime namespace; reference the
same runtime login without copying the migration credential into that namespace.
For an explicit per-workload cutover, see [workload-selected PostgreSQL identities](workload-database-identities.md).

The Cluster has Helm keep and Argo Prune=false,Delete=false annotations. Namespace
deletion is also disabled for ordinary Argo reconciliation. These are deletion
guards, not backups or protection from an authorized direct Kubernetes deletion.
D06 must verify the selected StorageClass/PV reclaim behavior. CNPG requires
`unsupervised` primary updates for a single instance. Multi-instance clusters use
`supervised` updates. Operator approval and observed switchover for supervised
updates belong to later release work.
Recovery and Barman/WAL backup configuration and acceptance belong to D07.

## Networks, maintenance and non-local limits

Both namespaces deny ingress/egress by default. Explicit rules cover gateway to
edge, edge to backend, runtime to database, CNPG peers/operator, cluster DNS,
OIDC HTTPS destinations and instance-manager Kubernetes API access. Select actual
provider pod labels, DNS architecture and post-translation API/issuer destinations;
offline rendering does not prove CNI enforcement, NAT behavior or isolation.
Do not replace a provider's networking stack to fit these fixtures.

maintenance=true renders both application Deployments at zero replicas while
retaining gateway, database and persistent desired state. The gateway remains
configured and has no healthy application backend. This is a reviewed maintenance
selection, not evidence that old Pods/connections have drained. D08/D10 must prove
quiescence, authorize a pinned migration separately and never undo SQL on failure.

`profile=nonlocal` requires at least two backend replicas, exactly two steady
edge replicas, and at least three database instances. The edge Deployment allows
one surge replica during rolling updates. The nonlocal chart admits only the
published UI digest recorded in `charts/fleetiq-runtime/qualified-edge.json`.
Its two OIDC routes share a 5 requests/s budget with burst 10 per immediate
transport peer, and 20 requests/s with burst 24 per edge instance. Two steady
instances plus one surge give a nominal ceiling of 60 requests/s across
instances while all three are serving. Verify the actual Gateway's handling of
terminating endpoints and in-flight connections before relying on this setting
as a serving limit. Production readiness also requires suitable quotas,
placement, durable storage, backup and evidence endpoints, authenticated
operations, and recovery goals.

## M05 delivery and qualification boundary

Optional analytics/notification workers and the private router are packaged in
Helm and normal Compose. The normal Compose device pipeline additionally provides
TCP ingestion, replay, semantic processing and current-state projection; enable it
with the combined recipe in the [analytics runbook](analytics-notifications.md).
The minimal-demo operations chart separately packages
[TCP ingestion and replay](minimal-demo-workers.md),
[semantic processing and current projection](minimal-demo-semantics.md), and
[analytics, notification, Alertmanager and archive](minimal-demo-lifecycle-workers.md).
The ordinary runtime profiles retain their existing inventory. A complete
Kubernetes device-to-alert installation requires the composed live target gates.

The qualification boundaries are:

- `pnpm check` renders actual Helm/Kustomize inputs and validates schemas, network
  policy intent, disabled/opt-in states and maintenance. It applies no resources
  and cannot prove CNI, Gateway, TLS, credentials or receiver behavior.
- `pnpm qualify` tests the real local installation and router fixture. Its
  infrastructure-only identity and legacy edge adapter cannot qualify the published
  product UX image or a real sign-in.
- `pnpm qualify:product` runs disposable Compose with real synthetic OIDC, TCP,
  browser and receiver integration. It consumes the shared Compose worker
  definitions and the published edge in `charts/fleetiq-runtime/qualified-edge.json`;
  it does not render a live Helm installation or activate the nonlocal profile.

[F-PR4 #42](https://github.com/stanimirivanov/fleetiq-deploy/pull/42) delivered the
normal Compose pipeline. [F-PR6 #44](https://github.com/stanimirivanov/fleetiq-deploy/pull/44)
qualified the admitted edge digest and bounded OIDC burst in the disposable product
fixture, with fixed two-steady/one-surge chart limits checked offline. Actual Gateway
termination behavior and serving capacity remain environment-specific.
The [PR16 completion record](../exec-plans/completed/m05-analytics-packaging.md)
closes packaging delivery, not persistent D06, nonlocal activation, production HA
or end-to-end Kubernetes acceptance.
