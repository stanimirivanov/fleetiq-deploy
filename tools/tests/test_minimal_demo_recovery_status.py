"""Operations custody and provider process tests. All command fixtures are local."""

import os
from pathlib import Path
import socket
import sys
import tempfile
import time
from types import SimpleNamespace
import unittest

from tools.minimal_demo_recovery_io import bounded_child, bounded_output, locked_capture, read_private, write_private
from tools.minimal_demo_recovery_status import RehearsalStatus, WRITERS, _digest, prepare, record_withdrawal
from tools.minimal_demo_refresh_service import RefreshBinding, RefreshReceipt


def deadline(seconds=1):
    return time.monotonic_ns() + int(seconds * 1_000_000_000)


class RecoveryCustodyTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)

    def test_prepare_refuses_a_job_create_audit_scope_for_the_wrong_namespace(self):
        status = SimpleNamespace(
            consumer="proof",
            approved=SimpleNamespace(namespace="proof-data", attempt_label="demo-launch-123"),
            config={"jobCapture": self.directory / "capture.json"},
        )
        launcher = "system:serviceaccount:proof-demo-operations:demo-launch-123"
        for namespace, creator, metadata in (
            ("proof-data", "proof-data", []),
            ("other-data", "proof-demo-operations", []),
            ("proof-data", "proof-demo-operations", [launcher]),
        ):
            with self.subTest(namespace=namespace, creator=creator):
                status.audit_scope = {"namespace": namespace, "jobCreatorNamespace": creator, "metadataUsers": metadata}
                with self.assertRaisesRegex(ValueError, "audit scope must cover the launcher"):
                    prepare(status)
                self.assertEqual(list(self.directory.iterdir()), [])

    def test_only_omitted_analytics_deployments_can_use_absence_evidence(self):
        apps, data = "proof-apps", "proof-data"
        path = f"/apis/apps/v1/namespaces/{apps}/deployments/fleetiq-"
        property_path = "/exact/read"
        writer = {
            "metadata": {"uid": "writer", "generation": 1}, "spec": {"replicas": 0},
            "status": {"observedGeneration": 1},
        }
        observer_env = [
            {"name": "FLEETIQ_KUBERNETES_TOKEN_REVIEW_SERVICE_ACCOUNT_UID", "value": "reader"},
            {"name": "FLEETIQ_KUBERNETES_TOKEN_REVIEW_IDENTITY_AUTHORITY", "value": "kubernetes:cluster"},
        ]
        other_specs = {
            path + "rebuild-current-observer": {"template": {"spec": {"containers": [{"env": observer_env}]}}},
            f"/apis/postgresql.cnpg.io/v1/namespaces/{data}/clusters/fleetiq-db": {},
            f"/apis/gateway.networking.k8s.io/v1/namespaces/{apps}/httproutes/fleetiq": {
                "hostnames": ["fleet.test"],
                "rules": [{"matches": [{"method": "GET", "path": {"type": "Exact", "value": property_path}}]}],
            },
            f"/apis/cilium.io/v2/namespaces/{apps}/ciliumnetworkpolicies/fleetiq-rebuild-current-observer": {},
            f"/apis/cilium.io/v2/namespaces/{data}/ciliumnetworkpolicies/fleetiq-rebuild-current-observer-postgres": {},
        }
        live = {path + name: writer for name in WRITERS}
        live.update({key: {"metadata": {"uid": "other"}, "spec": spec} for key, spec in other_specs.items()})
        evidence = {key: {"uid": obj["metadata"]["uid"], "specSha256": _digest(obj["spec"])}
                    for key, obj in live.items()}
        for component in ("alertmanager", "analytics-worker"):
            live.pop(path + component)
            evidence[path + component] = {"kind": "absent"}
        preflight = self.directory / "preflight.json"
        artifact = {
            "binding": {"attempt": "reviewed"}, "reviewedAt": "2026-01-01T10:00:00Z",
            "cnpgCluster": "fleetiq-db", "objects": evidence,
            "writerFence": {"routineLaunchesFenced": True, "oldWriterPodsGone": True, "oldWriterSessionsGone": True},
            "cnpgAccess": {"role": "fleetiq_rebuild_current_observer", "protectedReadAllowed": True,
                           "databaseWriteDenied": True, "unscopedNetworkDenied": True},
        }
        witness = SimpleNamespace(
            get=lambda resource, _: live[resource],
            deployment_absent=lambda ns, name, _: path + name.removeprefix("fleetiq-") not in live,
        )
        status = SimpleNamespace(
            config={"fleetPreflight": preflight, "reader": {"serviceAccountUid": "reader"}},
            reader_binding=SimpleNamespace(namespace=apps), approved=SimpleNamespace(namespace=data),
            evidence_binding=lambda: artifact["binding"], binding=SimpleNamespace(kube_system_uid="cluster"),
            property_path=property_path, reader_pod={"spec": {"containers": [{"args": ["script", "fleet.test"]}]}},
            clients={"target": witness},
        )
        write_private(preflight, artifact)
        self.assertEqual(RehearsalStatus.verify_installed_state(status, deadline()), _digest(artifact))
        live[path + "alertmanager"] = writer
        with self.assertRaisesRegex(ValueError, "omitted analytics"):
            RehearsalStatus.verify_installed_state(status, deadline())
        live.pop(path + "alertmanager")
        live.pop(path + "semantic-worker")
        evidence[path + "semantic-worker"] = {"kind": "absent"}
        write_private(preflight, artifact)
        with self.assertRaisesRegex(ValueError, "omitted analytics"):
            RehearsalStatus.verify_installed_state(status, deadline())

    def test_initial_capture_refuses_existing_file_and_serializes_replay(self):
        target = self.directory / "capture.json"
        with locked_capture(target) as directory:
            with self.assertRaises(BlockingIOError), locked_capture(target):
                self.fail("A concurrent cursor replay acquired the lock")
            write_private(target, {"cursor": "original"}, directory=directory, create=True)
            with self.assertRaises(FileExistsError):
                write_private(target, {"cursor": "replacement"}, directory=directory, create=True)
        self.assertEqual(read_private(target), {"cursor": "original"})
        alias = self.directory / "alias"
        alias.symlink_to(self.directory, target_is_directory=True)
        with self.assertRaises(OSError):
            read_private(alias / target.name)

    def test_provider_fd_seven_uses_bounded_private_output(self):
        observer, provider = socket.socketpair()
        until = deadline()
        command = [
            sys.executable, "-c",
            "import os; os.write(7, b'readiness'); os.write(2, b'private'); print('handoff')",
        ]
        with observer, provider, bounded_child(command, until, descriptors=((provider.fileno(), 7),), provider=True) as child:
            observer.settimeout(1)
            self.assertEqual(observer.recv(9), b"readiness")
            self.assertEqual(child.output(12, until), b"handoff\n")

        with self.assertRaisesRegex(ValueError, "output bound"):
            bounded_output([sys.executable, "-c", "print('x' * 10000)"], 64, deadline())

    def test_provider_timeout_stops_a_descendant_in_a_different_process_group(self):
        marker = self.directory / "outlived-provider"
        command = [
            sys.executable, "-c",
            "import os,sys,time; pid=os.fork(); "
            "os.setpgid(0,0) if pid == 0 else None; "
            "time.sleep(0.65); open(sys.argv[1],'w').close()",
            str(marker),
        ]
        until = deadline(0.15)
        started = time.monotonic()
        with self.assertRaises(TimeoutError), bounded_child(command, until, provider=True) as child:
            child.output(16, until)
        self.assertLess(time.monotonic() - started, 0.6)
        time.sleep(0.65)
        self.assertFalse(marker.exists())

    def test_withdrawal_requires_both_scoped_records_and_preserves_verdicts(self):
        import hashlib
        import json

        reader = "fleetiq-projection-reader-attempt-01"
        digest = "a" * 64
        grant = "dd1a4692-ca2f-4f20-9b9b-24b78c5c6e78"
        cluster = "cb700b73-e922-40aa-a330-72abb01e7494"
        account = "8557c8b3-972b-43a8-9668-9d0d41c2e9c9"
        pod = "796b6fd5-07a1-4adf-90aa-e20ae7a38ad3"
        subject = {"kind": "ServiceAccount", "name": "recovery-job-observer", "namespace": "proof-data"}
        binding = RefreshBinding("owner/target", cluster, digest, os.getuid())
        receipt = RefreshReceipt(binding, self.directory / "receipt.json")
        timestamp = "2026-01-01T10:00:00Z"
        execution = {"verdict": "exited-zero", "reason": "job-terminal", "observedAt": timestamp}
        projection = {"verdict": "unresolved", "reason": "projection-timeout", "observedAt": None}
        receipt._record(execution, projection)
        provider_path, witness_path = (self.directory / name for name in ("provider.json", "witness.json"))
        principal = f"system:serviceaccount:proof-apps:{reader}-status"
        attempt = "demo-launch-" + digest[:24]
        approved = SimpleNamespace(
            cluster_name="registered", registration="owner/target", kube_system_uid=cluster,
            operation_digest="sha256:" + digest, attempt_label=attempt, namespace="proof-data",
            challenge_fields={"observer": subject},
        )
        provider = {
            "format": "registered-kind-delegation.v1", "consumer": "proof", "name": "registered",
            "context": "kind-registered", "profile": "kind-baseline", "target": "owner/target",
            "incarnation": cluster, "operationDigest": "sha256:" + digest,
            "observer": {"subject": subject, "roleBinding": attempt + "-observer"},
            "lastCompletedPhase": "completion", "outcome": "withdrawn", "jobUID": None,
            "podUIDs": [], "resourceUIDs": {f"RoleBinding/{attempt}-observer/proof-data": grant},
        }
        bound = binding.record() | {
            "readerPodUid": pod, "readerServiceAccountUid": account,
            "propertyPath": "/api/v1/tenants/tenant-recovery-normal/assets/asset/properties/electrical.voltage/versions/1/current",
        }
        status = SimpleNamespace(
            config={"providerWithdrawalReceipt": provider_path, "statusWithdrawalEvidence": witness_path,
                    "reader": {"statusRoleBindingUid": grant}},
            consumer="proof", context="kind-registered", approved=approved, evidence_binding=lambda: bound,
            reader_binding=SimpleNamespace(name=reader, namespace="proof-apps"),
            subjects={"projection": principal}, receipt=lambda: receipt,
            get_capture=lambda: SimpleNamespace(job_uid=None),
        )
        witness = bound | {
            "principal": principal, "namespace": "proof-apps", "roleBinding": reader + "-status",
            "roleBindingUid": grant, "roleBindingRemoved": True, "namedPodGetDenied": True,
            "namedPodLogGetDenied": False, "withdrawnAt": timestamp,
            "providerReceiptSha256": hashlib.sha256(
                json.dumps(provider, sort_keys=True, separators=(",", ":")).encode(),
            ).hexdigest(),
        }
        write_private(provider_path, provider)
        write_private(witness_path, witness)
        with self.assertRaisesRegex(ValueError, "status grant withdrawal"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read()["withdrawnAt"])

        write_private(witness_path, witness | {"namedPodLogGetDenied": True})
        record_withdrawal(status)
        self.assertEqual(receipt.read(), binding.record() | {
            "execution": execution, "projection": projection, "withdrawnAt": timestamp,
        })


if __name__ == "__main__":
    unittest.main()
