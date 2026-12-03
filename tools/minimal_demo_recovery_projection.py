"""Select an attempt's first eligible protected GET from its original reader."""

import json
import re
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from urllib.parse import quote


_LIMIT = 2 * 1024 * 1024
_DISPATCH = {"sequence", "dispatchTick", "bootId", "monotonicOffset"}
_COMPLETION = {"sequence", "completionTick", "status", "snapshot"}
_SNAPSHOT = {"generation", "revision", "processedCount", "pending", "winner"}
_WINNER = {
    "value", "eventAtMs", "messageId", "deviceAssetId", "endpointId",
    "signalId", "packageId", "packageVersion", "bindingId", "bindingRevision",
}
_UNSIGNED = re.compile(r"0|[1-9][0-9]{0,19}")
_SIGNED = re.compile(r"0|-?[1-9][0-9]{0,19}")
_SAFE_ID = re.compile(r"[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}")


@dataclass(frozen=True)
class ReaderClock:
    boot_id: str
    monotonic_offset: str

    @classmethod
    def host(cls):
        boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
        offsets = Path("/proc/self/timens_offsets").read_text().splitlines()
        rows = [line.split()[1:] for line in offsets if line.split()[:1] == ["monotonic"]]
        if len(rows) != 1 or len(rows[0]) != 2:
            raise ValueError("Missing host monotonic clock identity")
        seconds, nanos = map(int, rows[0])
        if not 0 <= nanos < 1_000_000_000:
            raise ValueError("Invalid host monotonic offset")
        return cls(boot, f"{seconds}:{nanos}")


@dataclass(frozen=True)
class ProjectionRead:
    state: str
    sequence: int | None = None
    dispatch_tick: int | None = None
    completion_tick: int | None = None
    snapshot: dict | None = None


@dataclass(frozen=True)
class ReaderBinding:
    namespace: str
    name: str
    uid: str
    service_account: str
    worker: str
    worker_uid: str
    cluster_uid: str


class ReaderEndpoint:
    def __init__(self, binding, reader, witness, *, clock=ReaderClock.host):
        self.binding = binding
        self.reader = reader
        self.witness = witness
        self.clock = clock
        self.path = (
            f"/api/v1/namespaces/{quote(binding.namespace, safe='')}"
            f"/pods/{quote(binding.name, safe='')}"
        )

    def _active(self, obj, name, uid):
        meta = obj.get("metadata", {})
        return meta.get("name") == name and meta.get("uid") == uid and not meta.get("deletionTimestamp")

    def _check_clock(self, deadline):
        binding = self.binding
        clock = self.clock()
        cluster = self.witness.get("/api/v1/namespaces/kube-system", deadline)
        worker = self.witness.get(f"/api/v1/nodes/{quote(binding.worker, safe='')}", deadline)
        if (
            not self._active(cluster, "kube-system", binding.cluster_uid)
            or cluster.get("status", {}).get("phase") != "Active"
            or not self._active(worker, binding.worker, binding.worker_uid)
            or worker.get("status", {}).get("nodeInfo", {}).get("bootID") != clock.boot_id
        ):
            raise ValueError("Registered target and reader clock could not be verified")
        return clock

    def _check_pod(self, deadline):
        binding = self.binding
        pod = self.reader.get(self.path, deadline)
        spec = pod.get("spec", {})
        if (
            not self._active(pod, binding.name, binding.uid)
            or pod.get("metadata", {}).get("namespace") != binding.namespace
            or spec.get("serviceAccountName") != binding.service_account
            or spec.get("nodeName") != binding.worker
            or spec.get("activeDeadlineSeconds") != 600
            or pod.get("status", {}).get("phase") != "Running"
        ):
            raise ValueError("Could not verify the original reader Pod")
        return pod

    def read(self, deadline):
        clock = self._check_clock(deadline)
        self._check_pod(deadline)
        logs = self.reader.text(f"{self.path}/log?container=reader", deadline)
        self._check_pod(deadline)
        if self._check_clock(deadline) != clock:
            raise ValueError("Reader clock identity changed during observation")
        return clock, logs

    def verify_lifetime(self, deadline, now, launch_window):
        self._check_clock(deadline)
        pod = self._check_pod(deadline)
        started = datetime.fromisoformat(pod.get("status", {}).get("startTime", ""))
        age = (now - started).total_seconds()
        # The provider gates the launch, then allows a 300-second Job, 60 seconds
        # for termination and two 15-second refreshes on the original reader.
        if not 0 <= age < 600 or 600 - age < launch_window + 300 + 60 + 30:
            raise ValueError("Reader lifetime cannot cover the approved attempt")


def _object(pairs):
    record = dict(pairs)
    if len(record) != len(pairs):
        raise ValueError("Duplicate reader field")
    return record


def _counter(value, pattern=_UNSIGNED):
    if not isinstance(value, str) or not pattern.fullmatch(value):
        raise ValueError("Invalid reader counter")
    number = int(value)
    if not -(2**63) <= number < 2**64:
        raise ValueError("Out-of-range reader counter")
    return number


def _snapshot(record):
    if (
        not isinstance(record, dict) or set(record) != _SNAPSHOT
        or type(record["pending"]) is not bool
    ):
        raise ValueError("Invalid projection snapshot")
    for field in ("generation", "revision", "processedCount"):
        _counter(record[field])
    winner = record["winner"]
    if winner is None:
        return
    if not isinstance(winner, dict) or set(winner) != _WINNER:
        raise ValueError("Invalid winner provenance")
    for field in ("value", "eventAtMs"):
        _counter(winner[field], _SIGNED)
    _counter(winner["bindingRevision"])
    for field in _WINNER - {"value", "eventAtMs", "bindingRevision"}:
        if not isinstance(winner[field], str) or not _SAFE_ID.fullmatch(winner[field]):
            raise ValueError("Invalid synthetic winner identity")


class ProjectionWindow:
    def __init__(self, clock, terminal_tick, deadline, before, expected):
        if type(terminal_tick) is not int or type(deadline) is not int or not 0 < terminal_tick < deadline:
            raise ValueError("Invalid post-terminal observation window")
        _snapshot(before)
        _snapshot(expected)
        if (
            _counter(expected["generation"]) != _counter(before["generation"]) + 1
            or _counter(expected["revision"]) != _counter(before["revision"]) + 1
            or expected["pending"] or expected["winner"] is None
        ):
            raise ValueError("Invalid expected rebuild effect")
        self.clock = clock
        self.terminal_tick = terminal_tick
        self.deadline = deadline
        self.before = before
        self.expected = expected
        self._previous = []

    def read(self, logs, *, observed_tick):
        """Consume a complete, exact-UID log read taken inside this window."""
        if observed_tick >= self.deadline:
            return ProjectionRead("timeout")
        try:
            return self._read(logs, observed_tick)
        except (ValueError, TypeError, RecursionError):
            return ProjectionRead("unverified")

    def _read(self, logs, observed_tick):
        if len(logs.encode("utf-8")) > _LIMIT:
            raise ValueError("Reader log exceeded its qualification bound")
        lines = logs.splitlines()
        if lines[:len(self._previous)] != self._previous:
            raise ValueError("Reader evidence was replaced or rotated")
        self._previous = lines
        baseline = False
        selection = None
        previous_tick = 0
        dispatched = 0
        for index, line in enumerate(lines):
            record = json.loads(line, object_pairs_hook=_object)
            sequence = index // 2 + 1
            if not isinstance(record, dict) or type(record.get("sequence")) is not int or record["sequence"] != sequence:
                raise ValueError("Reader evidence has a sequence gap")
            if index % 2 == 0:
                if (
                    set(record) != _DISPATCH
                    or record["bootId"] != self.clock.boot_id
                    or record["monotonicOffset"] != self.clock.monotonic_offset
                ):
                    raise ValueError("Reader clock identity differs")
                dispatched = _counter(record["dispatchTick"])
                stamp = dispatched
                if selection is None and dispatched > self.terminal_tick:
                    selection = ProjectionRead("waiting", sequence, dispatched)
            else:
                if set(record) != _COMPLETION:
                    raise ValueError("Invalid reader completion")
                stamp = _counter(record["completionTick"])
                status, snapshot = record["status"], record["snapshot"]
                if status is not None and (type(status) is not int or not 100 <= status <= 599):
                    raise ValueError("Invalid HTTP status evidence")
                if snapshot is not None:
                    if status != 200:
                        raise ValueError("Projection evidence requires HTTP success")
                    _snapshot(snapshot)
                if stamp <= self.terminal_tick and snapshot == self.before:
                    baseline = True
                if selection is not None and sequence == selection.sequence:
                    state = "unavailable"
                    if status in (401, 403):
                        state = "credential-unavailable"
                    elif snapshot is not None:
                        state = "verified" if snapshot == self.expected else "reply-mismatch"
                    selection = ProjectionRead(state, sequence, dispatched, stamp, snapshot)
            if not previous_tick < stamp <= observed_tick:
                raise ValueError("Reader observations are outside the verified clock interval")
            previous_tick = stamp
        if selection is not None and not baseline:
            raise ValueError("Original before-read is absent")
        return selection or ProjectionRead("waiting")
