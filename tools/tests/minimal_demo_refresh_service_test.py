"""Contract fixtures using a real Linux Unix stream and temporary receipt."""

import fcntl
import json
import os
import socket
import stat
import tempfile
import time
import unittest
from pathlib import Path

from tools.minimal_demo_refresh_service import (
    ExecutionObservation,
    ProjectionObservation,
    RefreshBinding,
    RefreshReceipt,
    RefreshService,
)

NOW = "2026-12-03T17:00:00Z"


class RefreshServiceTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "receipt.json"
        self.binding = RefreshBinding("owner/demo", "live-uid", "a" * 64, os.getuid())
        self.receipt = RefreshReceipt(self.binding, self.path)
        self.request = {
            "version": 1,
            "target": "owner/demo",
            "kubeSystemUid": "live-uid",
            "attemptDigest": "a" * 64,
            "budgetMs": 1_000,
        }

    def refresh(self, *, request=None, receipt=None, binding=None,
                job=None, projection=None, current_uid=None):
        service = RefreshService(
            binding or self.binding,
            receipt or self.receipt,
            current_uid or (lambda deadline: "live-uid"),
            job or (lambda deadline: ExecutionObservation("running", NOW)),
            projection or (lambda tick, deadline: self.fail("projection reader called")),
        )
        server, client = socket.socketpair()
        with server, client:
            client.sendall(request if request is not None else self.encode(self.request))
            client.shutdown(socket.SHUT_WR)
            service.serve_one(server)
            server.shutdown(socket.SHUT_WR)
            with client.makefile("rb") as stream:
                line = stream.readline()
                self.assertEqual(stream.read(), b"")
                return json.loads(line) if line else None

    @staticmethod
    def encode(request):
        return json.dumps(request).encode() + b"\n"

    def test_running_job_records_running_execution_and_pending_projection(self):
        reply = self.refresh()
        self.assertEqual(reply, {
            "version": 1,
            "target": "owner/demo",
            "kubeSystemUid": "live-uid",
            "attemptDigest": "a" * 64,
            "execution": {
                "verdict": "in-progress",
                "reason": "job-running",
                "observedAt": NOW,
            },
            "projection": {
                "verdict": "unresolved",
                "reason": "projection-pending",
                "observedAt": None,
            },
            "custody": "recorded",
        })
        retained = reply.copy()
        del retained["custody"]
        self.assertEqual(json.loads(self.path.read_bytes()), {**retained, "withdrawnAt": None})
        self.assertEqual(stat.S_IMODE(self.path.stat().st_mode), 0o640)
        self.assertEqual(self.path.stat().st_nlink, 1)


    def test_terminal_execution_survives_projection_timeout(self):
        def slow_projection(terminal_tick, deadline):
            self.assertLessEqual(terminal_tick, time.monotonic_ns())
            self.assertLess(terminal_tick, deadline)
            time.sleep(0.9)
            return ProjectionObservation("verified", NOW)

        start = time.monotonic()
        reply = self.refresh(
            request=self.encode({**self.request, "budgetMs": 250}),
            job=lambda deadline: ExecutionObservation("exited-nonzero", NOW),
            projection=slow_projection,
        )
        self.assertLess(time.monotonic() - start, 0.6)
        self.assertEqual(reply["execution"], {
            "verdict": "exited-nonzero",
            "reason": "job-terminal",
            "observedAt": NOW,
        })
        self.assertEqual(reply["projection"], {
            "verdict": "unresolved",
            "reason": "projection-timeout",
            "observedAt": None,
        })
        self.assertEqual(reply["custody"], "recorded")


    def test_retained_execution_preserves_last_verified_and_withdrawal(self):
        self.refresh(
            job=lambda deadline: ExecutionObservation("exited-zero", NOW),
            projection=lambda tick, deadline: ProjectionObservation("verified", NOW),
        )
        unavailable = self.refresh(job=lambda deadline: ExecutionObservation("unavailable"))
        self.assertEqual(unavailable["execution"]["reason"], "job-unavailable")
        self.assertEqual(json.loads(self.path.read_bytes())["execution"], {
            "verdict": "exited-zero",
            "reason": "job-terminal",
            "observedAt": NOW,
        })
        withdrawn = "2026-12-03T17:15:00Z"
        self.receipt.withdraw(withdrawn)
        previous = self.path.read_bytes()
        reply = self.refresh(current_uid=lambda deadline: self.fail("live read after withdrawal"))
        self.assertEqual(reply, {"version": 1, "refusal": "binding-mismatch"})
        self.receipt.withdraw("2026-12-03T17:20:00Z")
        self.assertEqual(self.path.read_bytes(), previous)
        self.assertEqual(json.loads(previous)["withdrawnAt"], withdrawn)


    def test_refuses_unauthorized_peer_before_adapters_and_custody(self):
        other = RefreshBinding(
            self.binding.target, self.binding.kube_system_uid,
            self.binding.attempt_digest, self.binding.operator_uid + 1,
        )
        refused = self.refresh(
            binding=other,
            receipt=RefreshReceipt(other, self.path),
            current_uid=lambda deadline: self.fail("target checked for unauthorized peer"),
        )
        self.assertEqual(refused, {"version": 1, "refusal": "binding-mismatch"})
        self.assertFalse(self.path.exists())

    def test_refuses_closed_request_mismatches_and_stale_live_uid(self):
        for changed in (
            {"target": "other/demo"},
            {"kubeSystemUid": "foreign"},
            {"attemptDigest": "b" * 64},
            {"version": True},
            {"budgetMs": 14_001},
            {"budgetMs": True},
            {"action": "any"},
        ):
            with self.subTest(changed=changed):
                refused = self.refresh(
                    request=self.encode({**self.request, **changed}),
                    current_uid=lambda deadline: self.fail("target read for invalid request"),
                )
                self.assertEqual(refused, {"version": 1, "refusal": "binding-mismatch"})
        refused = self.refresh(
            current_uid=lambda deadline: "foreign",
            job=lambda deadline: self.fail("job observed under stale live UID"),
        )
        self.assertEqual(refused, {"version": 1, "refusal": "binding-mismatch"})
        self.assertFalse(self.path.exists())

    def test_bounds_stream_and_refuses_duplicate_or_extra_records(self):
        valid = self.encode(self.request)
        for data in (b" " * 8192, b'{"budgetMs":200,' + valid[1:], valid + b"{}\n"):
            with self.subTest(size=len(data)):
                reply = self.refresh(
                    request=data,
                    current_uid=lambda deadline: self.fail("target read for invalid stream"),
                )
                self.assertEqual(reply, {"version": 1, "refusal": "binding-mismatch"})
        interrupted = self.refresh(request=valid[:-1])
        self.assertIsNone(interrupted)
        self.assertFalse(self.path.exists())

    def test_write_failure_returns_both_live_verdicts_and_keeps_complete_receipt(self):
        self.refresh()
        old = self.path.read_bytes()
        directory = os.open(self.path.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
            reply = self.refresh(
                job=lambda deadline: ExecutionObservation("exited-zero", NOW),
                projection=lambda tick, deadline: ProjectionObservation("verified", NOW),
            )
        finally:
            os.close(directory)
        self.assertEqual(reply["execution"]["verdict"], "exited-zero")
        self.assertEqual(reply["projection"]["verdict"], "verified")
        self.assertEqual(reply["custody"], "write-failed")
        self.assertEqual(self.path.read_bytes(), old)

    def test_refuses_untrusted_or_invalid_receipt_before_live_reads(self):
        for kind in ("symlink", "invalid", "unreadable", "public", "directory"):
            with self.subTest(kind=kind):
                self.refresh()
                original = self.path.with_name(f"original-{kind}.json")
                self.path.replace(original)
                before = original.read_bytes()
                if kind == "symlink":
                    self.path.symlink_to(original)
                elif kind == "invalid":
                    self.path.write_bytes(b"invalid")
                    self.path.chmod(0o600)
                elif kind in ("unreadable", "public"):
                    self.path.write_bytes(before)
                    self.path.chmod(0o000 if kind == "unreadable" else 0o644)
                else:
                    self.path.mkdir()
                reply = self.refresh(current_uid=lambda deadline: self.fail("live read with untrusted receipt"))
                self.assertEqual(reply, {"version": 1, "refusal": "binding-mismatch"})
                self.assertEqual(original.read_bytes(), before)
                if kind == "directory":
                    self.path.rmdir()
                else:
                    self.path.unlink()


if __name__ == "__main__":
    unittest.main()
