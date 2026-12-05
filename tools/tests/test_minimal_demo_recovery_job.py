import json
import sys
import tempfile
import socket
import time
import unittest
from dataclasses import replace
from contextlib import contextmanager
from copy import deepcopy
from pathlib import Path

from minimal_demo_recovery_job import (
    ApprovedJob, JobCapture, JobObserver, KubectlRead, ReadUnavailable, UnverifiedJob,
)

UID = "4f89820b-9ba7-4a94-8978-f38f7c20d7c6"
JOB_UID = "0eec38a9-ae17-4380-b063-b2ef04d8148b"
POD_UID = "41ca4380-293a-4bfc-aea8-dd4f38108a6d"
IMAGE = "registry.local/fleetiq/server@sha256:" + "a" * 64
ATTEMPT_LABEL = "k8s-infrastructure.io/demo-attempt"
NAMESPACE = "rehearsal-data"
NAME = "synthetic-rebuild"
CLUSTER = "rehearsal-one"
REGISTRATION = "ops/disposable"
OPERATION = {
    "name": NAME,
    "namespace": NAMESPACE,
    "deadlineSeconds": 300,
    "podSpec": {
        "securityContext": {"runAsUser": 10001, "runAsGroup": 10001},
        "volumes": [
            {"name": "database-ca", "configMap": {"name": "workload-database-ca"}},
        ],
        "containers": [
            {
                "name": "rebuild-current",
                "image": IMAGE,
                "imagePullPolicy": "Never",
                "command": ["/usr/local/bin/fleetiq-server"],
                "args": ["rebuild-current"],
                "env": [
                    {
                        "name": "DATABASE_URL",
                        "valueFrom": {
                            "secretKeyRef": {"name": "fleetiq-db-rebuild-current-url", "key": "url"},
                        },
                    },
                    {"name": "FLEETIQ_PROJECTION_REBUILD_TENANT", "value": "synthetic-01"},
                ],
                "volumeMounts": [
                    {"name": "database-ca", "mountPath": "/etc/fleetiq/database", "readOnly": True},
                ],
                "resources": {
                    "requests": {"cpu": "100m", "memory": "192Mi"},
                    "limits": {"cpu": "1", "memory": "384Mi"},
                },
                "securityContext": {"readOnlyRootFilesystem": True},
            },
        ],
    },
    "target": {"registration": REGISTRATION, "clusterName": CLUSTER, "kubeSystemUid": UID},
    "observer": {"kind": "User", "name": "job-observer"},
    "launchWindowSeconds": 120,
}
DIGEST = "sha256:75cf40e011b938aa1409c1ba54ec5fbf91349359cfcc4916ddeb09e466d08005"
ATTEMPT = "demo-launch-" + DIGEST.removeprefix("sha256:")[:24]
BOOKMARK = {
    "type": "BOOKMARK",
    "object": {"metadata": {
        "resourceVersion": "132",
        "annotations": {"k8s.io/initial-events-end": "true"},
    }},
}
JOB_LIST_PATH = f"/apis/batch/v1/namespaces/{NAMESPACE}/jobs?fieldSelector=metadata.name%3D{NAME}"
TARGET_PATH = "/api/v1/namespaces/kube-system"


def deadline():
    return time.monotonic_ns() + 2_000_000_000


def challenge(**changes):
    return {
        "nonce": "d" * 64,
        "incarnation": UID,
        "namespace": NAMESPACE,
        "name": NAME,
        "operationDigest": DIGEST,
        "observer": {**OPERATION["observer"], "apiGroup": "rbac.authorization.k8s.io"},
        **changes,
    }


def job_metadata():
    return {
        "apiVersion": "batch/v1",
        "kind": "Job",
        "metadata": {
            "namespace": NAMESPACE,
            "name": NAME,
            "uid": JOB_UID,
            "resourceVersion": "133",
            "labels": {ATTEMPT_LABEL: ATTEMPT},
        },
    }


def job_and_pod():
    labels = {
        ATTEMPT_LABEL: ATTEMPT,
        "batch.kubernetes.io/controller-uid": JOB_UID,
        "batch.kubernetes.io/job-name": NAME,
        "controller-uid": JOB_UID,
        "job-name": NAME,
    }
    inputs = deepcopy(OPERATION["podSpec"])
    inputs.update({
        "serviceAccountName": ATTEMPT.replace("launch", "run", 1),
        "automountServiceAccountToken": False,
        "enableServiceLinks": False,
        "restartPolicy": "Never",
        "terminationGracePeriodSeconds": 60,
        "nodeSelector": {"kubernetes.io/hostname": f"{CLUSTER}-worker"},
        "schedulerName": "default-scheduler",
        "dnsPolicy": "ClusterFirst",
    })
    inputs["securityContext"].update({
        "runAsNonRoot": True, "seccompProfile": {"type": "RuntimeDefault"},
    })
    inputs["containers"][0].update({
        "terminationMessagePath": "/dev/termination-log", "terminationMessagePolicy": "File",
    })
    inputs["containers"][0]["securityContext"].update({
        "allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]},
    })
    inputs["volumes"][0]["configMap"]["defaultMode"] = 420
    job = job_metadata()
    job.update({
        "spec": {
            "parallelism": 1,
            "completions": 1,
            "backoffLimit": 0,
            "activeDeadlineSeconds": 300,
            "podReplacementPolicy": "Failed",
            "suspend": False,
            "manualSelector": False,
            "completionMode": "NonIndexed",
            "selector": {"matchLabels": {"batch.kubernetes.io/controller-uid": JOB_UID}},
            "template": {"spec": deepcopy(inputs), "metadata": {"labels": labels}},
        },
        "status": {"active": 1, "conditions": []},
    })
    inputs.update({
        "nodeName": f"{CLUSTER}-worker",
        "serviceAccount": ATTEMPT.replace("launch", "run", 1),
        "priority": 0,
        "preemptionPolicy": "PreemptLowerPriority",
        "tolerations": [
            {
                "key": f"node.kubernetes.io/{condition}", "operator": "Exists",
                "effect": "NoExecute", "tolerationSeconds": 300,
            }
            for condition in ("not-ready", "unreachable")
        ],
    })
    pod = {
        "apiVersion": "v1",
        "kind": "Pod",
        "metadata": {
            "name": f"{NAME}-65pn3",
            "namespace": NAMESPACE,
            "uid": POD_UID,
            "labels": labels,
            "ownerReferences": [
                {"apiVersion": "batch/v1", "kind": "Job", "name": NAME, "uid": JOB_UID,
                 "controller": True, "blockOwnerDeletion": True},
            ],
        },
        "spec": inputs,
        "status": {"phase": "Running", "containerStatuses": [
            {
                "name": "rebuild-current",
                "image": IMAGE,
                "imageID": IMAGE,
                "restartCount": 0,
                "lastState": {},
                "state": {"running": {"startedAt": "2026-01-01T10:00:00Z"}},
            },
        ]},
    }
    return job, pod


class ReadAPI:
    def __init__(self, resources=None, events=()):
        self.resources = resources or {}
        self.events = list(events)
        self.watches = []

    def get(self, path, deadline_ns):
        if time.monotonic_ns() >= deadline_ns:
            raise TimeoutError
        result = self.resources[path]
        if isinstance(result, Exception):
            raise result
        return deepcopy(result)

    @contextmanager
    def watch(self, path, deadline_ns):
        self.watches.append(path)
        yield self

    def check_live(self):
        pass

    def read(self, deadline_ns):
        if self.events:
            result = self.events.pop(0)
            if isinstance(result, Exception):
                raise result
            return deepcopy(result)
        raise TimeoutError


class JobObserverTest(unittest.TestCase):
    def setUp(self):
        self.approved = ApprovedJob.from_operation(OPERATION, "rehearsal", DIGEST)
        self.target = ReadAPI({TARGET_PATH: {
            "apiVersion": "v1",
            "kind": "Namespace",
            "metadata": {"name": "kube-system", "uid": UID},
        }})
        self.jobs = ReadAPI({JOB_LIST_PATH: {
            "apiVersion": "batch/v1",
            "kind": "JobList",
            "metadata": {"resourceVersion": "125"},
            "items": [],
        }}, [BOOKMARK, {"type": "ADDED", "object": job_and_pod()[0]}])
        self.pods = ReadAPI()
        self.observer = JobObserver(self.approved, self.target, self.jobs, self.pods)

    def set_live_resources(self, job, *pods):
        self.jobs.resources[f"/apis/batch/v1/namespaces/{NAMESPACE}/jobs/{NAME}"] = job
        self.pods.resources[f"/api/v1/namespaces/{NAMESPACE}/pods"] = {
            "kind": "PodList", "apiVersion": "v1", "metadata": {"resourceVersion": "135"},
            "items": list(pods),
        }
        return JobCapture(REGISTRATION, CLUSTER, UID, DIGEST, NAMESPACE, NAME, "125", "132", JOB_UID)

    def test_verified_active_job_is_reported_without_waiting(self):
        capture = self.set_live_resources(*job_and_pod())

        execution = self.observer.observe(capture, deadline())

        self.assertEqual((execution.state, execution.job_uid, execution.pod_uid), (
            "running", JOB_UID, POD_UID,
        ))

    def test_core_pod_list_items_can_omit_type_metadata(self):
        job, pod = job_and_pod()
        del pod["apiVersion"]
        del pod["kind"]
        capture = self.set_live_resources(job, pod)

        self.assertEqual(self.observer.observe(capture, deadline()).pod_uid, POD_UID)

        pod["kind"] = "Service"
        self.assertEqual(self.observer.observe(capture, deadline()).state, "unverified")


    def test_containerd_tag_is_display_metadata_and_runtime_id_still_binds_image(self):
        job, pod = job_and_pod()
        container = pod["status"]["containerStatuses"][0]
        container["image"] = "registry.local/fleetiq/server:staged"
        capture = self.set_live_resources(job, pod)

        self.assertEqual(self.observer.observe(capture, deadline()).state, "running")

        config_digest = "sha256:" + "e" * 64
        container["imageID"] = f"containerd://{config_digest}"
        self.assertEqual(self.observer.observe(capture, deadline()).state, "unverified")
        observer = JobObserver(
            self.approved, self.target, self.jobs, self.pods, runtime_image_config_digest=config_digest,
        )
        self.assertEqual(observer.observe(capture, deadline()).state, "running")

    def test_only_the_reviewed_kind_import_alias_can_establish_execution(self):
        job, pod = job_and_pod()
        runtime_image = pod["status"]["containerStatuses"][0]
        alias = "docker.io/library/import-2026-12-03@" + IMAGE.split("@", 1)[1]
        runtime_image["imageID"] = alias
        capture = self.set_live_resources(job, pod)
        self.assertEqual(self.observer.observe(capture, deadline()).state, "unverified")
        observer = JobObserver(
            self.approved, self.target, self.jobs, self.pods, runtime_kind_import_alias=alias,
        )
        self.assertEqual(observer.observe(capture, deadline()).state, "running")
        runtime_image["imageID"] = alias.replace("2026-12-03", "2026-12-04")
        self.assertEqual(observer.observe(capture, deadline()).state, "unverified")
        for invalid in (alias.replace("docker.io/library", "registry.local/fleetiq"), alias[:-1] + "b"):
            with self.assertRaises(UnverifiedJob):
                JobObserver(self.approved, self.target, self.jobs, self.pods, runtime_kind_import_alias=invalid)


    def test_same_owner_pod_replacement_cannot_replace_the_retained_pod_uid(self):
        job, pod = job_and_pod()
        pod["metadata"]["uid"] = "51ca4380-293a-4bfc-aea8-dd4f38108a6d"
        capture = self.set_live_resources(job, pod)

        execution = self.observer.observe(capture, deadline(), original_pod_uid=POD_UID)

        self.assertEqual(execution.state, "unverified")
        self.assertIsNone(execution.pod_uid)

    def test_changed_job_or_pod_cannot_establish_execution(self):
        for changed in ("job UID", "Job input", "Pod owner", "Pod input", "admitted security", "runtime image", "extra Pod"):
            with self.subTest(changed=changed):
                job, pod = job_and_pod()
                pods = [pod]
                if changed == "job UID":
                    job["metadata"]["uid"] = POD_UID
                elif changed == "Job input":
                    job["spec"]["template"]["spec"]["containers"][0]["args"] = ["other-operation"]
                elif changed == "Pod owner":
                    pod["metadata"]["ownerReferences"][0]["controller"] = False
                elif changed == "Pod input":
                    pod["spec"]["containers"][0]["env"][1]["value"] = "different-tenant"
                elif changed == "admitted security":
                    job["spec"]["template"]["spec"]["containers"][0]["securityContext"].pop("capabilities")
                elif changed == "runtime image":
                    pod["status"]["containerStatuses"][0]["imageID"] = "sha256:" + "c" * 64
                else:
                    extra = deepcopy(pod)
                    extra["metadata"]["uid"] = "a0000000-0000-4000-8000-000000000000"
                    extra["metadata"]["labels"].pop(ATTEMPT_LABEL)
                    pods.append(extra)
                capture = self.set_live_resources(job, *pods)

                self.assertEqual(self.observer.observe(capture, deadline()).state, "unverified")

    def test_live_job_cannot_seed_original_uid_and_denials_stay_unavailable(self):
        capture = self.set_live_resources(*job_and_pod())
        self.assertEqual(self.observer.observe(replace(capture, job_uid=None), deadline()).state, "unverified")
        self.target.resources[TARGET_PATH]["metadata"]["uid"] = POD_UID
        self.assertEqual(self.observer.observe(capture, deadline()).state, "unverified")
        self.target.resources[TARGET_PATH] = ReadUnavailable("synthetic authorization denial")
        self.assertEqual(self.observer.observe(capture, deadline()).state, "unavailable")
        self.assertEqual(self.observer.observe(capture, time.monotonic_ns() - 1).state, "timeout")

    def test_initial_watch_rejects_wrong_challenge_target_or_nonempty_snapshot(self):
        for changed in ("name", "digest", "observer", "target", "list", "initial stream"):
            with self.subTest(changed=changed):
                self.setUp()
                request = challenge()
                if changed == "name":
                    request["name"] = "different-job"
                elif changed == "digest":
                    request["operationDigest"] = "sha256:" + "f" * 64
                elif changed == "observer":
                    request["observer"]["name"] = "different-observer"
                elif changed == "target":
                    self.target.resources[TARGET_PATH]["metadata"]["uid"] = POD_UID
                elif changed == "list":
                    self.jobs.resources[JOB_LIST_PATH]["items"] = [job_metadata()]
                else:
                    self.jobs.events.insert(0, {"type": "ADDED", "object": job_and_pod()[0]})

                records = []
                provider, observer = socket.socketpair()
                with provider, observer:
                    provider.settimeout(1)
                    provider.sendall(json.dumps(request).encode() + b"\n")

                    with self.assertRaises(UnverifiedJob):
                        self.observer.capture(observer, deadline(), deadline(), records.append)

                    self.assertEqual(provider.recv(8192), b"")
                    self.assertEqual(records, [])

    def test_expired_replay_does_not_fill_the_original_uid(self):
        self.jobs.events = [BOOKMARK, None, {"type": "ERROR", "object": {"code": 410}}]
        records = []
        provider, observer = socket.socketpair()
        with provider, observer:
            provider.sendall(json.dumps(challenge()).encode() + b"\n")

            with self.assertRaises(UnverifiedJob):
                self.observer.capture(observer, deadline(), deadline(), records.append)

        self.assertEqual([record.job_uid for record in records], [None])

    def test_watched_addition_with_wrong_inputs_is_never_retained_as_original(self):
        changed, _ = job_and_pod()
        changed["spec"]["template"]["spec"]["containers"][0]["env"][1]["value"] = "different-tenant"
        self.jobs.events = [BOOKMARK, {"type": "ADDED", "object": changed}]
        records = []
        provider, observer = socket.socketpair()
        with provider, observer:
            provider.sendall(json.dumps(challenge()).encode() + b"\n")

            with self.assertRaises(UnverifiedJob):
                self.observer.capture(observer, deadline(), deadline(), records.append)

        self.assertEqual([record.job_uid for record in records], [None])


    def test_terminal_condition_and_matching_pod_exit_are_independently_verified(self):
        for condition, count, phase, exit_code, expected in (
            ("Complete", "succeeded", "Succeeded", 0, "exited-zero"),
            ("Failed", "failed", "Failed", 8, "exited-nonzero"),
            ("Complete", "succeeded", "Failed", 8, "unverified"),
            ("Failed", "failed", "Succeeded", 0, "unverified"),
        ):
            with self.subTest(condition=condition, exit_code=exit_code):
                job, pod = job_and_pod()
                job["status"] = {"conditions": [{"type": condition, "status": "True"}], count: 1}
                pod["status"]["phase"] = phase
                pod["status"]["containerStatuses"][0]["state"] = {
                    "terminated": {
                        "startedAt": "2026-01-01T10:00:00Z",
                        "finishedAt": "2026-01-01T10:00:02Z",
                        "exitCode": exit_code,
                    },
                }
                capture = self.set_live_resources(job, pod)

                self.assertEqual(self.observer.observe(capture, deadline()).state, expected)


    def test_acknowledges_original_empty_watch_and_retains_uid_from_added(self):
        records = []
        provider, observer = socket.socketpair()
        with provider, observer:
            provider.settimeout(1)
            provider.sendall(json.dumps(challenge()).encode() + b"\n")
            captured = self.observer.capture(observer, deadline(), deadline(), records.append)
            with provider.makefile("rb") as stream:
                acknowledgment = json.loads(stream.readline())

        self.assertEqual(acknowledgment, {
            **challenge(),
            "emptyListResourceVersion": "125",
            "initialBookmark": BOOKMARK,
        })
        self.assertEqual(self.jobs.watches, [
            f"{JOB_LIST_PATH}&resourceVersion=125&watch=true&sendInitialEvents=true"
            "&resourceVersionMatch=NotOlderThan&allowWatchBookmarks=true",
        ])
        self.assertEqual([record.job_uid for record in records], [None, JOB_UID])
        self.assertEqual(captured.job_uid, JOB_UID)
        self.assertEqual(captured.operation_digest, DIGEST)
        self.assertEqual(captured.kube_system_uid, UID)


    def test_disconnect_replays_only_from_original_empty_list_version(self):
        self.jobs.events = [BOOKMARK, None, {"type": "ADDED", "object": job_and_pod()[0]}, None]
        records = []
        provider, observer = socket.socketpair()
        with provider, observer:
            provider.sendall(json.dumps(challenge()).encode() + b"\n")
            captured = self.observer.capture(observer, deadline(), deadline(), records.append)

        self.assertEqual(self.jobs.watches[-1], (
            f"{JOB_LIST_PATH}&resourceVersion=125&watch=true&timeoutSeconds=1"
        ))
        self.assertEqual([record.job_uid for record in records], [None, JOB_UID])
        self.assertEqual(captured.job_uid, JOB_UID)


class KubectlReadTest(unittest.TestCase):
    def test_only_exact_raw_deployment_not_found_proves_absence(self):
        with tempfile.TemporaryDirectory() as temporary:
            binary = Path(temporary, "kubectl")
            binary.write_text(f"#!{sys.executable}\n" + """
import sys
args = sys.argv[1:]
assert args[:4] == ['--kubeconfig', '/approved/private-config', '--context', 'reviewed']
assert args[4].startswith('--request-timeout=')
assert args[5:7] == ['get', '--raw']
prefix = '/apis/apps/v1/namespaces/proof-apps/deployments/'
assert len(args) == 8 and args[7].startswith(prefix)
name = args[7][len(prefix):]
if name == 'fleet-present':
    print('{"kind":"Deployment"}')
elif name == 'fleet-missing':
    print(f'Error from server (NotFound): deployments.apps "{name}" not found', file=sys.stderr)
    sys.exit(1)
else:
    print('Error from server (Forbidden)', file=sys.stderr)
    sys.exit(1)
""")
            binary.chmod(0o700)
            reader = KubectlRead(binary, "/approved/private-config", "reviewed")

            self.assertTrue(reader.deployment_absent("proof-apps", "fleet-missing", deadline()))
            self.assertFalse(reader.deployment_absent("proof-apps", "fleet-present", deadline()))
            with self.assertRaises(OSError):
                reader.deployment_absent("proof-apps", "fleet-denied", deadline())

    def test_explicit_context_and_bounded_raw_reads_and_streams(self):
        with tempfile.TemporaryDirectory() as temporary:
            binary = Path(temporary, "kubectl")
            binary.write_text(f"#!{sys.executable}\n" + """
import json
import sys
import time
args = sys.argv[1:]
assert args[:4] == ['--kubeconfig', '/approved/private-config', '--context', 'reviewed']
assert args[4].startswith('--request-timeout=')
assert args[5:7] == ['get', '--raw']
if args[7] == '/api/v1/log':
    print('sample 1')
elif args[7].endswith('watch=true'):
    print(json.dumps({'type': 'BOOKMARK'}), flush=True)
    time.sleep(0.25)
    print(json.dumps({'type': 'ADDED'}), flush=True)
else:
    print(json.dumps({'kind': 'Namespace'}))
""")
            binary.chmod(0o700)
            reader = KubectlRead(binary, "/approved/private-config", "reviewed")

            self.assertEqual(reader.get("/api/v1/namespaces/kube-system", deadline()), {"kind": "Namespace"})
            self.assertEqual(reader.text("/api/v1/log", deadline()), "sample 1\n")
            with reader.watch("/apis/batch/v1/jobs?watch=true", deadline()) as watch:
                self.assertEqual(watch.read(deadline()), {"type": "BOOKMARK"})
                watch.check_live()
                self.assertEqual(watch.read(deadline()), {"type": "ADDED"})
                self.assertIsNone(watch.read(deadline()))


if __name__ == "__main__":
    unittest.main()
