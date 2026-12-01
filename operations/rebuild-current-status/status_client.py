"""Operations-managed FleetIQ rebuild-current status for the custody proof."""

import ctypes
import json
import os
import re
import selectors
import socket
import stat
import struct
import subprocess
import sys
import tempfile
import threading
import time
from datetime import UTC, datetime
from pathlib import Path

BINDING_KEYS = {"version", "target", "kubeSystemUid", "attemptDigest"}
PREPARATION_KEYS = BINDING_KEYS | {"preparation", "serviceAccount", "audience", "expiresAt", "job"}
JOB_KEYS = {"namespace", "name", "uid", "cutoff"}
MAX_LINE = 8192
MAX_JOB = 256 * 1024
LOCAL_RENAME_RESERVE = 0.5
REFRESH_REPLY_RESERVE = 0.2
SERVICE = "fleetiq-rebuild-current-status.service"
PEER = struct.Struct("iII")
HEX64 = re.compile(r"[a-f0-9]{64}")
INVOCATION = re.compile(r"[a-f0-9]{32}")
UID = re.compile(r"[A-Za-z0-9][A-Za-z0-9-]{0,127}")
NAME = re.compile(r"[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?")
TARGET = re.compile(r"[a-z0-9]+(?:-[a-z0-9]+)*/[a-z0-9]+(?:-[a-z0-9]+)*")
TOKEN = re.compile(r"[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+")
ATTEMPT_LABEL = "k8s-infrastructure.io/demo-attempt"
UTC_TIMESTAMP = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6})?Z")


class Refused(ValueError):
    """The reviewed identity or protocol could not be verified."""


def now():
    return datetime.now(UTC)


def utc(value):
    if not isinstance(value, str) or not UTC_TIMESTAMP.fullmatch(value):
        raise Refused("invalid time")
    return datetime.fromisoformat(value)


def timestamp():
    return now().isoformat().replace("+00:00", "Z")


def unique_keys(pairs):
    record = {}
    for key, value in pairs:
        if key in record:
            raise Refused("duplicate field")
        record[key] = value
    return record


def decode(raw):
    record = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_keys)
    if not isinstance(record, dict):
        raise Refused("invalid record")
    return record


def encode(record):
    return json.dumps(record, separators=(",", ":"), allow_nan=False).encode() + b"\n"


def remaining(deadline):
    seconds = deadline - time.monotonic()
    if seconds <= 0:
        raise TimeoutError()
    return seconds


def peer(connection):
    return PEER.unpack(connection.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, PEER.size))


def stream_request(connection, deadline):
    raw = bytearray()
    while len(raw) <= MAX_LINE:
        connection.settimeout(remaining(deadline))
        chunk = connection.recv(MAX_LINE + 1 - len(raw))
        if not chunk:
            break
        raw.extend(chunk)
        if b"\n" in chunk:
            if len(raw) <= MAX_LINE and raw.count(b"\n") == 1 and raw.endswith(b"\n"):
                return decode(raw[:-1])
            break
    raise Refused("invalid refresh request")


def message(connection, deadline):
    connection.settimeout(remaining(deadline))
    raw, controls, flags, _ = connection.recvmsg(MAX_LINE, socket.CMSG_SPACE(PEER.size))
    expect = (socket.SOL_SOCKET, socket.SCM_CREDENTIALS)
    if (
        flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC)
        or len(controls) != 1
        or controls[0][:2] != expect
        or len(controls[0][2]) != PEER.size
    ):
        raise Refused("kernel credentials unavailable")
    return decode(raw), PEER.unpack(controls[0][2])


def protected_read(path, owners, size):
    flags = os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW
    directory = os.open("/", flags)
    try:
        for component in path.parts[1:-1]:
            subdirectory = os.open(component, flags, dir_fd=directory)
            os.close(directory)
            directory = subdirectory
            info = os.fstat(directory)
            sticky_root = info.st_uid == 0 and info.st_mode & stat.S_ISVTX
            if info.st_uid not in owners or (info.st_mode & 0o022 and not sticky_root):
                raise Refused("unsafe evidence directory")
        descriptor = os.open(
            path.name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW, dir_fd=directory
        )
        with os.fdopen(descriptor, "rb") as stream:
            info = os.fstat(stream.fileno())
            if (
                not stat.S_ISREG(info.st_mode)
                or info.st_uid not in owners
                or info.st_mode & 0o027
                or info.st_nlink != 1
                or info.st_size > size
            ):
                raise Refused("unsafe evidence file")
            raw = stream.read(size + 1)
        if len(raw) > size:
            raise Refused("oversized evidence")
        return decode(raw)
    finally:
        os.close(directory)


def verdict(value, reason, observed=None):
    return {"verdict": value, "reason": reason, "observedAt": observed}


def retained_execution(record):
    if (
        isinstance(record, dict) and set(record) == {"verdict", "reason", "observedAt"}
        and record["verdict"] in ("exited-zero", "exited-nonzero") and record["reason"] == "job-terminal"
    ):
        try:
            if utc(record["observedAt"]) <= now():
                return record
        except ValueError:
            pass
    return None


def stage_receipt(path):
    # This subprocess receives only the credential-free receipt. The client
    # retains the authority to perform the final atomic rename.
    raw = sys.stdin.buffer.read(MAX_LINE + 1)
    if len(raw) > MAX_LINE:
        return 1
    with open(path, "wb") as stream:
        stream.write(raw)
        stream.flush()
        os.fsync(stream.fileno())
    return 0


class StatusClient:
    def __init__(self, config, invocation, receipt, *, cluster_uid, evidence_owner=0):
        self.config = config
        self.binding = {key: config[key] for key in BINDING_KEYS}
        self.preparation = {key: config[key] for key in PREPARATION_KEYS}
        self.preparation["job"] = {key: config["job"][key] for key in JOB_KEYS}
        self.invocation = invocation
        self.receipt = receipt
        self.cluster_uid = cluster_uid
        self.evidence_owner = evidence_owner
        self.issuer_peer = None
        self.credential = None
        self.credential_expires = None

    def close(self):
        self.credential = None
        self.credential_expires = None

    def _delivery_reply(self, request, credentials, deadline):
        pid, uid, _ = credentials
        if (
            pid <= 0 or uid != self.config["issuerUid"]
            or type(request.get("version")) is not int
            or any(request.get(key) != value for key, value in self.preparation.items())
            or now() >= utc(self.preparation["expiresAt"])
        ):
            raise Refused("issuer or preparation mismatch")
        verb = request.get("verb")
        reply = {**self.preparation, "invocation": self.invocation}
        if verb == "prepare":
            if (
                set(request) != PREPARATION_KEYS | {"verb"}
                or self.issuer_peer not in (None, credentials)
                or self.credential is not None
                or self.cluster_uid(deadline) != self.binding["kubeSystemUid"]
            ):
                raise Refused("preparation unavailable")
            self.issuer_peer = credentials
            return {**reply, "state": "prepared"}

        if credentials != self.issuer_peer or request.get("invocation") != self.invocation:
            raise Refused("issuer or invocation mismatch")
        if verb == "deliver":
            if set(request) != PREPARATION_KEYS | {
                "verb", "invocation", "credential", "credentialExpiresAt",
            } or self.credential is not None:
                raise Refused("delivery already attempted or invalid")
            credential = request["credential"]
            expiry = utc(request["credentialExpiresAt"])
            if (
                not isinstance(credential, str) or not TOKEN.fullmatch(credential)
                or not now() < expiry <= utc(self.preparation["expiresAt"])
                or self.cluster_uid(deadline) != self.binding["kubeSystemUid"]
            ):
                raise Refused("credential binding mismatch")
            self.credential_expires = expiry
            self.credential = credential
        elif verb != "confirm" or set(request) != PREPARATION_KEYS | {"verb", "invocation"}:
            raise Refused("invalid delivery request")
        if self.credential is None or now() >= self.credential_expires:
            raise Refused("credential unavailable")
        return {
            **reply, "state": "delivered",
            "credentialExpiresAt": self.credential_expires.isoformat().replace("+00:00", "Z"),
        }

    def delivery(self, connection):
        deadline = time.monotonic() + 3
        try:
            request, credentials = message(connection, deadline)
            if request.get("verb") == "deliver":
                raise Refused("delivery requires a verified connection")
            reply = self._delivery_reply(request, credentials, deadline)
            connection.settimeout(remaining(deadline))
            connection.sendall(encode(reply))
            if reply["state"] != "prepared":
                return
            # The issuer sends material only on the already authenticated
            # connection, after verifying the systemd PID and invocation.
            deadline = time.monotonic() + 16
            request, sender = message(connection, deadline)
            if sender != credentials or request.get("verb") != "deliver":
                raise Refused("delivery peer mismatch")
            acknowledgment = self._delivery_reply(request, sender, min(deadline, time.monotonic() + 3))
            connection.settimeout(remaining(deadline))
            connection.sendall(encode(acknowledgment))
        except (OSError, ValueError, KeyError, RecursionError, subprocess.SubprocessError):
            try:
                connection.settimeout(0.1)
                connection.sendall(encode({"version": 1, "state": "refused"}))
            except OSError:
                # A lost acknowledgment leaves the in-memory delivery
                # committed. Confirming it on a new socket needs no token.
                pass

    def _retained(self):
        try:
            record = protected_read(self.receipt, {0, os.geteuid()}, MAX_LINE)
            if set(record) == BINDING_KEYS | {"execution", "projection", "withdrawnAt"} and all(
                record[key] == value for key, value in self.binding.items()
            ):
                return record
        except (OSError, ValueError, RecursionError):
            pass
        return None

    def _execution(self, retained):
        job = self.config["job"]
        if retained and (previous := retained_execution(retained["execution"])) is not None:
            return previous
        try:
            record = protected_read(Path(job["evidence"]), {0, self.evidence_owner}, MAX_JOB)
            meta, status = record["metadata"], record["status"]
            if (
                record["apiVersion"] != "batch/v1" or record["kind"] != "Job"
                or any(meta[key] != job[key] for key in ("namespace", "name", "uid"))
                or meta["labels"][ATTEMPT_LABEL] != "demo-launch-" + self.binding["attemptDigest"][:24]
                or utc(meta["creationTimestamp"]) >= utc(job["cutoff"])
                or status.get("succeeded") != 1 or status.get("failed", 0) != 0
            ):
                raise Refused("job mismatch")
            terminal = [
                condition.get("type") for condition in status["conditions"]
                if condition.get("status") == "True" and condition.get("type") in ("Complete", "Failed")
            ]
            if terminal == ["Complete"]:
                return verdict("exited-zero", "job-terminal", timestamp())
        except OSError:
            return verdict("unresolved", "job-unavailable")
        except (ValueError, KeyError, TypeError, RecursionError):
            pass
        return verdict("unresolved", "job-unverified")

    def _publish(self, record, deadline):
        start_rename_by = deadline - LOCAL_RENAME_RESERVE
        temporary = None
        directory = None
        try:
            remaining(start_rename_by)
            directory = os.open(self.receipt.parent, os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW)
            descriptor, path = tempfile.mkstemp(prefix=".receipt-", dir=self.receipt.parent)
            temporary = Path(path).name
            with os.fdopen(descriptor, "wb") as stream:
                os.fchmod(stream.fileno(), 0o640)
            subprocess.run(
                [sys.executable, "-EsB", str(Path(__file__).resolve()), "--stage-receipt", path],
                input=encode(record), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                timeout=remaining(start_rename_by), check=True,
            )
            destination = self.receipt.name
            # The protected local directory is already open and all staging
            # I/O is complete. A late stage cannot reach the sole commit point.
            remaining(start_rename_by)
            os.replace(temporary, destination, src_dir_fd=directory, dst_dir_fd=directory)
            temporary = None
            return "recorded"
        except (OSError, subprocess.SubprocessError):
            return "write-failed"
        finally:
            if temporary is not None:
                try:
                    os.unlink(temporary, dir_fd=directory)
                except OSError:
                    pass
            if directory is not None:
                os.close(directory)

    def refresh(self, connection):
        try:
            started = time.monotonic()
            if peer(connection)[1] != self.config["operatorUid"]:
                raise Refused("operator mismatch")
            request = stream_request(connection, started + 1)
            budget = request.get("budgetMs")
            if (
                set(request) != BINDING_KEYS | {"budgetMs"}
                or type(request["version"]) is not int
                or any(request[key] != value for key, value in self.binding.items())
                or type(budget) is not int
                or not 1 <= budget <= 14000
            ):
                raise Refused("binding mismatch")
            deadline = started + budget / 1000
            if self.cluster_uid(min(deadline - REFRESH_REPLY_RESERVE - LOCAL_RENAME_RESERVE, started + 5)) != self.binding["kubeSystemUid"]:
                raise Refused("target mismatch")
            retained = self._retained()
            if retained and retained["withdrawnAt"] is not None:
                raise Refused("observation withdrawn")
            execution = self._execution(retained)
            expiry = self.credential_expires
            has_credential = self.credential is not None and expiry is not None and now() < expiry
            reason = "projection-unverified" if has_credential else "credential-unavailable"
            projection = verdict("unresolved", reason)
            evidence = {**self.binding, "execution": execution, "projection": projection}
            custody = self._publish({**evidence, "withdrawnAt": None}, deadline - REFRESH_REPLY_RESERVE)
            connection.settimeout(remaining(deadline))
            connection.sendall(encode({**evidence, "custody": custody}))
        except (OSError, ValueError, KeyError, RecursionError, subprocess.SubprocessError):
            try:
                connection.settimeout(0.1)
                connection.sendall(encode({"version": 1, "refusal": "binding-unverified"}))
            except OSError:
                pass


def matches(pattern, value):
    return isinstance(value, str) and pattern.fullmatch(value) is not None


def linux_uid(value):
    return type(value) is int and 0 < value < 2**32 - 1


def private_process():
    # Keep memory out of core dumps and deny /proc memory access by
    # non-administrators, including other processes under this service UID.
    if ctypes.CDLL(None, use_errno=True).prctl(4, 0, 0, 0, 0) != 0:
        raise OSError("could not disable process memory dumps")


def validate_job_binding(job, expires):
    if (
        not isinstance(job, dict) or set(job) != JOB_KEYS
        or not all(matches(NAME, job[key]) for key in ("namespace", "name"))
        or not matches(UID, job["uid"]) or not utc(job["cutoff"]) < utc(expires)
    ):
        raise Refused("invalid original Job binding")


def validate_config(config):
    if set(config) != PREPARATION_KEYS | {"operatorUid", "issuerUid"}:
        raise Refused("invalid client configuration")
    process_uids = (config["operatorUid"], config["issuerUid"], os.geteuid())
    job, account = config["job"], config["serviceAccount"]
    if (
        type(config["version"]) is not int or config["version"] != 1
        or not matches(TARGET, config["target"])
        or not matches(UID, config["kubeSystemUid"])
        or not matches(HEX64, config["attemptDigest"])
        or not matches(HEX64, config["preparation"])
        or not all(linux_uid(value) for value in process_uids) or len(set(process_uids)) != len(process_uids)
        or not isinstance(config["audience"], str) or not 1 <= len(config["audience"]) <= 255
        or not isinstance(account, dict) or set(account) != {"namespace", "name", "uid"}
        or not all(matches(NAME, account[key]) for key in ("namespace", "name"))
        or not matches(UID, account["uid"])
        or not isinstance(job, dict) or set(job) != JOB_KEYS | {"evidence"}
    ):
        raise Refused("invalid client binding")
    validate_job_binding({key: job[key] for key in JOB_KEYS}, config["expiresAt"])
    evidence = Path(job["evidence"])
    if evidence.anchor != "/" or str(evidence) != job["evidence"] or ".." in evidence.parts:
        raise Refused("invalid job evidence")


def kubectl_output(config, arguments, deadline, *, body=None):
    limit = remaining(deadline)
    response = subprocess.run(
        [
            "kubectl", "--kubeconfig", str(config),
            f"--request-timeout={max(1, int(limit))}s", *arguments,
        ],
        input=encode(body) if body is not None else None,
        stdin=None if body is not None else subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        check=True, timeout=limit,
    )
    if len(response.stdout) > MAX_JOB:
        raise Refused("unexpected Kubernetes response size")
    return response.stdout


def kubectl_json(config, arguments, deadline, *, body=None):
    return decode(kubectl_output(config, arguments, deadline, body=body))


def live_cluster_uid(kubeconfig, deadline):
    record = kubectl_json(kubeconfig, ["get", "namespace", "kube-system", "-o", "json"], deadline)
    if record.get("kind") != "Namespace" or record["metadata"]["name"] != "kube-system":
        raise Refused("invalid live target")
    return record["metadata"]["uid"]


def serve(status, issuer_socket, refresh_socket):
    with selectors.DefaultSelector() as selector:
        selector.register(issuer_socket, selectors.EVENT_READ, status.delivery)
        selector.register(refresh_socket, selectors.EVENT_READ, status.refresh)
        active = {issuer_socket: threading.Lock(), refresh_socket: threading.Lock()}

        def run_request(connection, handler, lock):
            with connection:
                try:
                    handler(connection)
                finally:
                    lock.release()

        while now() < (status.credential_expires or utc(status.preparation["expiresAt"])):
            for event, _ in selector.select(0.25):
                connection, _ = event.fileobj.accept()
                lock = active[event.fileobj]
                if lock.acquire(blocking=False):
                    threading.Thread(
                        target=run_request, args=(connection, event.data, lock), daemon=True,
                    ).start()
                else:
                    connection.close()


def main():
    if (
        sys.argv[1:] or os.environ.get("LISTEN_PID") != str(os.getpid())
        or os.environ.get("LISTEN_FDS") != "1" or os.environ.get("LISTEN_FDNAMES") != "issuer"
    ):
        raise Refused("issuer socket activation required")
    invocation = os.environ.get("INVOCATION_ID")
    if not matches(INVOCATION, invocation):
        raise Refused("missing systemd invocation")
    private_process()
    credentials = Path(os.environ["CREDENTIALS_DIRECTORY"])
    with (credentials / "client.json").open("rb") as stream:
        raw = stream.read(MAX_LINE + 1)
    if len(raw) > MAX_LINE:
        raise Refused("oversized reviewed configuration")
    config = decode(raw)
    validate_config(config)
    if now() >= utc(config["expiresAt"]):
        raise Refused("reviewed preparation expired")
    refresh_path = Path(os.environ["RUNTIME_DIRECTORY"]) / "refresh.sock"
    receipt = Path(os.environ["STATE_DIRECTORY"]) / "receipt.json"
    claim = receipt.parent / f'.claim-{config["attemptDigest"]}-{config["preparation"]}'
    with claim.open("x", encoding="ascii") as stream:
        stream.write(invocation + "\n")
    status = StatusClient(
        config, invocation, receipt,
        cluster_uid=lambda deadline: live_cluster_uid(credentials / "target.kubeconfig", deadline),
    )
    with socket.socket(fileno=3) as issuer_socket, socket.socket(socket.AF_UNIX) as refresh_socket:
        if (
            issuer_socket.family != socket.AF_UNIX or issuer_socket.type != socket.SOCK_SEQPACKET
            or issuer_socket.getsockopt(socket.SOL_SOCKET, socket.SO_PASSCRED) != 1
        ):
            raise Refused("invalid issuer listener")
        refresh_socket.bind(str(refresh_path))
        refresh_path.chmod(0o660)
        refresh_socket.listen(4)
        try:
            serve(status, issuer_socket, refresh_socket)
        finally:
            status.close()
            refresh_path.unlink(missing_ok=True)
    return 0


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--stage-receipt":
        sys.exit(stage_receipt(sys.argv[2]))
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, RecursionError, TypeError):
        print("FleetIQ status client could not start or continue under the reviewed binding.", file=sys.stderr)
        sys.exit(1)
