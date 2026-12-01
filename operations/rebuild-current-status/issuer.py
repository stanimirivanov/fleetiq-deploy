"""Issuer and independent witness interfaces for the private custody proof.

Import these from the authorized Operations rehearsal process. There is no
operator command and none of these interfaces writes a credential to disk.
"""

import fcntl
import os
import socket
import stat
import subprocess
import tempfile
import time
from datetime import timedelta
from pathlib import Path

from status_client import (
    BINDING_KEYS,
    INVOCATION,
    MAX_JOB,
    MAX_LINE,
    NAME,
    PREPARATION_KEYS,
    SERVICE,
    TOKEN,
    UID,
    Refused,
    encode,
    kubectl_json,
    live_cluster_uid,
    matches,
    message,
    now,
    protected_read,
    remaining,
    timestamp,
    utc,
    verdict,
)

ISSUER_SOCKET = Path("/run/fleetiq-rebuild-current-issuer.sock")
RETIREMENT_CHECKS = {"clientStopped", "issuerDenied", "witnessRejectedBeforeExpiry"}


def systemd_recipient(deadline):
    result = subprocess.run(
        [
            "/usr/bin/systemctl", "--no-pager", "show",
            "--property=MainPID", "--property=InvocationID", SERVICE,
        ],
        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        timeout=remaining(deadline), check=True, text=True,
    )
    properties = dict(line.split("=", 1) for line in result.stdout.splitlines())
    pid, invocation = int(properties["MainPID"]), properties["InvocationID"]
    if pid <= 0 or not matches(INVOCATION, invocation):
        raise Refused("no receiving systemd invocation")
    return pid, invocation


def review_credential(kubeconfig, preparation, credential, audience):
    """Run under the independent witness's Kubernetes authority."""
    status = kubectl_json(
        kubeconfig, ["create", "--raw", "/apis/authentication.k8s.io/v1/tokenreviews", "-f", "-"],
        time.monotonic() + 5,
        body={
            "apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview",
            "spec": {"token": credential, "audiences": [audience]},
        },
    )
    if status.get("kind") != "TokenReview" or not isinstance(status.get("status"), dict):
        raise Refused("invalid witness response")
    review = status["status"]
    if review.get("authenticated", False) is False:
        return False
    account = preparation["serviceAccount"]
    user = review.get("user", {})
    if (
        review.get("authenticated") is not True or audience != preparation["audience"]
        or user.get("uid") != account["uid"]
        or user.get("username") != f'system:serviceaccount:{account["namespace"]}:{account["name"]}'
        or review.get("audiences") != [audience]
    ):
        raise Refused("witness authenticated an unexpected identity or audience")
    return True


class Issuer:
    def __init__(
        self, preparation, *, recipient_uid, kubeconfig, bound_secret, journal,
        socket_path=ISSUER_SOCKET, expiry_seconds=600,
    ):
        if (
            set(preparation) != PREPARATION_KEYS or type(preparation["version"]) is not int
            or preparation["version"] != 1 or expiry_seconds != 600
            or set(bound_secret) != {"name", "uid"}
            or not matches(NAME, bound_secret["name"]) or not matches(UID, bound_secret["uid"])
        ):
            raise Refused("invalid issuer preparation")
        self.preparation = preparation
        self.recipient_uid = recipient_uid
        self.kubeconfig = kubeconfig
        self.bound_secret = bound_secret
        self.journal = Path(journal)
        self.socket_path = socket_path
        self.expiry_seconds = expiry_seconds
        self.connection = None
        self.credential = None
        self.lock = None
        self.evidence = None

    def __enter__(self):
        parent = self.journal.parent.lstat()
        if not stat.S_ISDIR(parent.st_mode) or parent.st_uid != os.geteuid() or parent.st_mode & 0o077:
            raise Refused("issuer journal needs its own private directory")
        lock_path = self.journal.with_name(self.journal.name + ".lock")
        descriptor = os.open(lock_path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
        try:
            info = os.fstat(descriptor)
            if (
                not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or info.st_nlink != 1 or info.st_mode & 0o077
            ):
                raise Refused("invalid issuer journal lock")
            fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except (OSError, ValueError):
            os.close(descriptor)
            raise Refused("issuer journal is busy or untrusted") from None
        self.lock = descriptor
        return self

    def __exit__(self, _kind, _value, _traceback):
        self.close()

    def close(self):
        if self.connection is not None:
            self.connection.close()
            self.connection = None
        if self.lock is not None:
            os.close(self.lock)
            self.lock = None
        self.credential = None

    def _record(self, **updates):
        evidence = {**(self.evidence or {}), **updates}
        data = encode(evidence)
        if len(data) > MAX_JOB:
            raise Refused("issuer journal exceeds its custody bound")
        descriptor, temporary = tempfile.mkstemp(prefix=".issuer-", dir=self.journal.parent)
        try:
            with os.fdopen(descriptor, "wb") as stream:
                stream.write(data)
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(temporary, self.journal)
            directory = os.open(self.journal.parent, os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
        finally:
            Path(temporary).unlink(missing_ok=True)
        self.evidence = evidence

    def _connect(self, deadline):
        connection = socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET)
        try:
            connection.setsockopt(socket.SOL_SOCKET, socket.SO_PASSCRED, 1)
            connection.settimeout(remaining(deadline))
            connection.connect(str(self.socket_path))
            return connection
        except BaseException:
            connection.close()
            raise

    def _send(self, connection, request, deadline):
        raw = encode({**self.preparation, **request})
        if len(raw) > MAX_LINE:
            raise Refused("delivery message exceeds its custody bound")
        connection.settimeout(remaining(deadline))
        connection.sendall(raw)

    def _read(self, connection, state, deadline):
        reply, (pid, uid, _) = message(connection, deadline)
        invocation = reply.get("invocation")
        if (
            uid != self.recipient_uid or type(reply.get("version")) is not int
            or any(reply.get(key) != value for key, value in self.preparation.items())
            or reply.get("state") != state or not matches(INVOCATION, invocation)
            or (pid, invocation) != systemd_recipient(deadline)
        ):
            raise Refused("receiving systemd identity or preparation mismatch")
        return reply, {"pid": pid, "uid": uid, "invocation": invocation}

    def prepare(self):
        """Activate via the issuer socket and retain this precise connection."""
        if (
            self.lock is None or self.evidence is not None or self.connection is not None
            or utc(self.preparation["expiresAt"]) <= now()
        ):
            raise Refused("a locked, unused issuer is required")
        try:
            previous = protected_read(self.journal.absolute(), {0, os.geteuid()}, MAX_JOB)
        except FileNotFoundError:
            previous = None
        history = []
        if previous is not None:
            retirement = previous.get("retirement", {})
            if (
                any(previous.get(key) != self.preparation[key] for key in BINDING_KEYS)
                or previous.get("preparation") == self.preparation["preparation"]
                or any(retirement.get(check) is not True for check in RETIREMENT_CHECKS)
                or retirement.get("verified") is not True
            ):
                raise Refused("renewal requires verified retirement of the original preparation")
            history = [*previous.get("history", []), {
                key: value for key, value in previous.items() if key != "history"
            }]
        deadline = time.monotonic() + 6
        connection = self._connect(deadline)
        try:
            self._send(connection, {"verb": "prepare"}, deadline)
            reply, recipient = self._read(connection, "prepared", deadline)
            if set(reply) != PREPARATION_KEYS | {"state", "invocation"}:
                raise Refused("invalid receiving preparation")
            self._record(
                **self.preparation, boundSecret=self.bound_secret, recipient=recipient, history=history,
                issuer={"uid": os.geteuid(), "pid": os.getpid()},
                issuanceAttempts=0, deliveryAttempts=0, confirmed=False, preparedAt=timestamp(),
            )
            self.connection = connection
            return dict(recipient)
        except BaseException:
            connection.close()
            raise

    def resume(self):
        """Recover the original preparation's audit metadata without material."""
        if self.lock is None or self.evidence is not None or self.connection is not None:
            raise Refused("a locked, unused issuer is required")
        evidence = protected_read(self.journal.absolute(), {0, os.geteuid()}, MAX_JOB)
        if (
            any(evidence.get(key) != value for key, value in self.preparation.items())
            or evidence.get("boundSecret") != self.bound_secret
            or evidence.get("recipient", {}).get("uid") != self.recipient_uid
            or evidence.get("issuer", {}).get("uid") != os.geteuid()
        ):
            raise Refused("issuer journal differs from the original preparation")
        self.evidence = evidence

    def _verify_original_recipient(self, deadline):
        recipient = self.evidence["recipient"]
        if systemd_recipient(deadline) != (recipient["pid"], recipient["invocation"]):
            raise Refused("original systemd invocation is unavailable")

    def issue(self):
        """Issue exactly once and keep the result in memory for delivery and witness review."""
        if self.connection is None or self.evidence["issuanceAttempts"] != 0:
            raise Refused("a fresh verified preparation is required")
        deadline = time.monotonic() + 8
        self._verify_original_recipient(deadline)
        if live_cluster_uid(self.kubeconfig, deadline) != self.preparation["kubeSystemUid"]:
            raise Refused("issuer is connected to another Kubernetes target")
        account = self.preparation["serviceAccount"]
        record = kubectl_json(
            self.kubeconfig, ["get", "serviceaccount", account["name"], "-n", account["namespace"], "-o", "json"],
            deadline,
        )
        if (
            record.get("kind") != "ServiceAccount"
            or any(record["metadata"].get(key) != value for key, value in account.items())
            or record["metadata"].get("deletionTimestamp") is not None
        ):
            raise Refused("reviewed ServiceAccount does not match the live recipient")
        issued = now()
        if issued + timedelta(seconds=self.expiry_seconds) > utc(self.preparation["expiresAt"]):
            raise Refused("reviewed expiry cannot admit a full TokenRequest")
        self._record(issuanceAttempts=1, issuanceAttemptAt=timestamp())
        result = kubectl_json(
            self.kubeconfig,
            ["create", "--raw",
             f'/api/v1/namespaces/{account["namespace"]}/serviceaccounts/{account["name"]}/token', "-f", "-"],
            deadline,
            body={
                "apiVersion": "authentication.k8s.io/v1", "kind": "TokenRequest",
                "spec": {
                    "audiences": [self.preparation["audience"]],
                    "expirationSeconds": self.expiry_seconds,
                    "boundObjectRef": {"apiVersion": "v1", "kind": "Secret", **self.bound_secret},
                },
            },
        )["status"]
        credential, expires = result["token"], result["expirationTimestamp"]
        if (
            not matches(TOKEN, credential)
            or not now() < utc(expires) <= min(
                utc(self.preparation["expiresAt"]), issued + timedelta(seconds=self.expiry_seconds + 5),
            )
        ):
            raise Refused("issued credential differs from the reviewed expiry")
        self._record(credentialExpiresAt=expires)
        self.credential = credential
        return credential

    def _acknowledge(self, connection, deadline):
        reply, recipient = self._read(connection, "delivered", deadline)
        if (
            recipient != self.evidence["recipient"]
            or set(reply) != PREPARATION_KEYS | {"state", "invocation", "credentialExpiresAt"}
            or utc(reply["credentialExpiresAt"]) != utc(self.evidence["credentialExpiresAt"])
        ):
            raise Refused("delivery acknowledgment differs from the original invocation")
        self._record(confirmed=True, confirmedAt=timestamp())
        return True

    def deliver(self, *, lose_ack=False):
        if self.connection is None or self.credential is None or self.evidence["deliveryAttempts"] != 0:
            raise Refused("a single delivery requires an issued credential and original connection")
        deadline = time.monotonic() + 5
        try:
            self._verify_original_recipient(deadline)
            self._record(deliveryAttempts=1, deliveryAttemptAt=timestamp())
            self._send(
                self.connection,
                {
                    "verb": "deliver", "invocation": self.evidence["recipient"]["invocation"],
                    "credential": self.credential, "credentialExpiresAt": self.evidence["credentialExpiresAt"],
                },
                deadline,
            )
            if not lose_ack:
                return self._acknowledge(self.connection, deadline)
            return None
        except (OSError, ValueError, subprocess.SubprocessError):
            return False
        finally:
            self.connection.close()
            self.connection = None

    def confirm(self):
        """Recover metadata from the original invocation without another delivery."""
        if self.evidence is None or self.evidence["deliveryAttempts"] != 1 or self.lock is None:
            raise Refused("confirmation requires the original recorded delivery")
        if self.evidence["confirmed"]:
            return True
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            try:
                self._verify_original_recipient(deadline)
                with self._connect(deadline) as connection:
                    self._send(
                        connection, {"verb": "confirm", "invocation": self.evidence["recipient"]["invocation"]},
                        deadline,
                    )
                    return self._acknowledge(connection, deadline)
            except (OSError, ValueError, subprocess.SubprocessError):
                time.sleep(0.1)
        self._record(confirmed=False, confirmationUnavailableAt=timestamp())
        return False

    def retire(
        self, *, stop, withdraw, delete_bound_secret, verify_stopped, verify_denied, verify_rejected,
    ):
        """Run independent revocations and hold renewal until all checks pass."""
        if self.evidence is None or self.lock is None:
            raise Refused("retirement requires the original issuer journal")

        def attempt(action, *, check=False):
            try:
                result = action()
                return result is True if check else True
            except Exception:
                # The Operations action owns its diagnostic logs. The
                # credential audit records only whether this step worked.
                return False

        actions = {
            "stopCompleted": attempt(stop),
            "withdrawCompleted": attempt(withdraw),
            "boundSecretDeletionCompleted": attempt(delete_bound_secret),
        }
        client_stopped = attempt(verify_stopped, check=True)
        issuer_denied = attempt(verify_denied, check=True)
        rejected = self.evidence.get("retirement", {}).get("witnessRejectedAt")
        expires = self.evidence.get("credentialExpiresAt")
        if rejected is None and expires is not None and now() < utc(expires):
            if attempt(verify_rejected, check=True) and now() < utc(expires):
                rejected = timestamp()
        retirement = {
            **{key: self.preparation[key] for key in BINDING_KEYS},
            **actions, "clientStopped": client_stopped, "issuerDenied": issuer_denied,
            "witnessRejectedAt": rejected, "witnessRejectedBeforeExpiry": rejected is not None,
            "verified": client_stopped and issuer_denied and rejected is not None,
        }
        self._record(retirement=retirement)
        if retirement["verified"]:
            self.credential = None
        return retirement


def publish_withdrawal(receipt, binding, *, service_uid, operator_gid, retirement):
    """Operations publishes withdrawal after the reviewed checks have passed."""
    receipt = Path(receipt)
    if (
        set(binding) != BINDING_KEYS or retirement.get("verified") is not True
        or any(retirement.get(check) is not True for check in RETIREMENT_CHECKS)
        or any(retirement.get(key) != value for key, value in binding.items())
        or not receipt.is_absolute()
    ):
        raise Refused("receipt withdrawal requires verified retirement of this attempt")
    try:
        prior = protected_read(receipt, {0, service_uid}, MAX_LINE)
    except FileNotFoundError:
        prior = None
    execution = verdict("unresolved", "job-unavailable")
    if prior is not None:
        if (
            set(prior) != BINDING_KEYS | {"execution", "projection", "withdrawnAt"}
            or any(prior.get(key) != value for key, value in binding.items())
        ):
            raise Refused("retained receipt is for another attempt")
        last = prior["execution"]
        if (
            isinstance(last, dict) and set(last) == {"verdict", "reason", "observedAt"}
            and last["verdict"] in ("exited-zero", "exited-nonzero")
            and last["reason"] == "job-terminal" and utc(last["observedAt"]) <= now()
        ):
            execution = last
        if prior["withdrawnAt"] is not None:
            utc(prior["withdrawnAt"])
            return prior["withdrawnAt"]
    withdrawn = timestamp()
    record = {
        **binding, "execution": execution, "projection": verdict("unresolved", "credential-unavailable"),
        "withdrawnAt": withdrawn,
    }
    descriptor, temporary = tempfile.mkstemp(prefix=".withdrawal-", dir=receipt.parent)
    try:
        with os.fdopen(descriptor, "wb") as stream:
            os.fchown(stream.fileno(), -1, operator_gid)
            os.fchmod(stream.fileno(), 0o640)
            stream.write(encode(record))
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, receipt)
    finally:
        Path(temporary).unlink(missing_ok=True)
    return withdrawn
