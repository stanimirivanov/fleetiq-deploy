"""Operations custody and provider process tests. All command fixtures are local."""

from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from dataclasses import asdict
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path
import socket
import stat
import sys
import tempfile
from threading import Barrier, Event
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from tools.minimal_demo_recovery_io import bounded_child, bounded_output, locked_capture, read_private, write_private
from tools.minimal_demo_recovery_job import ApprovedJob, JobCapture, JobObserver
from tools.minimal_demo_recovery_status import RehearsalStatus, WRITERS, _digest, prepare, record_withdrawal
from tools.minimal_demo_refresh_service import RefreshBinding, RefreshReceipt
from tools.tests.minimal_demo_recovery_projection_test import AFTER, BEFORE, CLOCK, complete, dispatch, logs
from tools.tests.test_minimal_demo_recovery_job import (
    BOOKMARK, CLUSTER, DIGEST, JOB_LIST_PATH, JOB_UID, NAME, NAMESPACE, OPERATION, POD_UID,
    REGISTRATION, TARGET_PATH, UID, ReadAPI, challenge, job_and_pod,
)


CURRENT_PROVIDER = "e63865a8b02074ebc979b15e270c7b627e6fa64e"
POPULATED_LOG_PROVIDER = "67b6ad6b5612df1847f8dc916160c05604a4139a"
PREVIOUS_CLOSURE_PROVIDER = "a2d6456c0615e8e6ca6753abb919e665764c8bce"
LEGACY_PROVIDER = "68654948090b3407829732d2834f3b138a4a89dd"
UNKNOWN_PROVIDER = "0" * 40


def deadline(seconds=1):
    return time.monotonic_ns() + int(seconds * 1_000_000_000)


class RecoveryCustodyTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)

    def normal_preparation(self, *, reader_seconds=600):
        fixture, _, _, _ = self.withdrawal_fixture()
        status = RehearsalStatus.__new__(RehearsalStatus)
        status.__dict__.update(fixture.__dict__)
        del status.get_capture, status.evidence_binding
        reader = fixture.evidence_binding()
        status.reader_binding.uid = reader["readerPodUid"]
        status.config["reader"]["serviceAccountUid"] = reader["readerServiceAccountUid"]
        status.property_path = reader["propertyPath"]
        status.consumer = "rehearsal"
        status.context = f"kind-{CLUSTER}"
        status.provider_revision = CURRENT_PROVIDER
        status.approved = ApprovedJob.from_operation(OPERATION, status.consumer, DIGEST)
        status.binding = RefreshBinding(REGISTRATION, UID, DIGEST.removeprefix("sha256:"), os.geteuid() + 1)
        status.config.update({
            "normalCompletionSignal": True, "socket": self.directory / "status.sock",
            "operatorGid": os.getegid(), "before": BEFORE, "expected": AFTER,
        })
        self.stage_withdrawal_audit_policy(status, closure=True)
        reader_expires = datetime.now(timezone.utc) + timedelta(seconds=reader_seconds)
        status.connect = status.verify_account = status.verify_status_grant = lambda _: None
        status.verify_installed_state = lambda _: "c" * 64
        status.endpoint = SimpleNamespace(
            expires_at=lambda _: reader_expires,
            verify_lifetime=lambda *_: reader_expires,
            read=lambda _: (CLOCK, logs(
                dispatch(1, time.monotonic_ns() - 2_000_000),
                complete(1, time.monotonic_ns() - 1_000_000, BEFORE),
            )),
        )
        job, pod = job_and_pod()
        target = ReadAPI({TARGET_PATH: {
            "apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "kube-system", "uid": UID},
        }})
        jobs = ReadAPI({
            JOB_LIST_PATH: {"apiVersion": "batch/v1", "kind": "JobList", "metadata": {"resourceVersion": "125"}, "items": []},
            f"/apis/batch/v1/namespaces/{NAMESPACE}/jobs/{NAME}": job,
        }, [BOOKMARK, {"type": "ADDED", "object": job}])
        pods = ReadAPI()
        status.observer = JobObserver(status.approved, target, jobs, pods)
        signal = self.directory / "normal-job-terminal.json"
        cutoff = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=60)
        def stamp(value):
            return value.isoformat().replace("+00:00", "Z")

        observed_provider = {
            "format": "registered-kind-delegation.v1", "consumer": status.consumer,
            "name": CLUSTER, "context": status.context, "profile": "kind-recovery-qualification",
            "target": REGISTRATION, "incarnation": UID, "operationDigest": DIGEST,
            "observer": {"subject": challenge()["observer"], "roleBinding": status.approved.attempt_label + "-observer"},
            "providerRevision": CURRENT_PROVIDER, "outcome": "configured", "lastCompletedPhase": "activation-verified",
            "launchGate": {
                "cutoff": stamp(cutoff), "emptyListResourceVersion": "125", "initialBookmarkResourceVersion": "132",
                "handoffReady": True, "launcherBinding": {
                    "uid": UID, "creationTimestamp": stamp(cutoff - timedelta(seconds=60)),
                    "verifiedAt": stamp(cutoff - timedelta(seconds=59)),
                },
            },
        }
        checkout = self.directory / "provider"
        command = checkout / "clusters/local-kind/registered-kind/run.sh"
        command.parent.mkdir(parents=True)
        command.write_text(
            f"printf '%s\\n' '{json.dumps(challenge())}' >&7\n"
            "read -r acknowledgment <&7\n"
            f"printf '%s\\n' '{json.dumps(observed_provider)}'\n"
        )
        status.config.update({
            "providerCheckout": checkout, "environmentCheckout": self.directory,
            "operation": self.directory / "operation.json",
        })
        fake_git = patch(
            "tools.minimal_demo_recovery_status.bounded_output",
            side_effect=[CURRENT_PROVIDER.encode(), b""],
        )
        return status, job, pod, jobs, pods, signal, fake_git

    def finish_job(self, job, pod, *, exit_code=0):
        condition, count, phase = ("Complete", "succeeded", "Succeeded") if exit_code == 0 else ("Failed", "failed", "Failed")
        job["status"] = {count: 1, "conditions": [{"type": condition, "status": "True"}]}
        pod["status"]["phase"] = phase
        pod["status"]["containerStatuses"][0]["state"] = {"terminated": {
            "exitCode": exit_code, "startedAt": "2026-01-01T10:00:00Z", "finishedAt": "2026-01-01T10:00:01Z",
        }}

    def test_normal_preparation_signals_only_after_the_original_job_is_terminal(self):
        status, job, pod, _, pods, signal, fake_git = self.normal_preparation()
        pod_list = {"kind": "PodList", "apiVersion": "v1", "metadata": {}, "items": [pod]}
        reads = 0

        def read_pods(_path, _deadline):
            nonlocal reads
            self.assertFalse(signal.exists())
            reads += 1
            if reads == 2:
                self.finish_job(job, pod)
            return pod_list

        pods.get = read_pods
        with fake_git:
            prepare(status)

        record = json.loads(signal.read_text())
        self.assertEqual(record.keys(), {
            "version", "target", "kubeSystemUid", "attemptDigest", "readerPodUid", "readerServiceAccountUid",
            "execution", "observedAt", "refreshStartBefore",
        })
        self.assertEqual(record["execution"], "exited-zero")
        self.assertEqual(record["target"], REGISTRATION)
        self.assertEqual(record["kubeSystemUid"], UID)
        self.assertEqual(record["attemptDigest"], DIGEST.removeprefix("sha256:"))
        self.assertEqual(record["readerPodUid"], status.evidence_binding()["readerPodUid"])
        self.assertLess(datetime.fromisoformat(record["observedAt"]), datetime.fromisoformat(record["refreshStartBefore"]))
        self.assertEqual(signal.stat().st_mode & 0o777, 0o640)
        self.assertEqual(signal.stat().st_gid, status.config["operatorGid"])
        private_evidence = self.directory / "normal-job-terminal-evidence.json"
        self.assertEqual(private_evidence.stat().st_mode & 0o777, 0o600)
        self.assertEqual(read_private(private_evidence), record | {"jobUid": JOB_UID, "podUid": POD_UID})

    def test_normal_preparation_accepts_a_pre_cutoff_job_delivered_after_cutoff(self):
        status, job, pod, jobs, pods, signal, fake_git = self.normal_preparation()
        self.finish_job(job, pod)
        pods.resources[f"/api/v1/namespaces/{NAMESPACE}/pods"] = {
            "apiVersion": "v1", "kind": "PodList", "metadata": {}, "items": [pod],
        }
        watch_read = jobs.read
        monotonic_ns = time.monotonic_ns
        elapsed = timedelta()

        class WatchClock(datetime):
            @classmethod
            def now(cls, tz=None):
                return datetime.now(tz) + elapsed

        def deliver_after_cutoff(deadline_ns):
            nonlocal elapsed
            if jobs.events[0]["type"] == "ADDED":
                cutoff = datetime.fromisoformat(read_private(self.directory / "configure-handoff.json")["launchCutoff"])
                stamped = cutoff - timedelta(seconds=1)
                job["metadata"]["creationTimestamp"] = stamped.isoformat().replace("+00:00", "Z")
                elapsed = cutoff - datetime.now(timezone.utc) + timedelta(seconds=1)
                if time.monotonic_ns() >= deadline_ns:
                    raise TimeoutError("The Job watch expired before the API delivered the original ADDED")
            return watch_read(deadline_ns)

        jobs.read = deliver_after_cutoff
        with (
            fake_git,
            patch("tools.minimal_demo_recovery_status.datetime", WatchClock),
            patch.object(time, "monotonic_ns", lambda: monotonic_ns() + int(elapsed.total_seconds() * 1_000_000_000)),
        ):
            prepare(status)

        self.assertEqual(status.get_capture().job_uid, JOB_UID)
        self.assertEqual(json.loads(signal.read_text())["execution"], "exited-zero")

    def test_normal_preparation_can_signal_a_nonzero_terminal_job(self):
        status, job, pod, _, pods, signal, fake_git = self.normal_preparation()
        self.finish_job(job, pod, exit_code=1)
        pods.resources[f"/api/v1/namespaces/{NAMESPACE}/pods"] = {
            "apiVersion": "v1", "kind": "PodList", "metadata": {}, "items": [pod],
        }
        with fake_git:
            prepare(status)
        self.assertEqual(json.loads(signal.read_text())["execution"], "exited-nonzero")

    def test_normal_preparation_never_publishes_a_signal_that_expires_while_staging(self):
        status, job, pod, _, pods, signal, fake_git = self.normal_preparation(reader_seconds=30)
        self.finish_job(job, pod)
        pods.resources[f"/api/v1/namespaces/{NAMESPACE}/pods"] = {
            "apiVersion": "v1", "kind": "PodList", "metadata": {}, "items": [pod],
        }
        fsync = os.fsync
        monotonic_ns = time.monotonic_ns
        elapsed_ns = 0

        def sync_with_delay(descriptor):
            nonlocal elapsed_ns
            fsync(descriptor)
            if os.fstat(descriptor).st_mode & 0o777 == 0o640:
                elapsed_ns = 20_000_000_000

        with (
            fake_git,
            patch.object(os, "fsync", sync_with_delay),
            patch.object(time, "monotonic_ns", lambda: monotonic_ns() + elapsed_ns),
            self.assertRaises(TimeoutError),
        ):
            prepare(status)

        self.assertFalse(signal.exists())
        self.assertEqual(list(self.directory.glob(".recovery-*")), [])

    def test_normal_preparation_refuses_a_terminal_replacement_until_the_reader_reserve(self):
        status, job, pod, _, pods, signal, fake_git = self.normal_preparation(reader_seconds=16)

        def read_pods(_path, _deadline):
            if status.config["podCapture"].exists():
                self.finish_job(job, pod)
                pod["metadata"]["uid"] = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
            return {"apiVersion": "v1", "kind": "PodList", "metadata": {}, "items": [pod]}

        pods.get = read_pods
        with fake_git, self.assertRaises(TimeoutError):
            prepare(status)

        self.assertEqual(read_private(status.config["podCapture"])["podUid"], POD_UID)
        self.assertFalse(signal.exists())
        self.assertFalse((self.directory / "normal-job-terminal-evidence.json").exists())

    def test_concurrent_job_observations_retain_the_same_original_pod(self):
        status, job, pod, _, pods, _, _ = self.normal_preparation()
        self.finish_job(job, pod)
        capture = JobCapture(*status.approved.binding(), "125", "132", JOB_UID)
        write_private(status.config["jobCapture"], asdict(capture))
        pod_capture = status.config["podCapture"]
        pod_reads = Barrier(2, timeout=2)
        saw_staged_link = Event()
        link, fstat = os.link, os.fstat

        def read_pods(_path, _deadline):
            pod_reads.wait()
            return {"apiVersion": "v1", "kind": "PodList", "metadata": {}, "items": [pod]}

        def publish_with_pending_cleanup(source, destination, **kwargs):
            link(source, destination, **kwargs)
            if destination == pod_capture.name:
                self.assertTrue(saw_staged_link.wait(2))

        def inspect_pending_link(descriptor):
            info = fstat(descriptor)
            if stat.S_ISREG(info.st_mode) and info.st_nlink == 2 and info.st_ino == pod_capture.stat().st_ino:
                saw_staged_link.set()
            return info

        pods.get = read_pods
        with (
            ThreadPoolExecutor(max_workers=2) as observers,
            patch.object(os, "link", publish_with_pending_cleanup),
            patch.object(os, "fstat", inspect_pending_link),
        ):
            observations = [observers.submit(status.job, deadline(3)) for _ in range(2)]
            self.assertEqual([task.result(timeout=3).state for task in observations], ["exited-zero"] * 2)

        self.assertEqual(read_private(pod_capture), status.binding.record() | {"jobUid": JOB_UID, "podUid": POD_UID})

    def test_normal_preparation_without_the_original_job_never_signals(self):
        status, _, _, jobs, _, signal, fake_git = self.normal_preparation()
        jobs.events.pop()
        with fake_git, self.assertRaises(TimeoutError):
            prepare(status)
        self.assertIsNone(status.get_capture().job_uid)
        self.assertFalse(signal.exists())

    def test_normal_preparation_refuses_a_substituted_signal_before_configure(self):
        status, _, _, _, _, signal, fake_git = self.normal_preparation()
        canary = self.directory / "canary"
        canary.write_text("unchanged")
        signal.symlink_to(canary)
        with fake_git as git, self.assertRaisesRegex(ValueError, "signal already exists"):
            prepare(status)
        git.assert_not_called()
        self.assertEqual(canary.read_text(), "unchanged")
        self.assertTrue(signal.is_symlink())
        self.assertFalse(status.config["jobCapture"].exists())

    def test_preparation_without_opt_in_stops_after_the_original_job_capture(self):
        status, _, _, _, _, signal, fake_git = self.normal_preparation()
        del status.config["normalCompletionSignal"]
        with fake_git:
            prepare(status)
        self.assertEqual(status.get_capture().job_uid, JOB_UID)
        self.assertFalse(status.config["podCapture"].exists())
        self.assertFalse(signal.exists())

    def test_status_accepts_only_reviewed_registered_provider_revisions(self):
        fixture, _, _, _ = self.withdrawal_fixture(closure=True)
        target = {
            "registration": fixture.approved.registration, "clusterName": fixture.approved.cluster_name,
            "kubeSystemUid": fixture.approved.kube_system_uid,
        }
        operation = {
            "target": target, "observer": fixture.approved.challenge_fields["observer"],
            "namespace": fixture.approved.namespace, "name": fixture.approved.name,
            "deadlineSeconds": 300, "launchWindowSeconds": 60,
            "podSpec": {"securityContext": {}, "containers": [{
                "name": "rebuild-current", "command": ["/usr/local/bin/fleetiq-server"],
                "args": ["rebuild-current"], "image": "registry.test/fleetiq/server@sha256:" + "a" * 64,
                "imagePullPolicy": "Never", "env": [{
                    "name": "FLEETIQ_PROJECTION_REBUILD_TENANT", "value": "tenant-recovery-normal",
                }],
            }]},
        }
        registered_path = self.directory / "registered.json"
        operation_path = self.directory / "operation.json"
        reader_path = self.directory / "reader.json"
        write_private(operation_path, operation)
        reader_name = fixture.reader_binding.name
        program_path = Path(__file__).resolve().parents[2] / "charts/fleetiq-runtime/files/projection-reader-recovery.py"
        program = program_path.read_text().removesuffix("\n")
        write_private(reader_path, {
            "apiVersion": "v1", "kind": "Pod",
            "metadata": {"name": reader_name, "namespace": fixture.reader_binding.namespace},
            "spec": {
                "serviceAccountName": reader_name, "automountServiceAccountToken": False,
                "activeDeadlineSeconds": 600, "containers": [{
                    "name": "reader", "command": ["python3", "-I", "-u", "-c"],
                    "args": [program, "", "", "", fixture.evidence_binding()["propertyPath"]],
                }],
            },
        })
        reader_uid = fixture.evidence_binding()["readerPodUid"]
        config = {
            "registeredHandoff": registered_path, "operation": operation_path,
            "attemptDigest": _digest({"consumer": fixture.consumer, **operation}),
            "operatorUid": os.geteuid() + 1, "kubectl": "/reviewed/kubectl",
            "reader": fixture.config["reader"] | {
                "name": reader_name, "uid": reader_uid, "workerUid": reader_uid,
                "serviceAccountUid": fixture.evidence_binding()["readerServiceAccountUid"],
                "approvedPod": reader_path,
            },
        }
        handoff = {
            "target": target, "consumer": fixture.consumer, "context": fixture.context,
            "outcome": "qualified", "profile": "kind-recovery-qualification",
            "capabilities": {"network": {}, "database": {}, "workflows": {}, "audit": {
                "scope": fixture.audit_scope, "policySha256": fixture.audit_policy_sha256,
            }},
        }
        for revision in (CURRENT_PROVIDER, POPULATED_LOG_PROVIDER, PREVIOUS_CLOSURE_PROVIDER, LEGACY_PROVIDER):
            with self.subTest(revision=revision), ExitStack() as files:
                write_private(registered_path, handoff | {"providerRevision": revision})
                self.assertEqual(RehearsalStatus(config, files).provider_revision, revision)

        with ExitStack() as files:
            RehearsalStatus(config | {"normalCompletionSignal": True}, files)
        with ExitStack() as files, self.assertRaisesRegex(ValueError, "only for the normal rehearsal"):
            RehearsalStatus(config | {"normalCompletionSignal": "true"}, files)

        operation["podSpec"]["containers"][0]["env"][0]["value"] = "tenant-recovery-lost-response"
        write_private(operation_path, operation)
        with ExitStack() as files, self.assertRaisesRegex(ValueError, "only for the normal rehearsal"):
            RehearsalStatus(config | {
                "attemptDigest": _digest({"consumer": fixture.consumer, **operation}),
                "normalCompletionSignal": True,
            }, files)

        write_private(registered_path, handoff | {"providerRevision": UNKNOWN_PROVIDER})
        with ExitStack() as files, self.assertRaisesRegex(ValueError, "exact qualified registered handoff"):
            RehearsalStatus(config, files)

    def test_preparation_requires_the_qualified_job_write_audit_and_status_read_scope(self):
        policy_path = self.directory / "audit-policy.json"
        capture_path = self.directory / "capture.json"
        users = [
            "system:serviceaccount:neutral-jobs:neutral-reader",
            "system:serviceaccount:proof-apps:attempt-status",
            "system:serviceaccount:proof-apps:recovery-clock-witness",
            "system:serviceaccount:proof-data:recovery-job-observer",
            "system:serviceaccount:proof-data:recovery-job-pod-witness",
        ]
        scope = {
            "namespace": "neutral-jobs", "jobCreatorNamespace": "neutral-actors",
            "metadataUsers": users, "verifiedNeutralReader": users[0],
        }
        write_rule = {
            "level": "RequestResponse", "verbs": ["create", "patch"],
            "namespaces": ["proof-data"], "resources": [{"group": "batch", "resources": ["jobs"]}],
        }
        metadata = {"level": "Metadata", "users": users}
        neutral = {
            "level": "RequestResponse", "verbs": ["create"], "namespaces": ["neutral-jobs"],
            "userGroups": ["system:serviceaccounts:neutral-actors"], "resources": write_rule["resources"],
        }
        policy = {
            "apiVersion": "audit.k8s.io/v1", "kind": "Policy", "omitManagedFields": True,
            "rules": [write_rule, metadata, neutral, {"level": "None"}],
        }

        def reached_target(_deadline):
            raise RuntimeError("reached the target boundary")

        status = SimpleNamespace(
            consumer="proof", provider_revision=CURRENT_PROVIDER,
            approved=SimpleNamespace(namespace="proof-data", attempt_label="demo-launch-123", launch_window_seconds=60),
            config={"jobCapture": capture_path, "evidenceDirectory": self.directory, "auditPolicy": policy_path},
            audit_scope=scope, connect=reached_target,
            subjects=dict(zip(("projection", "target", "job", "pods"), users[1:])),
        )

        def stage(record, *, policy_scope=scope, matches=True):
            write_private(policy_path, record)
            status.audit_scope = policy_scope
            status.audit_policy_sha256 = hashlib.sha256(policy_path.read_bytes()).hexdigest() if matches else "a" * 64

        variants = {
            "absent Job write rule": (policy | {"rules": policy["rules"][1:]}, scope, True),
            "metadata before Job writes": (policy | {"rules": [metadata, write_rule, neutral, {"level": "None"}]}, scope, True),
            "no PATCH": (policy | {"rules": [write_rule | {"verbs": ["create"]}, *policy["rules"][1:]]}, scope, True),
            "wrong data namespace": (
                policy | {"rules": [write_rule | {"namespaces": ["other-data"]}, *policy["rules"][1:]]},
                scope, True,
            ),
            "missing status identity": (
                policy | {"rules": [write_rule, {"level": "Metadata", "users": [users[0], *users[2:]]},
                                    neutral, {"level": "None"}]},
                scope | {"metadataUsers": [users[0], *users[2:]]}, True,
            ),
            "consumer-owned neutral namespace": (policy, scope | {"jobCreatorNamespace": "proof-apps"}, True),
            "wrong qualified digest": (policy, scope, False),
        }
        for case, (record, policy_scope, matches) in variants.items():
            with self.subTest(case=case):
                stage(record, policy_scope=policy_scope, matches=matches)
                with self.assertRaisesRegex(ValueError, "audit policy"):
                    prepare(status)
                self.assertEqual(list(self.directory.iterdir()), [policy_path])

        stage(policy)
        with self.assertRaisesRegex(RuntimeError, "reached the target boundary"):
            prepare(status)
        self.assertFalse(capture_path.exists())

        for revision in (POPULATED_LOG_PROVIDER, PREVIOUS_CLOSURE_PROVIDER, LEGACY_PROVIDER, UNKNOWN_PROVIDER):
            with self.subTest(revision=revision):
                status.provider_revision = revision
                with self.assertRaisesRegex(ValueError, "pinned provider"):
                    prepare(status)
                self.assertFalse(capture_path.exists())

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

    def test_private_record_with_a_persistent_second_link_remains_untrusted(self):
        target = self.directory / "capture.json"
        write_private(target, {"cursor": "original"}, create=True)
        os.link(target, self.directory / "second-link.json")
        with self.assertRaises(PermissionError):
            read_private(target, publication_deadline=deadline(0.02))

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

    def stage_withdrawal_audit_policy(self, status, *, closure, namespace="neutral-jobs", creator="neutral-actors"):
        neutral_reader = f"system:serviceaccount:{namespace}:neutral-reader"
        users = sorted([
            neutral_reader, *status.subjects.values(),
            "system:serviceaccount:proof-apps:fleetiq-projection-reader-attempt-02-status",
        ])
        status.audit_scope = {
            "namespace": namespace, "jobCreatorNamespace": creator,
            "metadataUsers": users, "verifiedNeutralReader": neutral_reader,
        }
        jobs = [{"group": "batch", "resources": ["jobs"]}]
        rules = [
            {"level": "Metadata", "users": users},
            {"level": "RequestResponse", "verbs": ["create"], "namespaces": [namespace],
             "userGroups": [f"system:serviceaccounts:{creator}"], "resources": jobs},
            {"level": "None"},
        ]
        if closure:
            rules.insert(0, {
                "level": "RequestResponse", "verbs": ["create", "patch"],
                "namespaces": [status.approved.namespace], "resources": jobs,
            })
        path = self.directory / "audit-policy.json"
        write_private(path, {"apiVersion": "audit.k8s.io/v1", "kind": "Policy",
                             "omitManagedFields": True, "rules": rules})
        status.config["auditPolicy"] = path
        status.audit_policy_sha256 = hashlib.sha256(path.read_bytes()).hexdigest()

    def withdrawal_fixture(self, *, closure=False, audit_capable=False):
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
        provider_path, witness_path = (self.directory / name for name in ("provider.json", "witness.json"))
        principal = f"system:serviceaccount:proof-apps:{reader}-status"
        attempt = "demo-launch-" + digest[:24]
        approved = SimpleNamespace(
            cluster_name="registered", registration="owner/target", kube_system_uid=cluster,
            operation_digest="sha256:" + digest, attempt_label=attempt, namespace="proof-data",
            challenge_fields={"observer": subject}, name="approved-rebuild",
        )
        provider = {
            "format": "registered-kind-delegation.v1", "consumer": "proof", "name": "registered",
            "context": "kind-registered", "profile": "kind-baseline", "target": "owner/target",
            "incarnation": cluster, "operationDigest": "sha256:" + digest,
            "observer": {"subject": subject, "roleBinding": attempt + "-observer"},
            "lastCompletedPhase": "completion", "outcome": "withdrawn", "jobUID": None,
            "podUIDs": [], "resourceUIDs": {f"RoleBinding/{attempt}-observer/proof-data": grant},
        }
        if closure:
            provider.update(
                profile="kind-recovery-qualification",
                version=2,
                reason="closed-without-accepted-job",
                auditInterval={
                    "startUtc": "2026-01-01T09:50:00.001Z",
                    "cutoff": "2026-01-01T09:55:00Z",
                    "endUtc": "2026-01-01T09:55:00.523Z",
                    "proofDigest": "sha256:" + "b" * 64,
                },
            )
        bound = binding.record() | {
            "readerPodUid": pod, "readerServiceAccountUid": account,
            "propertyPath": "/api/v1/tenants/tenant-recovery-normal/assets/asset/properties/electrical.voltage/versions/1/current",
        }
        status = SimpleNamespace(
            config={"providerWithdrawalReceipt": provider_path, "statusWithdrawalEvidence": witness_path,
                    "reader": {"statusRoleBindingUid": grant}, "evidenceDirectory": self.directory,
                    "jobCapture": self.directory / "job.json",
                    "podCapture": self.directory / "pod.json"},
            consumer="proof", context="kind-registered", approved=approved, evidence_binding=lambda: bound,
            provider_revision=PREVIOUS_CLOSURE_PROVIDER if closure or audit_capable else LEGACY_PROVIDER,
            binding=binding,
            reader_binding=SimpleNamespace(name=reader, namespace="proof-apps"),
            subjects={
                "projection": principal,
                "target": "system:serviceaccount:proof-apps:recovery-clock-witness",
                "job": "system:serviceaccount:proof-data:recovery-job-observer",
                "pods": "system:serviceaccount:proof-data:recovery-job-pod-witness",
            },
            receipt=lambda: receipt,
        )
        if closure or audit_capable:
            self.stage_withdrawal_audit_policy(status, closure=closure)
        status.get_capture = lambda **kwargs: RehearsalStatus.get_capture(status, **kwargs)
        witness = bound | {
            "principal": principal, "namespace": "proof-apps", "roleBinding": reader + "-status",
            "roleBindingUid": grant, "roleBindingRemoved": True, "namedPodGetDenied": True,
            "namedPodLogGetDenied": True, "withdrawnAt": timestamp,
        }
        return status, provider, witness, receipt

    def write_withdrawal(self, status, provider, witness, *, witness_matches=True):
        if witness_matches:
            witness = witness | {"providerReceiptSha256": hashlib.sha256(
                json.dumps(provider, sort_keys=True, separators=(",", ":")).encode(),
            ).hexdigest()}
        write_private(status.config["providerWithdrawalReceipt"], provider)
        write_private(status.config["statusWithdrawalEvidence"], witness)

    def retain_job_capture(self, status, job_uid):
        job = status.approved
        write_private(status.config["jobCapture"], {
            "registration": job.registration, "cluster_name": job.cluster_name,
            "kube_system_uid": job.kube_system_uid, "operation_digest": job.operation_digest,
            "namespace": job.namespace, "name": job.name,
            "empty_list_resource_version": "32", "initial_bookmark_resource_version": "38", "job_uid": job_uid,
        })

    def configure_handoff(self, status, provider):
        return {
            "binding": status.binding.record(), "jobName": status.approved.name,
            "launchCutoff": "2026-01-01T09:55:00Z",
            "providerHandoff": {
                **{key: provider[key] for key in ("format", "consumer", "name", "context", "profile",
                                                  "target", "incarnation", "operationDigest", "observer")},
                "providerRevision": status.provider_revision, "outcome": "configured",
                "lastCompletedPhase": "activation-verified",
                "launchGate": {
                    "cutoff": "2026-01-01T09:55:00Z", "emptyListResourceVersion": "32",
                    "initialBookmarkResourceVersion": "38", "handoffReady": True,
                    "launcherBinding": {
                        "uid": "8557c8b3-972b-43a8-9668-9d0d41c2e9c9",
                        "creationTimestamp": "2026-01-01T09:50:00Z", "verifiedAt": "2026-01-01T09:50:02Z",
                    },
                },
            },
        }

    def test_withdrawal_requires_both_scoped_records_and_preserves_verdicts(self):
        status, provider, witness, receipt = self.withdrawal_fixture()
        execution = {"verdict": "exited-zero", "reason": "job-terminal", "observedAt": witness["withdrawnAt"]}
        projection = {"verdict": "unresolved", "reason": "projection-timeout", "observedAt": None}
        receipt._record(execution, projection)
        self.write_withdrawal(status, provider, witness | {"namedPodLogGetDenied": False})
        with self.assertRaisesRegex(ValueError, "status grant withdrawal"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read()["withdrawnAt"])

        self.write_withdrawal(status, provider, witness)
        record_withdrawal(status)
        self.assertEqual(receipt.read(), status.binding.record() | {
            "execution": execution, "projection": projection, "withdrawnAt": witness["withdrawnAt"],
        })

    def test_completed_audited_closure_is_recorded_without_creating_a_job_verdict(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        handoff = self.configure_handoff(status, provider)
        launcher = f"RoleBinding/{status.approved.attempt_label}/{status.approved.namespace}"
        provider["resourceUIDs"][launcher] = handoff["providerHandoff"]["launchGate"]["launcherBinding"]["uid"]
        self.retain_job_capture(status, None)
        self.write_withdrawal(status, provider, witness)
        write_private(self.directory / "configure-handoff.json", handoff)

        record_withdrawal(status)

        self.assertEqual(receipt.read(), status.binding.record() | {
            "execution": {"verdict": "unresolved", "reason": "job-unverified", "observedAt": None},
            "projection": {"verdict": "unresolved", "reason": "job-unverified", "observedAt": None},
            "withdrawnAt": witness["withdrawnAt"],
        })

    def test_completed_closure_after_interrupted_configure_needs_no_local_handoff(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        status.provider_revision = CURRENT_PROVIDER
        self.retain_job_capture(status, None)
        self.write_withdrawal(status, provider, witness)

        record_withdrawal(status)

        self.assertEqual(receipt.read()["withdrawnAt"], witness["withdrawnAt"])

    def test_audited_closure_requires_the_exact_qualified_opted_in_policy(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        self.write_withdrawal(status, provider, witness)
        path = status.config["auditPolicy"]
        path.write_bytes(b" " + path.read_bytes())
        with self.assertRaisesRegex(ValueError, "audit policy"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

        self.stage_withdrawal_audit_policy(status, closure=False)
        with self.assertRaisesRegex(ValueError, "completed provider withdrawal"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

    def test_audited_closure_preserves_audit_policy_custody_and_rejects_duplicate_keys(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        self.write_withdrawal(status, provider, witness)
        path = status.config["auditPolicy"]
        original = path.read_bytes()

        path.chmod(0o644)
        with self.assertRaises(PermissionError):
            record_withdrawal(status)
        path.chmod(0o600)

        alias = self.directory / "policy-alias.json"
        alias.hardlink_to(path)
        with self.assertRaises(PermissionError):
            record_withdrawal(status)
        alias.unlink()
        alias.symlink_to(path)
        status.config["auditPolicy"] = alias
        with self.assertRaises(OSError):
            record_withdrawal(status)
        status.config["auditPolicy"] = path

        oversized = original + b" " * 65_536
        path.write_bytes(oversized)
        status.audit_policy_sha256 = hashlib.sha256(oversized).hexdigest()
        with self.assertRaises(PermissionError):
            record_withdrawal(status)

        duplicate = b'{"kind":"Policy",' + original[1:]
        path.write_bytes(duplicate)
        status.audit_policy_sha256 = hashlib.sha256(duplicate).hexdigest()
        with self.assertRaisesRegex(ValueError, "Ambiguous private recovery metadata"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

    def test_audited_provider_ordinary_target_records_only_the_legacy_profile(self):
        status, provider, witness, receipt = self.withdrawal_fixture(audit_capable=True)
        self.stage_withdrawal_audit_policy(status, closure=False, namespace="proof-data", creator="proof-apps")
        self.write_withdrawal(status, provider | {"profile": "kind-recovery-qualification"}, witness)
        with self.assertRaisesRegex(ValueError, "completed provider withdrawal"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

        self.write_withdrawal(status, provider, witness)
        record_withdrawal(status)
        self.assertEqual(receipt.read()["withdrawnAt"], witness["withdrawnAt"])

    def test_audited_target_records_the_unversioned_terminal_receipt(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        provider = {
            key: value for key, value in provider.items()
            if key not in {"version", "reason", "auditInterval"}
        }
        job_uid = "49cc0634-3c22-4c12-b6f6-ded2518812ab"
        pod_uid = "796b6fd5-07a1-4adf-90aa-e20ae7a38ad3"
        provider.update(jobUID=job_uid, podUIDs=[pod_uid])
        launcher = f"RoleBinding/{status.approved.attempt_label}/{status.approved.namespace}"
        provider["resourceUIDs"][launcher] = "8557c8b3-972b-43a8-9668-9d0d41c2e9c9"
        self.retain_job_capture(status, job_uid)
        write_private(status.config["podCapture"], status.binding.record() | {"jobUid": job_uid, "podUid": pod_uid})
        self.write_withdrawal(status, provider, witness)

        record_withdrawal(status)

        self.assertEqual(receipt.read()["withdrawnAt"], witness["withdrawnAt"])

    def test_audited_closure_refuses_incomplete_or_conflicting_proof(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        interval = provider["auditInterval"]
        missing_interval = {key: value for key, value in provider.items() if key != "auditInterval"}
        variants = {
            "unknown version": provider | {"version": 3},
            "float version": provider | {"version": 2.0},
            "wrong disposition": provider | {"reason": "unused"},
            "incomplete withdrawal": provider | {"lastCompletedPhase": "execution-rechecked"},
            "foreign target": provider | {"target": "owner/foreign"},
            "foreign incarnation": provider | {"incarnation": "foreign"},
            "foreign attempt": provider | {"operationDigest": "sha256:" + "b" * 64},
            "missing proof": missing_interval,
            "weak digest": provider | {"auditInterval": interval | {"proofDigest": "sha256:abc"}},
            "extra interval field": provider | {"auditInterval": interval | {"accepted": False}},
            "wrong timestamp type": provider | {"auditInterval": interval | {"startUtc": 42}},
            "start at cutoff": provider | {"auditInterval": interval | {"startUtc": interval["cutoff"]}},
            "end before cutoff": provider | {"auditInterval": interval | {"endUtc": interval["startUtc"]}},
            "end after withdrawal": provider | {"auditInterval": interval | {"endUtc": "2026-01-01T10:01:00Z"}},
            "accepted job": provider | {"jobUID": "796b6fd5-07a1-4adf-90aa-e20ae7a38ad3"},
            "accepted pod": provider | {"podUIDs": ["796b6fd5-07a1-4adf-90aa-e20ae7a38ad3"]},
        }
        for case, record in variants.items():
            with self.subTest(case=case):
                self.write_withdrawal(status, record, witness)
                with self.assertRaisesRegex(ValueError, "provider|closure|withdrawal"):
                    record_withdrawal(status)
                self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_a_cutoff_that_differs_from_the_retained_handoff(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        write_private(self.directory / "configure-handoff.json", {
            "binding": status.binding.record(), "jobName": status.approved.name,
            "launchCutoff": "2026-01-01T09:54:00Z", "providerHandoff": {},
        })
        self.write_withdrawal(status, provider, witness)

        with self.assertRaisesRegex(ValueError, "cutoff"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_a_start_after_the_launchers_recorded_second(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        handoff = self.configure_handoff(status, provider)
        provider["auditInterval"]["startUtc"] = "2026-01-01T09:50:01.001Z"
        self.retain_job_capture(status, None)
        self.write_withdrawal(status, provider, witness)
        write_private(self.directory / "configure-handoff.json", handoff)

        with self.assertRaisesRegex(ValueError, "audit interval.*launcher activation"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_a_conflicting_retained_provider_handoff(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        launcher = f"RoleBinding/{status.approved.attempt_label}/{status.approved.namespace}"
        handoff = self.configure_handoff(status, provider)
        original_gate = handoff["providerHandoff"]["launchGate"]
        provider["resourceUIDs"][launcher] = original_gate["launcherBinding"]["uid"]
        self.retain_job_capture(status, None)
        self.write_withdrawal(status, provider, witness)

        variants = {
            "different provider revision": {"providerRevision": CURRENT_PROVIDER},
            "foreign operation": {"operationDigest": "sha256:" + "b" * 64},
            "nested cutoff": {"launchGate": original_gate | {"cutoff": "2026-01-01T09:54:00Z"}},
            "other cursor": {"launchGate": original_gate | {"initialBookmarkResourceVersion": "39"}},
            "other launcher": {"launchGate": original_gate | {
                "launcherBinding": original_gate["launcherBinding"] | {
                    "uid": "cb700b73-e922-40aa-a330-72abb01e7494",
                },
            }},
        }
        for case, changes in variants.items():
            with self.subTest(case=case):
                write_private(self.directory / "configure-handoff.json", handoff | {
                    "providerHandoff": handoff["providerHandoff"] | changes,
                })
                with self.assertRaisesRegex(ValueError, "configure handoff"):
                    record_withdrawal(status)
                self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_a_witness_for_another_receipt_or_unverified_denial(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        self.write_withdrawal(status, provider, witness)
        retained = read_private(status.config["statusWithdrawalEvidence"])
        replacement = provider | {
            "auditInterval": provider["auditInterval"] | {"proofDigest": "sha256:" + "c" * 64},
        }
        for record, denial, match in ((replacement, retained, False),
                                      (provider, witness | {"namedPodLogGetDenied": 1}, True)):
            self.write_withdrawal(status, record, denial, witness_matches=match)
            with self.assertRaisesRegex(ValueError, "independent status grant withdrawal"):
                record_withdrawal(status)
            self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_existing_job_or_pod_capture(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        self.write_withdrawal(status, provider, witness)
        job_uid = "49cc0634-3c22-4c12-b6f6-ded2518812ab"
        self.retain_job_capture(status, job_uid)
        with self.assertRaisesRegex(ValueError, "conflicting unused-attempt evidence"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

        status.config["jobCapture"].unlink()
        write_private(status.config["podCapture"], status.binding.record() | {
            "jobUid": job_uid, "podUid": "796b6fd5-07a1-4adf-90aa-e20ae7a38ad3",
        })
        with self.assertRaisesRegex(ValueError, "conflicting unused-attempt evidence"):
            record_withdrawal(status)
        self.assertIsNone(receipt.read())

    def test_audited_closure_refuses_an_existing_verified_execution_verdict(self):
        status, provider, witness, receipt = self.withdrawal_fixture(closure=True)
        self.write_withdrawal(status, provider, witness)
        execution = {"verdict": "exited-zero", "reason": "job-terminal", "observedAt": witness["withdrawnAt"]}
        projection = {"verdict": "unresolved", "reason": "projection-timeout", "observedAt": None}
        receipt._record(execution, projection)

        with self.assertRaisesRegex(ValueError, "conflicts with verified execution"):
            record_withdrawal(status)
        self.assertEqual(receipt.read(), status.binding.record() | {
            "execution": execution, "projection": projection, "withdrawnAt": None,
        })


if __name__ == "__main__":
    unittest.main()
