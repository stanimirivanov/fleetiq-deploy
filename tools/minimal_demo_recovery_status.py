"""Operations-side wiring for the disposable, registered #156 rehearsal."""

import argparse
import base64
from contextlib import ExitStack, contextmanager
from dataclasses import asdict
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import time

from tools.minimal_demo_recovery_io import (
    bounded_child, bounded_output, decode_record, locked_capture, open_private,
    read_private, read_private_bytes, remaining, trusted_parent, write_private,
)
from tools.minimal_demo_recovery_job import (
    ApprovedJob, ExecutionObservation as JobExecution, JobCapture, JobObserver, KubectlRead, UUID,
)
from tools.minimal_demo_recovery_projection import ProjectionWindow, ReaderBinding, ReaderEndpoint, observe_projection
from tools.minimal_demo_refresh_service import ExecutionObservation, RefreshBinding, RefreshReceipt, RefreshService


PROVIDER = "e63865a8b02074ebc979b15e270c7b627e6fa64e"
CLOSURE_PROVIDERS = frozenset({
    PROVIDER,
    "67b6ad6b5612df1847f8dc916160c05604a4139a",
    "a2d6456c0615e8e6ca6753abb919e665764c8bce",
})
LEGACY_PROVIDER = "68654948090b3407829732d2834f3b138a4a89dd"
RECOVERY_PROFILE = "kind-recovery-qualification"
KUBERNETES_UTC_SECOND = re.compile(r"[0-9]{4}(?:-[0-9]{2}){2}T[0-9]{2}(?::[0-9]{2}){2}Z")
CLUSTER_PATH = "/api/v1/namespaces/kube-system"
ROLES = {"target", "job", "pods", "projection"}
SYNTHETIC_TENANTS = {"tenant-recovery-normal": "01", "tenant-recovery-lost-response": "02"}
WRITERS = (
    "backend", "edge", "ingest-tcp", "replay-worker", "semantic-worker",
    "project-current", "analytics-worker", "notification-worker", "archive-worker", "alertmanager",
)
OPTIONAL_ANALYTICS = ("analytics-worker", "alertmanager")
DIGEST = re.compile(r"[0-9a-f]{64}")
DNS_NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
NORMAL_SIGNAL = "normal-job-terminal.json"
NORMAL_EVIDENCE = "normal-job-terminal-evidence.json"


def _utc(value=None):
    return (value or datetime.now(timezone.utc)).isoformat().replace("+00:00", "Z")


def _stamp(value):
    if not isinstance(value, str) or not value.endswith("Z"):
        raise ValueError("A UTC evidence timestamp is required")
    return datetime.fromisoformat(value)


def _deadline_at(stamp):
    tick = time.monotonic_ns()
    return tick + int((stamp - datetime.now(timezone.utc)).total_seconds() * 1_000_000_000)


def _digest(record):
    return hashlib.sha256(json.dumps(record, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()).hexdigest()


def _kube_identity(binary, descriptor, context, deadline):
    command = [binary, "--kubeconfig", "/proc/self/fd/8", "--context", context]
    cluster = ".clusters[0].cluster"
    user = ".users[0].user"
    paths = [
        f"{cluster}.server", f"{cluster}.certificate-authority-data",
        f"{cluster}.insecure-skip-tls-verify", f"{cluster}.proxy-url", f"{cluster}.tls-server-name",
        f"{cluster}.certificate-authority", f"{user}.client-certificate", f"{user}.client-key",
        f"{user}.tokenFile", f"{user}.exec.command", f"{user}.auth-provider.name", f"{user}.as",
        f"{user}.as-uid", f"{user}.as-groups", f"{user}.as-user-extra",
    ]
    jsonpath = r'{"\n"}'.join("{" + path + "}" for path in paths)
    options = {"descriptors": ((descriptor, 8),)}
    fields = bounded_output(
        [*command, "config", "view", "--minify", "--raw", "-o", f"jsonpath={jsonpath}"],
        65_536, deadline, **options,
    ).decode().split("\n")
    server, ca, skip, *redirects = fields
    if len(fields) != len(paths) or skip not in ("", "false") or any(redirects) or not ca:
        raise ValueError("Operations kubeconfigs require self-contained credentials and reviewed TLS")
    who = bounded_output(
        [*command, "--request-timeout=3s", "auth", "whoami", "-o", 'jsonpath={.status.userInfo.username}'],
        512, deadline, **options,
    ).decode()
    return server, hashlib.sha256(base64.b64decode(ca, validate=True)).hexdigest(), who


class RehearsalStatus:
    def __init__(self, config, files):
        self.config = config
        self.files = files
        self.clients = None
        handoff = read_private(config["registeredHandoff"])
        operation = read_private(config["operation"])
        self.target = target = handoff["target"]
        self.consumer = consumer = handoff["consumer"]
        self.context = handoff["context"]
        self.provider_revision = handoff.get("providerRevision")
        if (
            self.provider_revision not in CLOSURE_PROVIDERS | {LEGACY_PROVIDER}
            or handoff.get("outcome") != "qualified"
            or handoff.get("profile") != RECOVERY_PROFILE
            or set(handoff.get("capabilities", {})) != {"network", "database", "workflows", "audit"}
            or target != operation.get("target")
            or self.context != f"kind-{target['clusterName']}"
        ):
            raise ValueError("The operation must use the exact qualified registered handoff")

        self.binding = RefreshBinding(target["registration"], target["kubeSystemUid"], config["attemptDigest"], config["operatorUid"])
        self.approved = ApprovedJob.from_operation(operation, consumer, f"sha256:{self.binding.attempt_digest}")
        if config["operatorUid"] == os.geteuid() or os.geteuid() == 0:
            raise ValueError("Use a dedicated non-root status service identity")
        if not Path(config["kubectl"]).is_absolute():
            raise ValueError("An absolute path to the reviewed kubectl is required")

        tenant, = [
            item["value"] for item in operation["podSpec"]["containers"][0]["env"]
            if item["name"] == "FLEETIQ_PROJECTION_REBUILD_TENANT"
        ]
        normal_signal = config.get("normalCompletionSignal", False)
        if type(normal_signal) is not bool or (normal_signal and tenant != "tenant-recovery-normal"):
            raise ValueError("The completion signal is only for the normal rehearsal case")
        self.property_path = f"/api/v1/tenants/{tenant}/assets/asset/properties/electrical.voltage/versions/1/current"
        reader = config["reader"]
        reader_name = f"fleetiq-projection-reader-attempt-{SYNTHETIC_TENANTS[tenant]}"
        self.reader_binding = ReaderBinding(
            f"{consumer}-apps", reader_name, reader["uid"], reader_name,
            f"{target['clusterName']}-worker", reader["workerUid"], target["kubeSystemUid"],
        )
        if reader["name"] != reader_name or any(
            not UUID.fullmatch(reader[key]) for key in ("uid", "workerUid", "serviceAccountUid", "statusRoleBindingUid")
        ):
            raise ValueError("The reader must belong to the approved rebuild tenant")
        self.reader_pod = read_private(reader["approvedPod"])
        spec = self.reader_pod["spec"]
        container, = spec["containers"]
        reviewed_program = (
            Path(__file__).resolve().parents[1] / "charts/fleetiq-runtime/files/projection-reader-recovery.py"
        ).read_text().removesuffix("\n")
        if (
            self.reader_pod["apiVersion"] != "v1" or self.reader_pod["kind"] != "Pod"
            or self.reader_pod["metadata"]["name"] != reader_name
            or self.reader_pod["metadata"]["namespace"] != self.reader_binding.namespace
            or spec["serviceAccountName"] != reader_name or spec["automountServiceAccountToken"] is not False
            or spec["activeDeadlineSeconds"] != 600 or container["name"] != "reader"
            or container["command"] != ["python3", "-I", "-u", "-c"]
            or len(container["args"]) != 5
            or container["args"][0] != reviewed_program or container["args"][4] != self.property_path
        ):
            raise ValueError("Reader approval differs from the exact synthetic property and program")
        observer = operation["observer"]
        if observer != {"kind": "ServiceAccount", "namespace": self.approved.namespace, "name": "recovery-job-observer"}:
            raise ValueError("The operation must use the dedicated Job observer principal")
        self.subjects = {
            "target": f"system:serviceaccount:{consumer}-apps:recovery-clock-witness",
            "job": f"system:serviceaccount:{consumer}-data:recovery-job-observer",
            "pods": f"system:serviceaccount:{consumer}-data:recovery-job-pod-witness",
            "projection": f"system:serviceaccount:{consumer}-apps:{reader_name}-status",
        }
        audit = handoff["capabilities"]["audit"]
        self.audit_policy_sha256 = audit.get("policySha256")
        self.audit_scope = audit["scope"]
        if not set(self.subjects.values()).issubset(self.audit_scope["metadataUsers"]):
            raise ValueError("The registered audit scope must include every recovery read identity")

    def connect(self, deadline):
        if self.clients is not None:
            return
        configs = self.config["kubeconfigs"]
        if set(configs) != ROLES or len(set(configs.values())) != len(ROLES):
            raise ValueError("Each read role requires its own approved kubeconfig")
        expected_cluster = self.config["apiServer"], self.config["publicCaSha256"]
        if not re.fullmatch(r"https://127\.0\.0\.1:[1-9][0-9]{0,4}", expected_cluster[0]) or not DIGEST.fullmatch(expected_cluster[1]):
            raise ValueError("Use the reviewed registered loopback API and public CA digest")
        binary = self.config["kubectl"]
        clients = {}
        with ExitStack() as pending:
            for role, path in configs.items():
                with trusted_parent(path) as directory:
                    descriptor = open_private(path, directory)
                pending.callback(os.close, descriptor)
                if _kube_identity(binary, descriptor, self.context, deadline) != (*expected_cluster, self.subjects[role]):
                    raise ValueError("Read identity or TLS differs from the reviewed target")
                clients[role] = KubectlRead(binary, "/proc/self/fd/8", self.context, kubeconfig_fd=descriptor)
            self.observer = JobObserver(
                self.approved, clients["target"], clients["job"], clients["pods"],
                runtime_image_config_digest=self.config.get("runtimeImageConfigDigest"),
                runtime_kind_import_alias=self.config.get("runtimeKindImportAlias"),
            )
            self.endpoint = ReaderEndpoint(self.reader_binding, clients["projection"], clients["target"], approved_pod=self.reader_pod)
            self.files.enter_context(pending.pop_all())
        self.clients = clients

    def get_capture(self, *, directory=None):
        return JobCapture(**read_private(self.config["jobCapture"], directory=directory))

    def current_uid(self, deadline):
        self.connect(deadline)
        current = self.clients["target"].get(CLUSTER_PATH, deadline)
        metadata = current.get("metadata", {})
        if metadata.get("name") != "kube-system" or metadata.get("deletionTimestamp") or current.get("status", {}).get("phase") != "Active":
            raise ValueError("Could not verify the registered target is live")
        return metadata["uid"]

    def job(self, deadline):
        try:
            capture = self.get_capture()
        except FileNotFoundError:
            return ExecutionObservation("unverified")
        result = self.observe_original_job(capture, deadline)
        observed_at = _utc() if result.state in ("running", "exited-zero", "exited-nonzero") else None
        return ExecutionObservation(result.state, observed_at)

    def observe_original_job(self, capture, deadline):
        path = self.config["podCapture"]
        binding = self.binding.record() | {"jobUid": capture.job_uid}
        try:
            record = read_private(path, publication_deadline=deadline)
        except FileNotFoundError:
            pod_uid = None
        else:
            if not isinstance(record.get("podUid"), str) or record != binding | {"podUid": record["podUid"]}:
                return JobExecution("unverified")
            pod_uid = record["podUid"]
        result = self.observer.observe(capture, deadline, original_pod_uid=pod_uid)
        if pod_uid is None and result.pod_uid is not None:
            original = binding | {"podUid": result.pod_uid}
            try:
                write_private(path, original, create=True)
            except FileExistsError:
                # The concurrent refresh may have independently retained the same Pod.
                if read_private(path, publication_deadline=deadline) != original:
                    return JobExecution("unverified")
        return result

    def verify_account(self, deadline):
        namespace = self.reader_binding.namespace
        name = self.reader_binding.name
        account = self.clients["target"].get(f"/api/v1/namespaces/{namespace}/serviceaccounts/{name}", deadline)
        meta = account["metadata"]
        if (
            meta["name"] != name or meta["namespace"] != namespace or meta.get("deletionTimestamp")
            or meta["uid"] != self.config["reader"]["serviceAccountUid"]
            or account.get("automountServiceAccountToken") is not False
        ):
            raise ValueError("The approved reader ServiceAccount was replaced or changed")

    def verify_status_grant(self, deadline):
        name = f"{self.reader_binding.name}-status"
        namespace = self.reader_binding.namespace
        prefix = f"/apis/rbac.authorization.k8s.io/v1/namespaces/{namespace}"
        client = self.clients["target"]
        role = client.get(f"{prefix}/roles/{name}", deadline)
        binding = client.get(f"{prefix}/rolebindings/{name}", deadline)
        if (
            role["rules"] != [{
                "apiGroups": [""], "resources": ["pods", "pods/log"],
                "resourceNames": [self.reader_binding.name], "verbs": ["get"],
            }]
            or binding["metadata"]["uid"] != self.config["reader"]["statusRoleBindingUid"]
            or binding["metadata"].get("deletionTimestamp") or role["metadata"].get("deletionTimestamp")
            or binding["roleRef"] != {"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name}
            or binding["subjects"] != [{"kind": "ServiceAccount", "name": name, "namespace": namespace}]
        ):
            raise ValueError("The separate status grant differs from its approved named Pod and log scope")


    def projection(self, terminal_tick, deadline):
        self.verify_account(deadline)
        verified = self.verify_installed_state(deadline)
        baseline = read_private(Path(self.config["evidenceDirectory"]) / "projection-before.json")
        if (
            baseline["binding"] != self.evidence_binding() or baseline["installedEvidenceSha256"] != verified
            or baseline["observation"]["snapshot"] != self.config["before"]
        ):
            raise ValueError("Current installed evidence differs from the original preparation")
        result = observe_projection(
            self.endpoint, terminal_tick, deadline,
            self.config["before"], self.config["expected"],
        )
        if result.state == "verified":
            self.verify_account(deadline)
            if self.verify_installed_state(deadline) != verified:
                return type(result)("unverified")
        return result

    def evidence_binding(self):
        return self.binding.record() | {
            "readerPodUid": self.reader_binding.uid,
            "readerServiceAccountUid": self.config["reader"]["serviceAccountUid"],
            "propertyPath": self.property_path,
        }

    def retain_projection(self, execution, projection, evidence):
        directory = Path(self.config["evidenceDirectory"])
        baseline = read_private(directory / "projection-before.json")
        capture = self.get_capture()
        handoff = read_private(directory / "configure-handoff.json")
        if baseline["binding"] != self.evidence_binding() or handoff["binding"] != self.binding.record():
            raise PermissionError("Projection evidence must belong to the original preparation")
        write_private(directory / f"projection-{evidence['terminalTick']}.json", {
            "binding": self.evidence_binding(),
            "jobUid": capture.job_uid,
            "launchCutoff": handoff["launchCutoff"],
            "approvedBefore": baseline["observation"],
            "execution": execution,
            "projection": projection,
            "evidence": evidence,
        }, create=True)

    def receipt(self):
        return RefreshReceipt(self.binding, Path(self.config["receipt"]), self.config["operatorGid"])

    def service(self):
        return RefreshService(
            self.binding, self.receipt(), self.current_uid, self.job, self.projection, self.retain_projection,
        )

    def verify_installed_state(self, deadline):
        """Compare live scoped readbacks to independently reviewed installed evidence."""
        artifact = read_private(self.config["fleetPreflight"])
        if artifact["binding"] != self.evidence_binding():
            raise ValueError("FleetIQ preflight belongs to another reader or attempt")
        if (
            _stamp(artifact["reviewedAt"]) > datetime.now(timezone.utc)
            or _digest(artifact["writerFence"]) != _digest({
                "routineLaunchesFenced": True, "oldWriterPodsGone": True, "oldWriterSessionsGone": True,
            })
            or _digest(artifact["cnpgAccess"]) != _digest({
                "role": "fleetiq_rebuild_current_observer", "protectedReadAllowed": True,
                "databaseWriteDenied": True, "unscopedNetworkDenied": True,
            })
        ):
            raise ValueError("The witnessed CloudNativePG access checks are incomplete")
        cnpg = artifact["cnpgCluster"]
        if not DNS_NAME.fullmatch(cnpg):
            raise ValueError("An exact reviewed CloudNativePG cluster is required")
        ns, data = self.reader_binding.namespace, self.approved.namespace
        observer = "fleetiq-rebuild-current-observer"
        resources = {
            f"/apis/apps/v1/namespaces/{ns}/deployments/fleetiq-{name}": "writer" for name in WRITERS
        }
        analytics_paths = {
            f"/apis/apps/v1/namespaces/{ns}/deployments/fleetiq-{name}": f"fleetiq-{name}"
            for name in OPTIONAL_ANALYTICS
        }
        resources.update({
            f"/apis/apps/v1/namespaces/{ns}/deployments/{observer}": "observer",
            f"/apis/postgresql.cnpg.io/v1/namespaces/{data}/clusters/{cnpg}": "database",
            f"/apis/gateway.networking.k8s.io/v1/namespaces/{ns}/httproutes/fleetiq": "route",
            f"/apis/cilium.io/v2/namespaces/{ns}/ciliumnetworkpolicies/{observer}": "scope",
            f"/apis/cilium.io/v2/namespaces/{data}/ciliumnetworkpolicies/{observer}-postgres": "scope",
        })
        if set(artifact["objects"]) != set(resources):
            raise ValueError("The exact writer and database scope readbacks are required")
        witness = self.clients["target"]
        for path, purpose in resources.items():
            if artifact["objects"][path] == {"kind": "absent"}:
                if path not in analytics_paths or not witness.deployment_absent(ns, analytics_paths[path], deadline):
                    raise ValueError("An absent Deployment was not an omitted analytics component")
                continue
            obj = witness.get(path, deadline)
            meta, spec = obj["metadata"], obj["spec"]
            if meta.get("deletionTimestamp") or artifact["objects"][path] != {"uid": meta["uid"], "specSha256": _digest(spec)}:
                raise ValueError("Live FleetIQ state differs from the independent reviewed readback")
            status = obj.get("status", {})
            if purpose == "writer" and (
                spec.get("replicas") != 0 or status.get("observedGeneration") != meta.get("generation")
                or any(status.get(key, 0) for key in ("replicas", "readyReplicas", "availableReplicas", "terminatingReplicas"))
            ):
                raise ValueError("A FleetIQ writer is not observed drained")
            if purpose == "route" and (
                len(spec["rules"]) != 1
                or spec["rules"][0]["matches"] != [
                    {"method": "GET", "path": {"type": "Exact", "value": self.property_path}}
                ]
                or spec["hostnames"] != [self.reader_pod["spec"]["containers"][0]["args"][1]]
            ):
                raise ValueError("The installed route differs from the approved protected GET")
            if purpose == "observer":
                container, = spec["template"]["spec"]["containers"]
                env = {item["name"]: item.get("value") for item in container["env"]}
                if (
                    env.get("FLEETIQ_KUBERNETES_TOKEN_REVIEW_SERVICE_ACCOUNT_UID") != self.config["reader"]["serviceAccountUid"]
                    or env.get("FLEETIQ_KUBERNETES_TOKEN_REVIEW_IDENTITY_AUTHORITY") != f"kubernetes:{self.binding.kube_system_uid}"
                ):
                    raise ValueError("The live observer is configured for another reader")
        return _digest(artifact)


def _provider_identity(status, *, profile=RECOVERY_PROFILE):
    return {
        "format": "registered-kind-delegation.v1",
        "consumer": status.consumer,
        "name": status.approved.cluster_name,
        "context": status.context,
        "profile": profile,
        "target": status.approved.registration,
        "incarnation": status.approved.kube_system_uid,
        "operationDigest": status.approved.operation_digest,
        "observer": {
            "subject": status.approved.challenge_fields["observer"],
            "roleBinding": f"{status.approved.attempt_label}-observer",
        },
    }


def _preflight(status, deadline, *, startup_allowance=0):
    config = status.config
    status.connect(deadline)
    status.verify_account(deadline)
    status.verify_status_grant(deadline)
    installed = status.verify_installed_state(deadline)
    reader_expires = status.endpoint.verify_lifetime(
        deadline, datetime.now(timezone.utc), status.approved.launch_window_seconds + startup_allowance,
    )
    clock, evidence = status.endpoint.read(deadline)
    now = time.monotonic_ns()
    window = ProjectionWindow(clock, now, deadline, config["before"], config["expected"])
    before = window.verify_before_read(evidence, observed_tick=now)
    return {
        "binding": status.evidence_binding(),
        "clock": asdict(clock),
        "observedAt": _utc(),
        "observedTick": now,
        "observation": asdict(before),
        "installedEvidenceSha256": installed,
    }, reader_expires


def _provider_command(status, deadline):
    config = status.config
    provider = Path(config["providerCheckout"])
    environment = Path(config["environmentCheckout"])
    if not provider.is_absolute() or not environment.is_absolute():
        raise ValueError("Use absolute target provider and environment checkouts")
    revision = bounded_output(["git", "-C", provider, "rev-parse", "HEAD"], 128, deadline).decode().strip()
    changed = bounded_output(["git", "-C", provider, "status", "--porcelain"], 65_536, deadline)
    if revision != PROVIDER or changed:
        raise ValueError("Use the clean reviewed recovery provider checkout")
    return [
        "/bin/bash", str(provider / "clusters/local-kind/registered-kind/run.sh"),
        "delegation", status.approved.registration, str(environment), "configure",
        status.consumer, config["operation"],
    ]


def _configure_gate(status, report):
    expected = _provider_identity(status) | {"providerRevision": status.provider_revision}
    if (
        not isinstance(report, dict)
        or report.keys() != expected.keys() | {"launchGate", "outcome", "lastCompletedPhase"}
        or any(report.get(key) != value for key, value in expected.items())
        or report["outcome"] != "configured"
        or report["lastCompletedPhase"] != "activation-verified"
    ):
        raise ValueError("Provider configure handoff differs from the approved attempt")
    gate = report["launchGate"]
    if (
        not isinstance(gate, dict)
        or gate.keys() != {"cutoff", "emptyListResourceVersion", "initialBookmarkResourceVersion",
                           "launcherBinding", "handoffReady"}
        or gate["handoffReady"] is not True
    ):
        raise ValueError("Provider configure handoff has an invalid launch gate")
    launcher = gate["launcherBinding"]
    if (
        not isinstance(launcher, dict) or launcher.keys() != {"uid", "creationTimestamp", "verifiedAt"}
        or not isinstance(launcher["uid"], str)
        or not UUID.fullmatch(launcher["uid"])
        or not isinstance(launcher["creationTimestamp"], str)
        or not KUBERNETES_UTC_SECOND.fullmatch(launcher["creationTimestamp"])
        or not _stamp(launcher["creationTimestamp"]) <= _stamp(launcher["verifiedAt"]) < _stamp(gate["cutoff"])
    ):
        raise ValueError("Provider configure handoff has an invalid launcher binding")
    return gate


def _same_cursor(gate, capture):
    return (
        gate["emptyListResourceVersion"] == capture.empty_list_resource_version
        and gate["initialBookmarkResourceVersion"] == capture.initial_bookmark_resource_version
    )


def _handoff(status, capture, data):
    report = decode_record(data)
    gate = _configure_gate(status, report)
    if (
        not _same_cursor(gate, capture)
        or datetime.now(timezone.utc) >= _stamp(gate["cutoff"])
    ):
        raise ValueError("Provider configure did not publish the approved live handoff")
    return {
        "binding": status.binding.record(),
        "jobName": status.approved.name,
        "launchCutoff": gate["cutoff"],
        "providerHandoff": report,
    }



def _qualified_delegation_profile(status):
    """Resolve the delegation profile from the exact policy bound by qualification."""
    scope = status.audit_scope
    namespace = scope["namespace"]
    creator = scope["jobCreatorNamespace"]
    users = scope["metadataUsers"]
    neutral_reader = f"system:serviceaccount:{namespace}:neutral-reader"
    neutral_creator = f"system:serviceaccount:{creator}:neutral-creator"
    if (
        any(
            not isinstance(name, str) or not DNS_NAME.fullmatch(name)
            or name == "default" or name.startswith("kube-")
            for name in (namespace, creator)
        )
        or scope.get("verifiedNeutralReader") != neutral_reader
        or not isinstance(users, list) or not all(isinstance(user, str) for user in users)
        or users != sorted(set(users))
        or not {neutral_reader, *status.subjects.values()} <= set(users)
        or neutral_creator in users
    ):
        raise ValueError("The qualified audit policy must bind the neutral namespaces and recovery read identities")
    jobs = [{"group": "batch", "resources": ["jobs"]}]
    expected = {
        "apiVersion": "audit.k8s.io/v1",
        "kind": "Policy",
        "omitManagedFields": True,
        "rules": [
            {"level": "Metadata", "users": users},
            {"level": "RequestResponse", "verbs": ["create"], "namespaces": [namespace],
             "userGroups": [f"system:serviceaccounts:{creator}"], "resources": jobs},
            {"level": "None"},
        ],
    }
    closure_rule = {
        "level": "RequestResponse", "verbs": ["create", "patch"],
        "namespaces": [status.approved.namespace], "resources": jobs,
    }
    path = status.config.get("auditPolicy")
    if path is None:
        raise ValueError("The exact qualified audit policy is required")
    content = read_private_bytes(path)
    if hashlib.sha256(content).hexdigest() != status.audit_policy_sha256:
        raise ValueError("The audit policy differs from the exact qualified bytes")
    actual = _digest(decode_record(content))
    if actual == _digest(expected):
        return "kind-baseline"
    consumer_namespaces = {
        f"{status.consumer}-{suffix}" for suffix in ("apps", "data", "demo-support", "demo-operations")
    }
    if (
        actual != _digest(expected | {"rules": [closure_rule, *expected["rules"]]})
        or {namespace, creator} & consumer_namespaces
    ):
        raise ValueError("The qualified audit policy differs from the reviewed delegation closure scope")
    return RECOVERY_PROFILE


def _prepare_capture(status):
    path = Path(status.config["jobCapture"])
    evidence = Path(status.config["evidenceDirectory"])
    launch_cutoff = None
    with locked_capture(path) as directory:
        try:
            os.stat(path.name, dir_fd=directory, follow_symlinks=False)
        except FileNotFoundError:
            pass
        else:
            raise ValueError("Retain the original capture or replay its cursor")
        start = time.monotonic_ns()
        gate = start + 30_000_000_000
        watch = gate + status.approved.launch_window_seconds * 1_000_000_000
        _, reader_expires = _preflight(status, gate, startup_allowance=30)
        command = _provider_command(status, gate)
        observer, peer = socket.socketpair()
        with observer, peer, bounded_child(command, gate, descriptors=((peer.fileno(), 7),), provider=True) as process:
            peer.close()

            def retain(capture):
                initial = capture.job_uid is None
                if initial:
                    baseline, _ = _preflight(status, gate)
                    write_private(evidence / "projection-before.json", baseline, create=True)
                write_private(path, asdict(capture), directory=directory, create=initial)

            def armed(capture):
                nonlocal launch_cutoff
                handoff = _handoff(status, capture, process.output(8192, gate))
                launch_cutoff = _stamp(handoff["launchCutoff"])
                write_private(evidence / "configure-handoff.json", handoff, create=True)

            capture = status.observer.capture(observer, gate, watch, retain, armed=armed)
    return capture, launch_cutoff, reader_expires


def _signal_normal_completion(status, capture, cutoff, reader_expires, signal, directory):
    job_seconds = status.approved.deadline_seconds + status.approved.pod_spec["terminationGracePeriodSeconds"]
    # Leave the operator the full refresh budget within the original reader lifetime.
    refresh_start_before = min(cutoff + timedelta(seconds=job_seconds), reader_expires - timedelta(seconds=15))
    deadline = _deadline_at(refresh_start_before)
    while True:
        remaining(deadline)
        result = status.observe_original_job(capture, deadline)
        if result.state in {"exited-zero", "exited-nonzero"}:
            break
        time.sleep(min(0.5, remaining(deadline)))

    observed_at = datetime.now(timezone.utc)
    status.verify_account(deadline)
    if status.endpoint.expires_at(deadline) != reader_expires:
        raise ValueError("The original reader lifetime changed after preparation")

    def check_refresh_budget():
        remaining(deadline)
        if datetime.now(timezone.utc) >= refresh_start_before:
            raise TimeoutError("The original reader cannot cover a terminal refresh")

    check_refresh_budget()
    record = status.binding.record() | {
        "readerPodUid": status.reader_binding.uid,
        "readerServiceAccountUid": status.config["reader"]["serviceAccountUid"],
        "execution": result.state,
        "observedAt": _utc(observed_at),
        "refreshStartBefore": _utc(refresh_start_before),
    }
    evidence = Path(status.config["evidenceDirectory"]) / NORMAL_EVIDENCE
    write_private(evidence, record | {"jobUid": result.job_uid, "podUid": result.pod_uid}, create=True)
    check_refresh_budget()
    write_private(
        signal, record, directory=directory, create=True, gid=status.config["operatorGid"],
        before_publish=check_refresh_budget,
    )


def prepare(status):
    """Run provider configure on FD 7 and optionally signal the original normal Job's completion."""
    if status.provider_revision != PROVIDER or _qualified_delegation_profile(status) != RECOVERY_PROFILE:
        raise ValueError("Preparation requires the pinned provider and the qualified delegation closure audit policy")
    if not status.config.get("normalCompletionSignal", False):
        _prepare_capture(status)
        return
    socket_path = Path(status.config["socket"])
    gid = status.config["operatorGid"]
    if socket_path.name == NORMAL_SIGNAL or type(gid) is not int or not 0 <= gid < 2**32 - 1:
        raise ValueError("The normal completion signal requires the reviewed operator socket and group")
    signal = socket_path.with_name(NORMAL_SIGNAL)
    with trusted_parent(signal) as directory:
        try:
            os.stat(signal.name, dir_fd=directory, follow_symlinks=False)
        except FileNotFoundError:
            pass
        else:
            raise ValueError("The normal completion signal already exists")
        capture, launch_cutoff, reader_expires = _prepare_capture(status)
        _signal_normal_completion(status, capture, launch_cutoff, reader_expires, signal, directory)


def replay_watch(status):
    path = status.config["jobCapture"]
    with locked_capture(path) as directory:
        original = status.get_capture(directory=directory)
        if original.job_uid is None:
            deadline = time.monotonic_ns() + 15_000_000_000
            status.connect(deadline)
            captured = status.observer.replay(original, deadline)
            write_private(path, asdict(captured), directory=directory)


def _closure_interval(provider):
    interval = provider["auditInterval"]
    if (
        type(provider["version"]) is not int or provider["version"] != 2
        or provider["reason"] != "closed-without-accepted-job"
        or provider["jobUID"] is not None or provider["podUIDs"] != []
        or not isinstance(interval, dict)
        or interval.keys() != {"startUtc", "endUtc", "cutoff", "proofDigest"}
        or not isinstance(interval["proofDigest"], str)
        or not re.fullmatch(r"sha256:[0-9a-f]{64}", interval["proofDigest"])
        or not isinstance(interval["cutoff"], str) or not KUBERNETES_UTC_SECOND.fullmatch(interval["cutoff"])
    ):
        raise ValueError("Invalid provider closure audit proof")
    try:
        start, cutoff, end = (datetime.fromisoformat(interval[key]) for key in ("startUtc", "cutoff", "endUtc"))
        if not start < cutoff <= end:
            raise ValueError
    except (TypeError, ValueError):
        raise ValueError("Invalid provider closure audit proof") from None
    return interval, end


def _verify_closure_handoff(status, handoff, capture, interval, launcher_uid):
    if (
        handoff.keys() != {"binding", "jobName", "launchCutoff", "providerHandoff"}
        or handoff["binding"] != status.binding.record()
        or handoff["jobName"] != status.approved.name
        or handoff["launchCutoff"] != interval["cutoff"]
    ):
        raise ValueError("Provider closure binding or cutoff differs from the original configure handoff")
    gate = _configure_gate(status, handoff["providerHandoff"])
    launcher = gate["launcherBinding"]
    if (
        gate["cutoff"] != interval["cutoff"]
        or (capture is not None and not _same_cursor(gate, capture))
        or (launcher_uid is not None and launcher["uid"] != launcher_uid)
    ):
        raise ValueError("Provider closure evidence conflicts with the original configure handoff")
    # Kubernetes records creationTimestamp to whole seconds. The native
    # audit boundary can precede activation within that same recorded second.
    start_second = datetime.fromisoformat(interval["startUtc"]).replace(microsecond=0)
    if start_second > _stamp(launcher["creationTimestamp"]):
        raise ValueError("Provider audit interval starts after the recorded launcher activation")


def _record_closed_attempt(status, interval, withdrawn_at, launcher_uid):
    evidence = Path(status.config["evidenceDirectory"])
    with locked_capture(status.config["jobCapture"]) as directory:
        try:
            capture = status.get_capture(directory=directory)
        except FileNotFoundError:
            capture = None
        try:
            pod = read_private(status.config["podCapture"])
        except FileNotFoundError:
            pod = None
        if (capture is not None and capture.job_uid is not None) or pod is not None:
            raise ValueError("Provider withdrawal has conflicting unused-attempt evidence")
        try:
            handoff = read_private(evidence / "configure-handoff.json")
        except FileNotFoundError:
            pass
        else:
            _verify_closure_handoff(status, handoff, capture, interval, launcher_uid)
        status.receipt().withdraw(withdrawn_at, without_accepted_job=True)


def record_withdrawal(status):
    """Consume the provider receipt and separately witnessed scoped denial."""
    provider = read_private(status.config["providerWithdrawalReceipt"])
    witness = read_private(status.config["statusWithdrawalEvidence"])
    closed = "version" in provider
    profile = "kind-baseline"
    if status.provider_revision in CLOSURE_PROVIDERS:
        profile = _qualified_delegation_profile(status)
    identity = _provider_identity(status, profile=profile)
    fields = {"lastCompletedPhase", "outcome", "resourceUIDs", "jobUID", "podUIDs"}
    if closed:
        fields |= {"version", "reason", "auditInterval"}
    if (
        (closed and profile != RECOVERY_PROFILE)
        or provider.keys() != identity.keys() | fields
        or any(provider.get(key) != value for key, value in identity.items())
        or provider["lastCompletedPhase"] != "completion" or provider["outcome"] != "withdrawn"
    ):
        raise ValueError("A completed provider withdrawal of this attempt is required")
    interval, audit_end = _closure_interval(provider) if closed else (None, None)
    job = status.approved
    launcher = f"RoleBinding/{job.attempt_label}/{job.namespace}"
    observer = f"RoleBinding/{job.attempt_label}-observer/{job.namespace}"
    uids = provider["resourceUIDs"]
    if (
        not isinstance(uids, dict) or observer not in uids or not uids.keys() <= {launcher, observer}
        or (provider["jobUID"] is not None and launcher not in uids)
        or any(not isinstance(uid, str) or not UUID.fullmatch(uid) for uid in uids.values())
    ):
        raise ValueError("Provider withdrawal did not attest the scoped bindings")

    if provider["jobUID"] is not None:
        capture = status.get_capture()
        pod = read_private(status.config["podCapture"])
        if capture.job_uid != provider["jobUID"] or (
            pod != status.binding.record() | {"jobUid": capture.job_uid, "podUid": pod["podUid"]}
            or provider["podUIDs"] != [pod["podUid"]]
        ):
            raise ValueError("Provider withdrawal disagrees with the original Job and Pod")
    elif not closed:
        try:
            capture = status.get_capture()
        except FileNotFoundError:
            capture = None
        if provider["podUIDs"] != [] or (capture is not None and capture.job_uid is not None):
            raise ValueError("Provider withdrawal has conflicting unused-attempt evidence")

    binding_name = f"{status.reader_binding.name}-status"
    withdrawn_at = witness.get("withdrawnAt")
    expected_witness = status.evidence_binding() | {
        "principal": status.subjects["projection"],
        "namespace": status.reader_binding.namespace,
        "roleBinding": binding_name,
        "roleBindingUid": status.config["reader"]["statusRoleBindingUid"],
        "roleBindingRemoved": True,
        "namedPodGetDenied": True,
        "namedPodLogGetDenied": True,
        "providerReceiptSha256": _digest(provider),
        "withdrawnAt": withdrawn_at,
    }
    if _digest(witness) != _digest(expected_witness) or withdrawn_at is None:
        raise ValueError("The independent status grant withdrawal is missing or mismatched")
    witnessed_time = _stamp(withdrawn_at)
    if witnessed_time > datetime.now(timezone.utc) or (audit_end is not None and audit_end > witnessed_time):
        raise ValueError("The independent status grant withdrawal timestamp is inconsistent")
    if interval is not None:
        _record_closed_attempt(status, interval, withdrawn_at, uids.get(launcher))
    else:
        status.receipt().withdraw(withdrawn_at)


@contextmanager
def listener(path, gid):
    with trusted_parent(path) as directory, socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as server:
        leaf = Path(path).name
        previous = os.umask(0o177)
        try:
            server.bind(path)
        finally:
            os.umask(previous)
        identity = os.stat(leaf, dir_fd=directory, follow_symlinks=False)
        try:
            os.chown(leaf, -1, gid, dir_fd=directory, follow_symlinks=False)
            os.chmod(leaf, 0o660, dir_fd=directory, follow_symlinks=False)
            server.listen(1)
            yield server
        finally:
            try:
                current = os.stat(leaf, dir_fd=directory, follow_symlinks=False)
            except FileNotFoundError:
                pass
            else:
                if (identity.st_dev, identity.st_ino) == (current.st_dev, current.st_ino):
                    os.unlink(leaf, dir_fd=directory)


def main():
    parser = argparse.ArgumentParser(description="Serve one reviewed rebuild-current attempt from Operations custody")
    parser.add_argument("config", help="private reviewed status-service configuration")
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument("--prepare", action="store_true", help="arm the provider's existing preparation watch")
    actions.add_argument("--replay-watch", action="store_true", help="recover only from the original watch cursor")
    actions.add_argument("--record-withdrawal", action="store_true", help="record verified withdrawal of both grants")
    args = parser.parse_args()
    config = read_private(args.config)
    with ExitStack() as files:
        status = RehearsalStatus(config, files)
        if args.prepare:
            prepare(status)
            return
        if args.replay_watch:
            replay_watch(status)
            return
        if args.record_withdrawal:
            record_withdrawal(status)
            return
        service = status.service()
        with listener(config["socket"], config["operatorGid"]) as server:
            while True:
                connection, _ = server.accept()
                with connection:
                    service.serve_one(connection)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        raise SystemExit(0) from None
    except (OSError, ValueError, TypeError, KeyError, AttributeError, RecursionError):
        raise SystemExit("Reviewed recovery status configuration or endpoint unavailable") from None
