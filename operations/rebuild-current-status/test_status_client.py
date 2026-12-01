"""Exercise the status interface with real Linux Unix sockets."""

import json
import os
import socket
import subprocess
import tempfile
import time
import threading
import unittest
from contextlib import contextmanager
from pathlib import Path
from unittest.mock import patch

from status_client import StatusClient


BINDING = {
    "version": 1,
    "target": "ops/custody",
    "kubeSystemUid": "proof-cluster",
    "attemptDigest": "a" * 64,
}
JOB_BINDING = {
    "namespace": "proof",
    "name": "rebuild-current",
    "uid": "proof-job",
    "cutoff": "2026-12-01T09:02:00Z",
}
PREPARATION = {
    **BINDING,
    "preparation": "b" * 64,
    "serviceAccount": {"namespace": "proof", "name": "status", "uid": "status-sa-uid"},
    "audience": "fleetiq-custody-proof",
    "expiresAt": "2099-12-01T10:00:00Z",
    "job": JOB_BINDING,
}
NATIVE_JOB = {
    "apiVersion": "batch/v1",
    "kind": "Job",
    "metadata": {
        "name": "rebuild-current",
        "namespace": "proof",
        "uid": "proof-job",
        "labels": {"k8s-infrastructure.io/demo-attempt": "demo-launch-" + "a" * 24},
        "creationTimestamp": "2026-12-01T09:00:10Z",
    },
    "status": {"succeeded": 1, "conditions": [{"type": "Complete", "status": "True"}]},
}

class StatusClientTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)
        self.receipt = self.directory / "receipt.json"
        evidence = self.directory / "job.json"
        evidence.write_text(json.dumps(NATIVE_JOB))
        evidence.chmod(0o640)
        self.config = {
            **PREPARATION,
            "operatorUid": os.getuid(),
            "issuerUid": os.getuid(),
            "job": {**JOB_BINDING, "evidence": str(evidence)},
        }
        self.status = StatusClient(
            self.config, "c" * 32, self.receipt,
            cluster_uid=lambda _deadline: "proof-cluster", evidence_owner=os.getuid(),
        )
        self.addCleanup(self.status.close)

    def refresh(self, **overrides):
        with socket.socket(socket.AF_UNIX) as listener:
            path = str(self.directory / "refresh.sock")
            listener.bind(path)
            listener.listen()
            with socket.socket(socket.AF_UNIX) as operator:
                operator.settimeout(4)
                operator.connect(path)
                connection, _ = listener.accept()
                with connection:
                    worker = threading.Thread(target=self.status.refresh, args=(connection,))
                    worker.start()
                    operator.sendall(json.dumps({
                        **BINDING, "budgetMs": 3000, **overrides,
                    }).encode() + b"\n")
                    try:
                        with operator.makefile("rb") as stream:
                            return json.loads(stream.readline())
                    finally:
                        worker.join(4)
                        os.unlink(path)

    @contextmanager
    def issuer_connection(self):
        issuer, connection = socket.socketpair(socket.AF_UNIX, socket.SOCK_SEQPACKET)
        with issuer, connection:
            issuer.settimeout(4)
            connection.setsockopt(socket.SOL_SOCKET, socket.SO_PASSCRED, 1)
            worker = threading.Thread(target=self.status.delivery, args=(connection,))
            worker.start()
            try:
                yield issuer
            finally:
                issuer.close()
                worker.join(4)

    def send(self, issuer, record, *, lose_ack=False):
        issuer.send(json.dumps(record).encode())
        if lose_ack:
            return None
        return json.loads(issuer.recv(8192))

    def delivery(self, record):
        with self.issuer_connection() as issuer:
            return self.send(issuer, record)

    def test_confirmation_recovers_lost_ack_without_credential_redelivery(self):
        invocation = "c" * 32
        delivery = {
            **PREPARATION, "verb": "deliver", "invocation": invocation,
            "credentialExpiresAt": "2099-12-01T09:59:00Z",
            "credential": "fixture.Aw.FA",
        }
        prepare = {**PREPARATION, "verb": "prepare"}
        expected = {**PREPARATION, "invocation": invocation, "state": "prepared"}
        self.assertEqual(self.delivery(delivery)["state"], "refused")
        with self.issuer_connection() as issuer:
            self.assertEqual(self.send(issuer, prepare), expected)
            self.assertEqual(
                self.send(issuer, {**delivery, "invocation": "d" * 32})["state"], "refused",
            )
        with self.issuer_connection() as issuer:
            self.assertEqual(self.send(issuer, prepare), expected)
            self.send(issuer, delivery, lose_ack=True)

        for wrong_job in ({**JOB_BINDING, "uid": "replacement"}, {**JOB_BINDING, "cutoff": "2099-12-01T09:00:00Z"}):
            target = {**PREPARATION, "job": wrong_job}
            self.assertEqual(self.delivery({**target, "verb": "confirm", "invocation": invocation})["state"], "refused")
        self.assertEqual(self.delivery({**PREPARATION, "verb": "prepare"})["state"], "refused")
        self.assertEqual(self.delivery({**prepare, "job": {**JOB_BINDING, "uid": "other"}})["state"], "refused")
        confirmation = self.delivery({**PREPARATION, "verb": "confirm", "invocation": invocation})
        self.assertEqual(confirmation, {
            **PREPARATION, "invocation": invocation,
            "state": "delivered", "credentialExpiresAt": "2099-12-01T09:59:00Z",
        })
        self.assertEqual(self.delivery(delivery)["state"], "refused")
        reply = self.refresh()
        self.assertEqual(reply["projection"]["reason"], "projection-unverified")
        self.assertNotIn("fixture.Aw.FA", self.receipt.read_text())

    def test_mismatched_refresh_never_publishes(self):
        self.assertEqual(self.refresh(attemptDigest="e" * 64), {
            "version": 1, "refusal": "binding-unverified",
        })
        self.assertFalse(self.receipt.exists())

    def test_timed_out_receipt_staging_preserves_last_complete_receipt(self):
        initial = self.refresh()
        previous = self.receipt.read_bytes()
        staging = self.directory / "delayed-stage"
        staging.write_text("#!/usr/bin/python3\nimport time\ntime.sleep(3)\n")
        staging.chmod(0o700)

        started = time.monotonic()
        with patch("status_client.sys.executable", str(staging)):
            reply = self.refresh(budgetMs=1100)

        self.assertLess(time.monotonic() - started, 1.3)
        self.assertEqual(reply["execution"], initial["execution"])
        self.assertEqual(reply["custody"], "write-failed")
        self.assertEqual(self.receipt.read_bytes(), previous)
        self.assertEqual(list(self.directory.glob(".receipt-*")), [])

    def test_late_completed_staging_cannot_replace_the_previous_receipt(self):
        evidence = Path(self.config["job"]["evidence"])
        unavailable = evidence.with_suffix(".offline")
        evidence.rename(unavailable)
        self.assertEqual(self.refresh()["execution"]["verdict"], "unresolved")
        previous = self.receipt.read_bytes()
        unavailable.rename(evidence)
        offset = 0
        run = subprocess.run

        def complete_stage(*args, **kwargs):
            nonlocal offset
            result = run(*args, **kwargs)
            offset = 1.2
            return result

        with (
            patch("status_client.time", wraps=time) as clock,
            patch("status_client.subprocess.run", side_effect=complete_stage),
        ):
            clock.monotonic.side_effect = lambda: time.monotonic() + offset
            reply = self.refresh(budgetMs=1800)

        self.assertEqual(reply["execution"]["verdict"], "exited-zero")
        self.assertEqual(reply["custody"], "write-failed")
        self.assertEqual(self.receipt.read_bytes(), previous)
        self.assertEqual(list(self.directory.glob(".receipt-*")), [])

    def test_refresh_records_original_job_with_projection_unresolved(self):
        reply = self.refresh()

        self.assertEqual(reply["execution"]["verdict"], "exited-zero")
        self.assertEqual(reply["execution"]["reason"], "job-terminal")
        self.assertTrue(reply["execution"]["observedAt"].endswith("Z"))
        self.assertEqual(reply["projection"]["verdict"], "unresolved")
        self.assertEqual(reply["projection"]["reason"], "credential-unavailable")
        self.assertEqual(reply["custody"], "recorded")
        self.assertEqual(json.loads(self.receipt.read_text()), {
            **BINDING,
            "execution": reply["execution"],
            "projection": reply["projection"],
            "withdrawnAt": None,
        })


if __name__ == "__main__":
    unittest.main()
