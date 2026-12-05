"""Read-only observation of one approved minimal-demo rebuild-current Job."""

from __future__ import annotations

import hashlib
import json
import math
import os
import re
import select
import socket
import time
from contextlib import AbstractContextManager, contextmanager
from copy import deepcopy
from dataclasses import dataclass, replace
from pathlib import Path
from typing import Callable, Iterator, Literal, Protocol
from urllib.parse import urlencode

from tools.minimal_demo_recovery_io import BoundedChild, bounded_child

ATTEMPT_LABEL = "k8s-infrastructure.io/demo-attempt"
INITIAL_EVENTS_END = "k8s.io/initial-events-end"
TARGET_PATH = "/api/v1/namespaces/kube-system"
NS_PER_SECOND = 1_000_000_000
DIGEST = re.compile(r"sha256:[a-f0-9]{64}")
KIND_IMPORT_REPOSITORY = re.compile(r"docker\.io/library/import-[0-9]{4}-[0-9]{2}-[0-9]{2}")
DNS_LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")
RESOURCE_VERSION = re.compile(r"[a-zA-Z0-9._:-]{1,253}")
UUID = re.compile(r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}")


class UnverifiedJob(ValueError):
    """The evidence cannot establish the single approved Job."""


class ReadUnavailable(OSError):
    """A read failed without conclusive identity or execution evidence."""


class _WatchDisconnected(ReadUnavailable):
    """The initial stream ended before observing a conclusive Job addition."""


class Watch(Protocol):
    def check_live(self) -> None: ...

    def read(self, deadline_ns: int) -> dict | None: ...


class JobRead(Protocol):
    def get(self, path: str, deadline_ns: int) -> dict: ...


class JobWatchRead(JobRead, Protocol):
    def watch(self, path: str, deadline_ns: int) -> AbstractContextManager[Watch]: ...


def _validate(pattern: re.Pattern, value: object) -> str:
    if not isinstance(value, str) or not pattern.fullmatch(value):
        raise UnverifiedJob("Invalid approved Job or observation binding")
    return value


def _version(value: object) -> str:
    version = _validate(RESOURCE_VERSION, value)
    if version == "0":
        raise UnverifiedJob("Invalid Job watch resource version")
    return version


def _remaining(deadline_ns: int) -> float:
    remaining_ns = deadline_ns - time.monotonic_ns()
    if remaining_ns <= 0:
        raise TimeoutError("Job observation deadline exceeded")
    return remaining_ns / NS_PER_SECOND


def _unique_object(pairs: list[tuple[str, object]]) -> dict:
    value = {}
    for key, member in pairs:
        if key in value:
            raise UnverifiedJob("Repeated member in Job observation record")
        value[key] = member
    return value


def _parse_object(data: bytes) -> dict:
    try:
        value = json.loads(data.decode("utf-8"), object_pairs_hook=_unique_object)
    except (ValueError, RecursionError):
        raise UnverifiedJob("Malformed Job observation record") from None
    if not isinstance(value, dict):
        raise UnverifiedJob("Expected a Job observation object")
    return value


@dataclass(frozen=True)
class ApprovedJob:
    registration: str
    cluster_name: str
    kube_system_uid: str
    operation_digest: str
    namespace: str
    name: str
    deadline_seconds: int
    launch_window_seconds: int
    _observer_json: str
    _pod_spec_json: str

    @classmethod
    def from_operation(cls, operation: dict, consumer: str, approved_digest: str) -> ApprovedJob:
        """Bind the unmodified Helm operation to the reviewed provider digest."""
        try:
            if set(operation) != {
                "target", "observer", "launchWindowSeconds", "namespace", "name",
                "deadlineSeconds", "podSpec",
            }:
                raise UnverifiedJob("Expected the gated rebuild-current operation")
            serialized = json.dumps(
                {"consumer": _validate(DNS_LABEL, consumer), **operation},
                sort_keys=True, separators=(",", ":"), allow_nan=False,
            )
            if "sha256:" + hashlib.sha256(serialized.encode()).hexdigest() != approved_digest:
                raise UnverifiedJob("The operation does not match the reviewed provider digest")
            target = operation["target"]
            if set(target) != {"registration", "clusterName", "kubeSystemUid"}:
                raise UnverifiedJob("Expected the reviewed registered target")
            registration = target["registration"]
            slug = r"[a-z0-9]+(?:-[a-z0-9]+)*"
            _validate(re.compile(rf"{slug}/{slug}"), registration)
            cluster = _validate(DNS_LABEL, target["clusterName"])
            key = _validate(UUID, target["kubeSystemUid"])
            namespace = _validate(DNS_LABEL, operation["namespace"])
            name = _validate(re.compile(r"[a-z][a-z0-9-]{0,48}[a-z0-9]"), operation["name"])
            deadline = operation["deadlineSeconds"]
            window = operation["launchWindowSeconds"]
            if (
                namespace != f"{consumer}-data"
                or type(deadline) is not int or deadline != 300
                or type(window) is not int or not 1 <= window <= 900
            ):
                raise UnverifiedJob("Unexpected Job scope or reviewed bounds")

            observer = dict(operation["observer"])
            if set(observer) == {"kind", "name"} and observer["kind"] == "User":
                _validate(re.compile(r"[A-Za-z0-9][A-Za-z0-9@._:+/-]{0,252}"), observer["name"])
                if observer["name"].startswith("system:"):
                    raise UnverifiedJob("Observer must use its approved individual identity")
                observer["apiGroup"] = "rbac.authorization.k8s.io"
            elif set(observer) == {"kind", "name", "namespace"} and observer["kind"] == "ServiceAccount":
                _validate(DNS_LABEL, observer["namespace"])
                _validate(re.compile(r"[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?"), observer["name"])
                if observer["name"] == "default":
                    raise UnverifiedJob("Observer must use its approved individual identity")
            else:
                raise UnverifiedJob("Unexpected reviewed observer subject")

            pod = deepcopy(operation["podSpec"])
            if pod.keys() - {"containers", "volumes", "securityContext", "enableServiceLinks"}:
                raise UnverifiedJob("Unexpected rebuild-current Pod template")
            (container,) = pod["containers"]
            if (
                container.get("name") != "rebuild-current"
                or container.get("command") != ["/usr/local/bin/fleetiq-server"]
                or container.get("args") != ["rebuild-current"]
                or container.get("imagePullPolicy") != "Never"
            ):
                raise UnverifiedJob("Unexpected rebuild-current invocation")
            _validate(re.compile(r"[a-zA-Z0-9/_.:-]+@sha256:[a-f0-9]{64}"), container["image"])
            security = container.get("securityContext", {})
            if not isinstance(security, dict) or set(security) - {"runAsUser", "runAsGroup", "readOnlyRootFilesystem"}:
                raise UnverifiedJob("Unexpected reviewed rebuild-current container security context")
            # The pinned provider adds these restrictions to the reviewed carrier.
            container["securityContext"] = {
                **security, "allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]},
            }

            launcher = "demo-launch-" + approved_digest.removeprefix("sha256:")[:24]
            pod.update(
                serviceAccountName=launcher.replace("launch", "run", 1),
                automountServiceAccountToken=False,
                enableServiceLinks=False,
                restartPolicy="Never",
                terminationGracePeriodSeconds=60,
                nodeSelector={"kubernetes.io/hostname": f"{cluster}-worker"},
                securityContext={
                    **pod["securityContext"],
                    "runAsNonRoot": True,
                    "seccompProfile": {"type": "RuntimeDefault"},
                },
            )
            return cls(
                registration, cluster, key, approved_digest, namespace, name, deadline, window,
                json.dumps(observer), json.dumps(pod),
            )
        except UnverifiedJob:
            raise
        except (KeyError, TypeError, ValueError, AttributeError):
            raise UnverifiedJob("Malformed approved rebuild-current operation") from None

    @property
    def attempt_label(self) -> str:
        return "demo-launch-" + self.operation_digest.removeprefix("sha256:")[:24]

    @property
    def pod_spec(self) -> dict:
        return json.loads(self._pod_spec_json)

    @property
    def challenge_fields(self) -> dict:
        return {
            "incarnation": self.kube_system_uid,
            "namespace": self.namespace,
            "name": self.name,
            "operationDigest": self.operation_digest,
            "observer": json.loads(self._observer_json),
        }

    def binding(self) -> tuple[str, ...]:
        return (
            self.registration, self.cluster_name, self.kube_system_uid,
            self.operation_digest, self.namespace, self.name,
        )


@dataclass(frozen=True)
class JobCapture:
    registration: str
    cluster_name: str
    kube_system_uid: str
    operation_digest: str
    namespace: str
    name: str
    empty_list_resource_version: str
    initial_bookmark_resource_version: str
    job_uid: str | None

    def binding(self) -> tuple[str, ...]:
        return (
            self.registration, self.cluster_name, self.kube_system_uid,
            self.operation_digest, self.namespace, self.name,
        )


@dataclass(frozen=True)
class ExecutionObservation:
    state: Literal["running", "exited-zero", "exited-nonzero", "unverified", "unavailable", "timeout"]
    job_uid: str | None = None
    pod_uid: str | None = None


def _canonical_pod_spec(spec: dict) -> dict:
    """Compare the reviewed spec after Kubernetes 1.35 API defaulting."""
    value = deepcopy(spec)
    value.setdefault("dnsPolicy", "ClusterFirst")
    value.setdefault("schedulerName", "default-scheduler")
    alias = value.pop("serviceAccount", value["serviceAccountName"])
    if alias != value["serviceAccountName"]:
        raise UnverifiedJob("Unexpected Job runtime ServiceAccount")
    for field in ("initContainers", "ephemeralContainers", "volumes"):
        if value.get(field) == []:
            value.pop(field)
    for volume in value.get("volumes", []):
        for source in ("configMap", "secret"):
            if source in volume:
                volume[source].setdefault("defaultMode", 420)
    for container in value["containers"]:
        container.setdefault("terminationMessagePath", "/dev/termination-log")
        container.setdefault("terminationMessagePolicy", "File")
        for field in ("args", "command", "env", "envFrom", "volumeMounts"):
            if container.get(field) == []:
                container.pop(field)
    return value


def _repo_digest(image: str) -> str:
    repository, digest = image.rsplit("@", 1)
    if ":" in repository.rsplit("/", 1)[-1]:
        repository = repository.rsplit(":", 1)[0]
    return f"{repository}@{digest}"


def _default_toleration(toleration: dict) -> bool:
    return (
        toleration.get("key") in {"node.kubernetes.io/not-ready", "node.kubernetes.io/unreachable"}
        and toleration == {
            "key": toleration["key"], "operator": "Exists",
            "effect": "NoExecute", "tolerationSeconds": 300,
        }
    )


def _challenge(peer: socket.socket, approved: ApprovedJob, deadline_ns: int) -> dict:
    record = bytearray()
    while len(record) < 8192:
        peer.settimeout(_remaining(deadline_ns))
        chunk = peer.recv(8192 - len(record))
        if not chunk:
            break
        record.extend(chunk)
        if b"\n" in chunk:
            line, trailing = record.split(b"\n", 1)
            if trailing or len(line) > 8191:
                break
            value = _parse_object(line)
            nonce = _validate(re.compile(r"[a-f0-9]{64}"), value.get("nonce"))
            if value == {"nonce": nonce, **approved.challenge_fields}:
                return value
            break
    raise UnverifiedJob("Readiness challenge does not name the reviewed attempt")


def _close_peer(peer: socket.socket) -> None:
    try:
        peer.shutdown(socket.SHUT_RDWR)
    except OSError:
        pass


class JobObserver:
    """Capture the original ADDED with the narrow observer before reading live status."""

    def __init__(
        self, approved: ApprovedJob, target_reader: JobRead,
        job_reader: JobWatchRead, pod_reader: JobRead, *,
        runtime_image_config_digest: str | None = None,
        runtime_kind_import_alias: str | None = None,
    ) -> None:
        if target_reader is job_reader or target_reader is pod_reader or job_reader is pod_reader:
            raise ValueError("Use separate target, Job observer and Pod witness read clients")
        self.approved = approved
        self._target_reader = target_reader
        self._jobs = job_reader
        self._pods = pod_reader
        self._jobs_path = f"/apis/batch/v1/namespaces/{approved.namespace}/jobs"
        self._pod_spec = _canonical_pod_spec(approved.pod_spec)
        container, = self._pod_spec["containers"]
        self._runtime_image_ids = {_repo_digest(container["image"])}
        if runtime_image_config_digest is not None:
            self._runtime_image_ids.add(_validate(DIGEST, runtime_image_config_digest))
        if runtime_kind_import_alias is not None:
            if not isinstance(runtime_kind_import_alias, str):
                raise UnverifiedJob("The reviewed kind alias must be an image reference")
            repository, _, digest = runtime_kind_import_alias.partition("@")
            _validate(KIND_IMPORT_REPOSITORY, repository)
            if digest != container["image"].rsplit("@", 1)[1]:
                raise UnverifiedJob("The reviewed kind alias must carry the approved image digest")
            self._runtime_image_ids.add(runtime_kind_import_alias)

    def _verify_target(self, deadline_ns: int) -> None:
        target = self._target_reader.get(TARGET_PATH, deadline_ns)
        metadata = target.get("metadata", {})
        if (
            target.get("apiVersion") != "v1"
            or target.get("kind") != "Namespace"
            or metadata.get("name") != "kube-system"
            or metadata.get("deletionTimestamp")
            or metadata.get("uid") != self.approved.kube_system_uid
        ):
            raise UnverifiedJob("Live kube-system UID differs from the reviewed target")

    def _query(self, **parameters: str) -> str:
        query = urlencode({
            "fieldSelector": f"metadata.name={self.approved.name}",
            **parameters,
        })
        return f"{self._jobs_path}?{query}"

    def _job_uid(self, job: dict) -> str:
        metadata = job["metadata"]
        if (
            job.get("apiVersion") != "batch/v1" or job.get("kind") != "Job"
            or metadata.get("namespace") != self.approved.namespace
            or metadata.get("name") != self.approved.name
            or metadata.get("labels", {}).get(ATTEMPT_LABEL) != self.approved.attempt_label
            or metadata.get("deletionTimestamp")
        ):
            raise UnverifiedJob("The Job differs from the original reviewed attempt")
        return _validate(UUID, metadata.get("uid"))

    def _added_job(self, watch: Watch, deadline_ns: int) -> str:
        while True:
            _remaining(deadline_ns)
            event = watch.read(deadline_ns)
            if event is None:
                raise _WatchDisconnected("Exact-name Job watch disconnected before UID capture")
            if event.get("type") == "ADDED":
                added = event["object"]
                _version(added["metadata"].get("resourceVersion"))
                uid = self._job_uid(added)
                self._verify_job_inputs(added, uid)
                return uid
            if event.get("type") != "BOOKMARK":
                raise UnverifiedJob("Exact-name Job watch cannot establish the original addition")
            metadata = event["object"]["metadata"]
            _version(metadata.get("resourceVersion"))
            if metadata.get("annotations", {}).get(INITIAL_EVENTS_END) is not None:
                raise UnverifiedJob("Exact-name Job watch restarted its initial snapshot")

    def _verify_capture(self, capture: JobCapture) -> None:
        if capture.binding() != self.approved.binding():
            raise UnverifiedJob("Job watch evidence belongs to a different attempt")
        _version(capture.empty_list_resource_version)
        _version(capture.initial_bookmark_resource_version)
        if capture.job_uid is not None:
            _validate(UUID, capture.job_uid)

    def replay(self, capture: JobCapture, deadline_ns: int) -> JobCapture:
        """Recover from the original empty-list version; reject an incomplete replay."""
        try:
            self._verify_capture(capture)
            self._verify_target(deadline_ns)
            path = self._query(
                resourceVersion=capture.empty_list_resource_version, watch="true", timeoutSeconds="1",
            )
            with self._jobs.watch(path, deadline_ns) as watch:
                event = watch.read(deadline_ns)
                if event is None or event.get("type") != "ADDED":
                    raise UnverifiedJob("Job watch replay missed the original addition")
                job = event["object"]
                _version(job["metadata"].get("resourceVersion"))
                uid = self._job_uid(job)
                self._verify_job_inputs(job, uid)
                if capture.job_uid not in (None, uid):
                    raise UnverifiedJob("Job watch replay conflicted with the retained Job UID")
                while (event := watch.read(deadline_ns)) is not None:
                    if event.get("type") != "MODIFIED" or self._job_uid(event["object"]) != uid:
                        raise UnverifiedJob("Job watch replay contained a gap or conflicting Job")
                    _version(event["object"]["metadata"].get("resourceVersion"))
                    self._verify_job_inputs(event["object"], uid)
                _remaining(deadline_ns)
                return replace(capture, job_uid=uid)
        except (KeyError, AttributeError, TypeError):
            raise UnverifiedJob("Malformed Job replay evidence") from None

    def capture(
        self, peer: socket.socket, readiness_deadline_ns: int, deadline_ns: int,
        retain: Callable[[JobCapture], None],
        *, armed: Callable[[JobCapture], int | None] | None = None,
    ) -> JobCapture:
        """Answer the existing FD-7 handshake and retain the independent watch UID.

        Run concurrently with provider configure. The caller preflights the installed
        capabilities and starts configure with the other anonymous stream endpoint.
        The armed callback can tighten the launch deadline to the provider cutoff.
        """
        ready_ns = min(readiness_deadline_ns, deadline_ns)
        pending = None
        try:
            challenge = _challenge(peer, self.approved, ready_ns)
            self._verify_target(ready_ns)
            baseline = self._jobs.get(self._query(), ready_ns)
            if (
                baseline.get("apiVersion") != "batch/v1"
                or baseline.get("kind") != "JobList"
                or baseline.get("items") != []
            ):
                raise UnverifiedJob("Exact-name Job list did not establish an unused name")
            version = _version(baseline["metadata"]["resourceVersion"])
            path = self._query(
                resourceVersion=version, watch="true", sendInitialEvents="true",
                resourceVersionMatch="NotOlderThan", allowWatchBookmarks="true",
            )
            with self._jobs.watch(path, deadline_ns) as watch:
                bookmark = watch.read(ready_ns)
                if bookmark is None or bookmark.get("type") != "BOOKMARK":
                    raise UnverifiedJob("Exact-name Job watch lacks the empty initial bookmark")
                metadata = bookmark["object"]["metadata"]
                if metadata.get("annotations", {}).get(INITIAL_EVENTS_END) != "true":
                    raise UnverifiedJob("Exact-name Job watch lacks the empty initial bookmark")
                capture = JobCapture(
                    *self.approved.binding(), version, _version(metadata.get("resourceVersion")),
                    None,
                )
                acknowledgment = {
                    **challenge, "emptyListResourceVersion": version, "initialBookmark": bookmark,
                }
                record = json.dumps(acknowledgment, separators=(",", ":")).encode() + b"\n"
                if len(record) > 8192:
                    raise UnverifiedJob("Job watch acknowledgment exceeds its bounds")
                watch.check_live()
                retain(capture)
                watch.check_live()
                peer.settimeout(_remaining(ready_ns))
                peer.sendall(record)
                pending = capture
                if armed is not None:
                    cutoff = armed(capture)
                    if cutoff is not None:
                        deadline_ns = min(deadline_ns, cutoff)
                uid = self._added_job(watch, deadline_ns)
                _remaining(deadline_ns)
                capture = replace(capture, job_uid=uid)
                retain(capture)
                return capture
        except ReadUnavailable:
            _close_peer(peer)
            if pending is None:
                raise
            capture = self.replay(pending, deadline_ns)
            retain(capture)
            return capture
        except (KeyError, AttributeError, TypeError):
            _close_peer(peer)
            raise UnverifiedJob("Malformed Job launch readiness evidence") from None
        except BaseException:
            _close_peer(peer)
            raise

    def _controller_labels(self, uid: str) -> dict[str, str]:
        return {
            ATTEMPT_LABEL: self.approved.attempt_label,
            "batch.kubernetes.io/controller-uid": uid,
            "batch.kubernetes.io/job-name": self.approved.name,
            "controller-uid": uid,
            "job-name": self.approved.name,
        }

    def _live_job(self, uid: str, deadline_ns: int) -> dict:
        job = self._jobs.get(f"{self._jobs_path}/{self.approved.name}", deadline_ns)
        if self._job_uid(job) != uid:
            raise UnverifiedJob("Live Job UID differs from the original watch capture")
        self._verify_job_inputs(job, uid)
        return job

    def _verify_job_inputs(self, job: dict, uid: str) -> None:
        metadata = job["metadata"]
        spec = job["spec"]
        template = spec["template"]
        template_meta = dict(template["metadata"])
        if template_meta.get("creationTimestamp") is None:
            template_meta.pop("creationTimestamp", None)
        if (
            metadata["labels"] != {ATTEMPT_LABEL: self.approved.attempt_label}
            or any(metadata.get(key) for key in ("ownerReferences", "annotations", "generateName", "finalizers"))
            or {key: value for key, value in spec.items() if key != "template"} != {
                "parallelism": 1,
                "completions": 1,
                "backoffLimit": 0,
                "activeDeadlineSeconds": self.approved.deadline_seconds,
                "podReplacementPolicy": "Failed",
                "suspend": False,
                "manualSelector": False,
                "completionMode": "NonIndexed",
                "selector": {"matchLabels": {"batch.kubernetes.io/controller-uid": uid}},
            }
            or template_meta != {"labels": self._controller_labels(uid)}
            or _canonical_pod_spec(template["spec"]) != self._pod_spec
        ):
            raise UnverifiedJob("Job inputs differ from the approved operation")

    def _live_pod(self, uid: str, deadline_ns: int) -> dict:
        result = self._pods.get(f"/api/v1/namespaces/{self.approved.namespace}/pods", deadline_ns)
        if (
            result.get("apiVersion") != "v1"
            or result.get("kind") != "PodList"
            or result["metadata"].get("continue")
            or not isinstance(result["items"], list)
        ):
            raise UnverifiedJob("Pod list is incomplete")

        candidates = []
        for pod in result["items"]:
            metadata = pod["metadata"]
            owners = metadata.get("ownerReferences", [])
            labels = metadata.get("labels", {})
            if (
                any(owner.get("uid") == uid for owner in owners)
                or labels.get(ATTEMPT_LABEL) == self.approved.attempt_label
                or labels.get("batch.kubernetes.io/controller-uid") == uid
            ):
                candidates.append(pod)
        if len(candidates) != 1:
            raise UnverifiedJob("Expected a single original Job Pod")
        pod = candidates[0]
        metadata = pod["metadata"]
        owner, = metadata.get("ownerReferences", [])
        if (
            pod.get("apiVersion", "v1") != "v1" or pod.get("kind", "Pod") != "Pod"
            or metadata.get("namespace") != self.approved.namespace
            or metadata.get("deletionTimestamp")
            or (owner.get("apiVersion"), owner.get("kind"), owner.get("name"), owner.get("uid"))
                != ("batch/v1", "Job", self.approved.name, uid)
            or owner.get("controller") is not True
            or metadata.get("labels") != self._controller_labels(uid)
        ):
            raise UnverifiedJob("Pod ownership differs from the original Job")
        _validate(UUID, metadata.get("uid"))
        _validate(DNS_LABEL, metadata.get("name"))

        spec = _canonical_pod_spec(pod["spec"])
        if (
            spec.pop("nodeName") != f"{self.approved.cluster_name}-worker"
            or spec.pop("priority", 0) != 0
            or spec.pop("preemptionPolicy", "PreemptLowerPriority") != "PreemptLowerPriority"
            or not all(_default_toleration(value) for value in spec.pop("tolerations", []))
            or spec != self._pod_spec
        ):
            raise UnverifiedJob("Live Pod inputs differ from the approved operation")
        return pod

    def _execution(self, job: dict, pod: dict) -> ExecutionObservation:
        job_status, pod_status = job["status"], pod["status"]
        container, = pod_status["containerStatuses"]
        # CRI may report a tag in status.image. The Pod spec pins the exact
        # invocation and status.imageID provides the independent runtime identity.
        image_id = re.sub(r"^(?:containerd|docker-pullable)://", "", container["imageID"])
        if (
            container.get("name") != "rebuild-current"
            or image_id not in self._runtime_image_ids
            or type(container.get("restartCount")) is not int
            or container["restartCount"] != 0
            or container.get("lastState")
        ):
            raise UnverifiedJob("Running image or restart state differs from the reviewed container")
        terminals = [
            condition["type"]
            for condition in job_status.get("conditions", [])
            if condition.get("status") == "True" and condition.get("type") in {"Complete", "Failed"}
        ]
        state = container["state"]
        phase = pod_status.get("phase")
        job_uid, pod_uid = job["metadata"]["uid"], pod["metadata"]["uid"]
        succeeded, failed = job_status.get("succeeded", 0), job_status.get("failed", 0)
        if (
            not terminals and job_status.get("active") == 1 and phase == "Running"
            and (succeeded, failed) == (0, 0)
            and set(state) == {"running"} and state["running"].get("startedAt")
        ):
            return ExecutionObservation("running", job_uid, pod_uid)
        if (
            set(state) != {"terminated"}
            or job_status.get("active", 0) != 0
            or job_status.get("terminating", 0) != 0
            or any((job_status.get("uncountedTerminatedPods") or {}).values())
        ):
            raise UnverifiedJob("Job and Pod runtime observations are incomplete or inconsistent")

        terminated = state["terminated"]
        exit_code = terminated.get("exitCode")
        if type(exit_code) is not int or not terminated.get("startedAt") or not terminated.get("finishedAt"):
            raise UnverifiedJob("Terminal Pod does not establish a container exit")
        if terminals == ["Complete"] and (phase, succeeded, failed, exit_code) == ("Succeeded", 1, 0, 0):
            return ExecutionObservation("exited-zero", job_uid, pod_uid)
        if terminals == ["Failed"] and (phase, succeeded, failed) == ("Failed", 0, 1) and exit_code > 0:
            return ExecutionObservation("exited-nonzero", job_uid, pod_uid)
        raise UnverifiedJob("Job terminal condition conflicts with the original Pod exit")

    def observe(
        self, capture: JobCapture, deadline_ns: int, *, original_pod_uid: str | None = None,
    ) -> ExecutionObservation:
        """Read a target-bound Job and its sole Pod and classify runtime evidence."""
        try:
            _remaining(deadline_ns)
            self._verify_capture(capture)
            if capture.job_uid is None:
                raise UnverifiedJob("Original Job UID has not been captured")
            self._verify_target(deadline_ns)
            self._live_job(capture.job_uid, deadline_ns)
            pod = self._live_pod(capture.job_uid, deadline_ns)
            if original_pod_uid is not None and pod["metadata"]["uid"] != original_pod_uid:
                raise UnverifiedJob("Live Pod UID differs from the original verified Job Pod")
            current = self._live_job(capture.job_uid, deadline_ns)
            result = self._execution(current, pod)
            _remaining(deadline_ns)
            return result
        except TimeoutError:
            return ExecutionObservation("timeout")
        except OSError:
            return ExecutionObservation("unavailable")
        except (ValueError, KeyError, TypeError, AttributeError):
            return ExecutionObservation("unverified")


class _KubectlOutput:
    def __init__(self, process: BoundedChild, deadline_ns: int) -> None:
        self.process = process
        self.deadline_ns = deadline_ns
        self.fd = process.stdout
        self.pending = bytearray()

    def check_live(self) -> None:
        poller = select.poll()
        poller.register(self.fd, select.POLLERR | select.POLLHUP | select.POLLNVAL)
        if self.process.poll() is not None or poller.poll(0):
            raise ReadUnavailable("Kubernetes watch disconnected")

    def _chunk(self, limit: int, deadline_ns: int) -> bytes:
        try:
            return self.process.chunk(limit, min(deadline_ns, self.deadline_ns))
        except TimeoutError:
            raise
        except OSError:
            raise ReadUnavailable("Kubernetes read failed") from None

    def document(self, deadline_ns: int) -> bytes:
        limit = 2 * 1024 * 1024
        while len(self.pending) <= limit:
            chunk = self._chunk(limit + 1 - len(self.pending), deadline_ns)
            if not chunk:
                return bytes(self.pending)
            self.pending.extend(chunk)
        raise UnverifiedJob("Kubernetes read exceeded its response limit")

    def read(self, deadline_ns: int) -> dict | None:
        limit = 256 * 1024
        while len(self.pending) <= limit:
            newline = self.pending.find(b"\n")
            if newline >= 0:
                line = self.pending[:newline]
                del self.pending[:newline + 1]
                _remaining(min(deadline_ns, self.deadline_ns))
                return _parse_object(line)
            chunk = self._chunk(limit + 1 - len(self.pending), deadline_ns)
            if not chunk:
                if self.pending:
                    raise UnverifiedJob("Kubernetes watch ended mid-event")
                return None
            self.pending.extend(chunk)
        raise UnverifiedJob("Kubernetes watch exceeded its event limit")


class KubectlRead:
    """Bounded raw reads using one explicitly reviewed kubeconfig and context."""

    def __init__(
        self, binary: Path | str, kubeconfig: Path | str, context: str, *, kubeconfig_fd: int | None = None,
    ) -> None:
        self.binary = Path(binary)
        self.kubeconfig = Path(kubeconfig)
        if not self.binary.is_absolute() or not self.kubeconfig.is_absolute() or not context.strip():
            raise ValueError("Kubernetes reads require absolute paths and an explicit context")
        self.context = context
        self.kubeconfig_fd = kubeconfig_fd

    @contextmanager
    def _open(self, path: str, deadline_ns: int, *, capture_diagnostics=False) -> Iterator[_KubectlOutput]:
        if not path.startswith(("/api/", "/apis/")) or any(ord(char) < 33 for char in path):
            raise ValueError("Kubernetes reads require an absolute Kubernetes API path")
        timeout_ms = math.ceil(_remaining(deadline_ns) * 1000)
        command = [
            str(self.binary), "--kubeconfig", str(self.kubeconfig), "--context", self.context,
            f"--request-timeout={timeout_ms}ms", "get", "--raw", path,
        ]
        descriptors = () if self.kubeconfig_fd is None else ((self.kubeconfig_fd, 8),)
        try:
            with bounded_child(
                command, deadline_ns, descriptors=descriptors, capture_diagnostics=capture_diagnostics,
            ) as process:
                yield _KubectlOutput(process, deadline_ns)
        except TimeoutError:
            raise
        except OSError:
            raise ReadUnavailable("Could not complete Kubernetes read") from None

    def get(self, path: str, deadline_ns: int) -> dict:
        with self._open(path, deadline_ns) as output:
            return _parse_object(output.document(deadline_ns))

    def deployment_absent(self, namespace: str, name: str, deadline_ns: int) -> bool:
        _validate(DNS_LABEL, namespace)
        _validate(DNS_LABEL, name)
        path = f"/apis/apps/v1/namespaces/{namespace}/deployments/{name}"
        with self._open(path, deadline_ns, capture_diagnostics=True) as output:
            result = output.process.output(2 * 1024 * 1024, deadline_ns, check=False)
            status = output.process.wait(deadline_ns)
        if status == 0:
            return False
        not_found = f'Error from server (NotFound): deployments.apps "{name}" not found\n'.encode()
        if status == 1 and result == not_found:
            return True
        raise ReadUnavailable("Could not verify the named Deployment is absent")

    def text(self, path: str, deadline_ns: int) -> str:
        with self._open(path, deadline_ns) as output:
            try:
                return output.document(deadline_ns).decode("utf-8")
            except UnicodeError:
                raise UnverifiedJob("Kubernetes read did not return UTF-8") from None

    @contextmanager
    def watch(self, path: str, deadline_ns: int) -> Iterator[Watch]:
        with self._open(path, deadline_ns) as output:
            yield output
