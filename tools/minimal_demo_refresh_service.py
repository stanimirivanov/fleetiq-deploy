"""Operations side of the provider's registered read-only refresh protocol v1."""

from __future__ import annotations

import fcntl
import json
import os
import re
import secrets
import signal
import socket
import stat
import struct
import time
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from typing import Literal, ParamSpec, TypeVar

MAX_RECORD_BYTES = 8192
MAX_BUDGET_MS = 14_000
NS_PER_MS = 1_000_000
REQUEST_KEYS = {"version", "target", "kubeSystemUid", "attemptDigest", "budgetMs"}
REFUSAL = {"version": 1, "refusal": "binding-mismatch"}
TARGET = re.compile(r"[a-z0-9]+(?:-[a-z0-9]+)*/[a-z0-9]+(?:-[a-z0-9]+)*")
CLUSTER_UID = re.compile(r"[A-Za-z0-9][A-Za-z0-9-]{0,127}")
DIGEST = re.compile(r"[0-9a-f]{64}")
UTC = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6})?Z")

ExecutionState = Literal["running", "exited-zero", "exited-nonzero", "unverified", "unavailable", "timeout"]
ProjectionState = Literal[
    "verified", "credential-unavailable", "pending", "reply-mismatch", "timeout", "unavailable", "unverified"
]
EXECUTION = {
    "running": ("in-progress", "job-running"),
    "exited-zero": ("exited-zero", "job-terminal"),
    "exited-nonzero": ("exited-nonzero", "job-terminal"),
    "unverified": ("unresolved", "job-unverified"),
    "unavailable": ("unresolved", "job-unavailable"),
    "timeout": ("unresolved", "job-timeout"),
}
PROJECTION = {
    "verified": ("verified", "projection-verified"),
    "credential-unavailable": ("unresolved", "credential-unavailable"),
    "pending": ("unresolved", "projection-pending"),
    "reply-mismatch": ("unresolved", "projection-reply-mismatch"),
    "timeout": ("unresolved", "projection-timeout"),
    "unavailable": ("unresolved", "projection-unavailable"),
    "unverified": ("unresolved", "projection-unverified"),
}
JOB_UNVERIFIED = ("unresolved", "job-unverified")


@dataclass(frozen=True)
class RefreshBinding:
    target: str
    kube_system_uid: str
    attempt_digest: str
    operator_uid: int

    def __post_init__(self):
        if (
            not TARGET.fullmatch(self.target)
            or not CLUSTER_UID.fullmatch(self.kube_system_uid)
            or not DIGEST.fullmatch(self.attempt_digest)
            or type(self.operator_uid) is not int
            or not 0 < self.operator_uid < 2**32 - 1
        ):
            raise ValueError("Invalid reviewed refresh binding")

    def record(self) -> dict:
        return {
            "version": 1,
            "target": self.target,
            "kubeSystemUid": self.kube_system_uid,
            "attemptDigest": self.attempt_digest,
        }


@dataclass(frozen=True)
class ExecutionObservation:
    state: ExecutionState
    observed_at: str | None = None


@dataclass(frozen=True)
class ProjectionObservation:
    state: ProjectionState
    observed_at: str | None = None


def _utc(value: object) -> bool:
    if isinstance(value, str) and UTC.fullmatch(value):
        try:
            datetime.fromisoformat(value)
        except ValueError:
            return False
        return True
    return False


def _verdict(pair: tuple[str, str], observed_at: str | None = None) -> dict:
    verdict, reason = pair
    if not (_utc(observed_at) or (verdict == "unresolved" and observed_at is None)):
        raise ValueError("Invalid verdict observation time")
    return {"verdict": verdict, "reason": reason, "observedAt": observed_at}


def _valid_verdict(value: object, accepted: set[tuple[str, str]]) -> bool:
    if type(value) is not dict or value.keys() != {"verdict", "reason", "observedAt"}:
        return False
    verdict, reason, observed_at = value["verdict"], value["reason"], value["observedAt"]
    return (
        isinstance(verdict, str)
        and isinstance(reason, str)
        and (verdict, reason) in accepted
        and (_utc(observed_at) or (verdict == "unresolved" and observed_at is None))
    )


def _encode(record: dict) -> bytes:
    return json.dumps(record, separators=(",", ":"), ensure_ascii=True).encode() + b"\n"


def _unique_fields(pairs: list[tuple[str, object]]) -> dict:
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("Duplicate JSON field")
        result[key] = value
    return result


def _decode(data: bytes) -> dict:
    if len(data) > MAX_RECORD_BYTES:
        raise ValueError("Oversized refresh record")
    record = json.loads(data.decode("utf-8"), object_pairs_hook=_unique_fields)
    if type(record) is not dict or type(record.get("version")) is not int or record["version"] != 1:
        raise ValueError("Invalid refresh record")
    return record


def _remaining(deadline_ns: int) -> float:
    remaining_ns = deadline_ns - time.monotonic_ns()
    if remaining_ns <= 0:
        raise TimeoutError()
    return remaining_ns / 1_000_000_000


Parameters = ParamSpec("Parameters")
Result = TypeVar("Result")


class _CallExpired(BaseException):
    """Interrupt a blocking read without its normal error handling masking the timer."""


def _expire(_number, _frame):
    raise _CallExpired()


def _call_before(
    deadline_ns: int,
    call: Callable[Parameters, Result],
    /,
    *args: Parameters.args,
    **kwargs: Parameters.kwargs,
) -> Result:
    """Bound a synchronous adapter on the Operations service main thread."""
    if signal.getitimer(signal.ITIMER_REAL) != (0.0, 0.0):
        raise RuntimeError("Refresh service requires exclusive use of its deadline timer")
    previous = signal.signal(signal.SIGALRM, _expire)
    try:
        signal.setitimer(signal.ITIMER_REAL, _remaining(deadline_ns))
        result = call(*args, **kwargs)
        _remaining(deadline_ns)
        return result
    except _CallExpired:
        raise TimeoutError() from None
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, previous)


def _request(connection: socket.socket, deadline_ns: int) -> dict:
    data = bytearray()
    while len(data) < MAX_RECORD_BYTES:
        connection.settimeout(_remaining(deadline_ns))
        chunk = connection.recv(MAX_RECORD_BYTES - len(data))
        if not chunk:
            raise ConnectionAbortedError()
        data.extend(chunk)
        if b"\n" in chunk:
            if data.count(b"\n") != 1 or not data.endswith(b"\n"):
                raise ValueError("Expected one refresh record")
            return _decode(data[:-1])
    raise ValueError("Oversized refresh record")


@contextmanager
def _trusted_parent(path: Path) -> Iterator[int]:
    """Anchor file operations to real directories controlled by Operations."""
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    directory = os.open("/", flags)
    try:
        for component in path.parts[1:-1]:
            child = os.open(component, flags, dir_fd=directory)
            os.close(directory)
            directory = child
            info = os.fstat(directory)
            sticky = info.st_uid == 0 and info.st_mode & stat.S_ISVTX
            if info.st_uid not in {0, os.geteuid()} or (info.st_mode & 0o022 and not sticky):
                raise PermissionError("Untrusted receipt directory")
        yield directory
    finally:
        os.close(directory)


@dataclass(frozen=True)
class RefreshReceipt:
    binding: RefreshBinding
    path: Path
    gid: int | None = None

    def __post_init__(self):
        if self.path.anchor != "/" or len(self.path.parts) < 3 or ".." in self.path.parts:
            raise ValueError("Receipt requires an absolute Operations-owned path")

    def _read(self, directory: int) -> dict | None:
        try:
            descriptor = os.open(
                self.path.name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW, dir_fd=directory,
            )
        except FileNotFoundError:
            return None
        with os.fdopen(descriptor, "rb") as stream:
            info = os.fstat(stream.fileno())
            if (
                not stat.S_ISREG(info.st_mode)
                or info.st_uid not in {0, os.geteuid()}
                or info.st_mode & 0o7027
                or info.st_nlink != 1
                or info.st_size > MAX_RECORD_BYTES
            ):
                raise PermissionError("Untrusted refresh receipt")
            try:
                record = _decode(stream.read(MAX_RECORD_BYTES + 1))
            except (ValueError, RecursionError):
                raise PermissionError("Invalid refresh receipt") from None
        binding = self.binding.record()
        if (
            record.keys() != binding.keys() | {"execution", "projection", "withdrawnAt"}
            or any(record[key] != value for key, value in binding.items())
            or not _valid_verdict(record["execution"], set(EXECUTION.values()))
            or not _valid_verdict(record["projection"], set(PROJECTION.values()) | {JOB_UNVERIFIED})
            or (record["withdrawnAt"] is not None and not _utc(record["withdrawnAt"]))
        ):
            raise PermissionError("Mismatched refresh receipt")
        return record

    def read(self) -> dict | None:
        with _trusted_parent(self.path) as directory:
            return self._read(directory)

    @contextmanager
    def _locked_parent(self) -> Iterator[int]:
        with _trusted_parent(self.path) as directory:
            fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
            # Closing the directory descriptor releases the lock.
            yield directory

    def _replace(self, directory: int, record: dict) -> None:
        temporary = f".refresh-{secrets.token_hex(16)}"
        descriptor = os.open(
            temporary, os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_WRONLY,
            0o600, dir_fd=directory,
        )
        try:
            with os.fdopen(descriptor, "wb") as stream:
                stream.write(_encode(record))
                if self.gid is not None:
                    os.fchown(stream.fileno(), -1, self.gid)
                os.fchmod(stream.fileno(), 0o640)
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(temporary, self.path.name, src_dir_fd=directory, dst_dir_fd=directory)
            os.fsync(directory)
        finally:
            try:
                os.unlink(temporary, dir_fd=directory)
            except FileNotFoundError:
                pass

    def _record(self, execution: dict, projection: dict) -> dict | None:
        """Publish the new verdicts, or return a concurrently withdrawn receipt."""
        with self._locked_parent() as directory:
            previous = self._read(directory)
            if previous is not None and previous["withdrawnAt"] is not None:
                return previous
            if previous is not None and execution["verdict"] == "unresolved":
                execution = previous["execution"]
            self._replace(directory, {
                **self.binding.record(),
                "execution": execution,
                "projection": projection,
                "withdrawnAt": None,
            })
        return None

    def withdraw(self, withdrawn_at: str) -> None:
        """Record withdrawal already verified by the authorized Operations workflow."""
        if not _utc(withdrawn_at):
            raise ValueError("Invalid refresh withdrawal time")
        with self._locked_parent() as directory:
            previous = self._read(directory)
            if previous is not None and previous["withdrawnAt"] is not None:
                return
            record = previous if previous is not None else {
                **self.binding.record(),
                "execution": _verdict(EXECUTION["unverified"]),
                "projection": _verdict(JOB_UNVERIFIED),
            }
            self._replace(directory, {**record, "withdrawnAt": withdrawn_at})


@dataclass(frozen=True)
class RefreshService:
    binding: RefreshBinding
    receipt: RefreshReceipt
    current_uid: Callable[[int], str]
    observe_job: Callable[[int], ExecutionObservation]
    observe_projection: Callable[[int, int], ProjectionObservation]

    def __post_init__(self):
        if self.binding != self.receipt.binding:
            raise ValueError("Receipt belongs to another reviewed attempt")

    def serve_one(self, connection: socket.socket) -> None:
        """Serve one connected Unix peer on the main thread.

        The trusted caller owns the listener and closes the accepted connection.
        All observation adapters take an absolute time.monotonic_ns() deadline.
        The final projection also receives the verified terminal Job's tick.
        """
        started = time.monotonic_ns()
        deadline = started + MAX_BUDGET_MS * NS_PER_MS
        try:
            peer_format = struct.Struct("iII")
            credentials = connection.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, peer_format.size)
            _, peer_uid, _ = peer_format.unpack(credentials)
            if peer_uid != self.binding.operator_uid:
                reply = REFUSAL
            else:
                reply, deadline = self._observe(connection, started, deadline)
            connection.settimeout(_remaining(deadline))
            connection.sendall(_encode(reply))
        except (ConnectionAbortedError, OSError):
            # Incomplete requests and disconnected peers carry no verdict.
            return

    def _observe(self, connection: socket.socket, started: int, deadline: int) -> tuple[dict, int]:
        try:
            request = _request(connection, deadline)
        except (ValueError, RecursionError):
            return REFUSAL, deadline
        binding = self.binding.record()
        if request.keys() != REQUEST_KEYS or any(request[key] != value for key, value in binding.items()):
            return REFUSAL, deadline
        budget = request["budgetMs"]
        if type(budget) is not int or not 0 < budget <= MAX_BUDGET_MS:
            return REFUSAL, deadline
        deadline = started + budget * NS_PER_MS
        work_deadline = deadline - min(250 * NS_PER_MS, budget * NS_PER_MS // 5)
        try:
            live_uid = _call_before(work_deadline, self.current_uid, work_deadline)
        except (OSError, ValueError):
            return REFUSAL, deadline
        if live_uid != self.binding.kube_system_uid:
            return REFUSAL, deadline

        try:
            previous = _call_before(work_deadline, self.receipt.read)
        except OSError:
            previous = None
        if previous is not None and previous["withdrawnAt"] is not None:
            return REFUSAL, deadline

        try:
            observation = _call_before(work_deadline, self.observe_job, work_deadline)
            execution = _verdict(EXECUTION[observation.state], observation.observed_at)
        except TimeoutError:
            execution = _verdict(EXECUTION["timeout"])
        except OSError:
            execution = _verdict(EXECUTION["unavailable"])
        except (AttributeError, KeyError, TypeError, ValueError):
            execution = _verdict(EXECUTION["unverified"])
        if execution["verdict"] == "in-progress":
            projection = _verdict(PROJECTION["pending"])
        elif execution["verdict"] == "unresolved":
            projection = _verdict(JOB_UNVERIFIED)
        else:
            terminal_tick = time.monotonic_ns()
            try:
                final = _call_before(work_deadline, self.observe_projection, terminal_tick, work_deadline)
                projection = _verdict(PROJECTION[final.state], final.observed_at)
            except TimeoutError:
                projection = _verdict(PROJECTION["timeout"])
            except OSError:
                projection = _verdict(PROJECTION["unavailable"])
            except (AttributeError, KeyError, TypeError, ValueError):
                projection = _verdict(PROJECTION["unverified"])
        custody = "recorded"
        # Leave time to send a complete reply even if the private filesystem stalls.
        try:
            withdrawn = _call_before(
                deadline - min(50 * NS_PER_MS, budget * NS_PER_MS // 10),
                self.receipt._record, execution, projection,
            )
            if withdrawn is not None:
                execution, projection = withdrawn["execution"], withdrawn["projection"]
        except OSError:
            custody = "write-failed"
        return {**binding, "execution": execution, "projection": projection, "custody": custody}, deadline
