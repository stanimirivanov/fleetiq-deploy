"""Verify issuer side effects at the Unix socket and Kubernetes boundaries."""

import copy
import os
import socket
import tempfile
import threading
import unittest
from datetime import UTC, datetime, timedelta
from pathlib import Path
from unittest.mock import patch

from issuer import Issuer, Refused, review_credential, review_revocation
from status_client import StatusClient
from test_status_client import PREPARATION


class IssuerTests(unittest.TestCase):
    def test_witness_checks_cluster_identity_before_submitting_credential(self):
        def api(_kubeconfig, arguments, _deadline, *, body=None):
            self.assertEqual(arguments, ["get", "namespace", "kube-system", "-o", "json"])
            self.assertIsNone(body)
            return {"kind": "Namespace", "metadata": {"name": "kube-system", "uid": "another-cluster"}}

        with patch("status_client.kubectl_json", side_effect=api), patch("issuer.kubectl_json") as create:
            with self.assertRaises(Refused):
                review_credential("witness-auth", PREPARATION, "fixture.Aw.FA", PREPARATION["audience"])
            create.assert_not_called()

    def test_same_uid_cannot_substitute_the_reviewed_systemd_recipient(self):
        with tempfile.TemporaryDirectory() as directory:
            # A local socket sender can share the UID and echo the invocation,
            # but its kernel-reported PID still differs from systemd's MainPID.
            sender, receiver = socket.socketpair(socket.AF_UNIX, socket.SOCK_SEQPACKET)
            with sender, receiver:
                for connection in (sender, receiver):
                    connection.setsockopt(socket.SOL_SOCKET, socket.SO_PASSCRED, 1)
                journal = Path(directory) / "issuer.json"
                status = StatusClient(
                    {**PREPARATION, "issuerUid": os.getuid()}, "c" * 32,
                    Path(directory) / "unused.json",
                    cluster_uid=lambda _deadline: PREPARATION["kubeSystemUid"],
                )
                self.addCleanup(status.close)
                worker = threading.Thread(target=status.delivery, args=(receiver,))
                worker.start()
                try:
                    with (
                        Issuer(
                            PREPARATION, recipient_uid=os.getuid(), kubeconfig="issuer-auth",
                            bound_secret={"name": "binding", "uid": "secret-uid"},
                            journal=journal,
                        ) as issuer,
                        patch.object(Issuer, "_connect", return_value=sender),
                        patch("issuer.systemd_recipient", return_value=(os.getpid() + 1, "c" * 32)),
                        patch("issuer.kubectl_json") as kubernetes,
                    ):
                        with self.assertRaisesRegex(Refused, "systemd identity"):
                            issuer.prepare()
                        kubernetes.assert_not_called()
                    self.assertFalse(journal.exists())
                finally:
                    sender.close()
                    worker.join(4)
                self.assertFalse(worker.is_alive())

    def test_one_token_request_and_delivery_then_independent_retirement(self):
        with tempfile.TemporaryDirectory() as directory:
            self.exercise(Path(directory))

    def exercise(self, directory):
        preparation = copy.deepcopy(PREPARATION)
        expires = (datetime.now(UTC) + timedelta(seconds=610)).isoformat().replace("+00:00", "Z")
        preparation["expiresAt"] = expires
        socket_path = directory / "issuer.sock"
        journal = directory / "issuer.json"
        status = StatusClient(
            {**preparation, "issuerUid": os.getuid()}, "c" * 32, directory / "unused.json",
            cluster_uid=lambda _deadline: "proof-cluster",
        )
        self.addCleanup(status.close)

        request_log = []
        review_log = []
        synthetic = "fixture.Aw.FA"
        secret = {"name": "binding", "uid": "secret-uid"}
        kubernetes_grant = True
        bound_secret_present = True
        rejection = {
            "error": "[invalid bearer token, service account token has been invalidated]", "user": {},
        }

        def api(kubeconfig, arguments, _deadline, *, body=None):
            if arguments == ["get", "namespace", "kube-system", "-o", "json"]:
                return {"kind": "Namespace", "metadata": {"name": "kube-system", "uid": "proof-cluster"}}
            if kubeconfig == "issuer-auth" and arguments[:2] == ["get", "serviceaccount"]:
                return {"kind": "ServiceAccount", "metadata": {**preparation["serviceAccount"]}}
            if kubeconfig == "issuer-auth" and arguments[:2] == ["create", "--raw"]:
                self.assertTrue(kubernetes_grant)
                request_log.append((arguments, body))
                actual = (datetime.now(UTC) + timedelta(seconds=600)).isoformat().replace("+00:00", "Z")
                return {"status": {"token": synthetic, "expirationTimestamp": actual}}
            if kubeconfig == "witness-auth" and arguments[:2] == ["create", "--raw"]:
                review_log.append(body["spec"]["audiences"])
                accepted = (
                    bound_secret_present and body["spec"]["audiences"] == [preparation["audience"]]
                    and body["spec"]["token"] == synthetic
                )
                if not bound_secret_present:
                    status = rejection
                elif accepted:
                    status = {
                        "authenticated": True,
                        "user": {"username": "system:serviceaccount:proof:status", "uid": "status-sa-uid"},
                        "audiences": ["fleetiq-custody-proof"],
                    }
                else:
                    status = {
                        "user": {},
                        "error": '[invalid bearer token, token audiences ["fleetiq-custody-proof"] '
                        'is invalid for the target audiences ["other-audience"]]',
                    }
                return {
                    "apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "spec": body["spec"],
                    "status": status,
                }
            self.fail(f"unexpected API command {arguments}")

        def secret_lookup(kubeconfig, arguments, _deadline):
            self.assertEqual(kubeconfig, "witness-auth")
            self.assertEqual(arguments[:5], ["get", "secret", "binding", "-n", "proof"])
            self.assertIn("--ignore-not-found", arguments)
            return b"Secret/proof/binding/secret-uid" if bound_secret_present else b""

        with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_PASSCRED, 1)
            listener.bind(str(socket_path))
            listener.listen()
            listener.settimeout(4)

            def requests():
                for _ in range(2):
                    with listener.accept()[0] as connection:
                        status.delivery(connection)

            worker = threading.Thread(target=requests, daemon=True)
            worker.start()
            params = {
                "recipient_uid": os.getuid(), "kubeconfig": "issuer-auth",
                "bound_secret": secret, "journal": journal, "socket_path": socket_path,
            }
            with (
                patch("issuer.systemd_recipient", return_value=(os.getpid(), "c" * 32)),
                patch("issuer.kubectl_json", side_effect=api),
                patch("issuer.kubectl_output", side_effect=secret_lookup),
                patch("issuer.live_cluster_uid", return_value="proof-cluster"),
                Issuer(preparation, **params) as issuer,
            ):
                self.assertEqual(issuer.prepare(), metadata := {
                    "pid": os.getpid(), "uid": os.getuid(), "invocation": "c" * 32,
                })
                credential = issuer.issue()
                self.assertTrue(review_credential("witness-auth", preparation, credential, preparation["audience"]))
                self.assertFalse(review_credential("witness-auth", preparation, credential, "other-audience"))
                self.assertIsNone(issuer.deliver(lose_ack=True))
                self.assertTrue(issuer.confirm())
                self.assertEqual(len(request_log), 1)
                self.assertEqual(request_log[0][1]["metadata"]["uid"], "status-sa-uid")
                self.assertEqual(
                    request_log[0][1]["spec"]["boundObjectRef"],
                    {"apiVersion": "v1", "kind": "Secret", **secret},
                )
                self.assertNotIn(synthetic, journal.read_text())
                self.assertEqual(issuer.evidence["recipient"], metadata)
                self.assertEqual(issuer.evidence["issuanceAttempts"], 1)
                self.assertEqual(issuer.evidence["deliveryAttempts"], 1)

                def fail_stop():
                    raise OSError("fixture")

                def withdraw():
                    nonlocal kubernetes_grant
                    kubernetes_grant = False

                def delete():
                    nonlocal bound_secret_present
                    bound_secret_present = False

                def witness(original):
                    self.assertEqual(original, synthetic)
                    return review_revocation("witness-auth", preparation, secret, original)

                checks = {
                    "verify_stopped": lambda: True,
                    "verify_denied": lambda: not kubernetes_grant,
                    "verify_revocation": witness,
                }
                actions = {"stop": fail_stop, "withdraw": withdraw, "delete_bound_secret": lambda: False}
                result = issuer.retire(**actions, **checks)
                self.assertFalse(result["verified"])
                self.assertFalse(result["boundSecretDeletionCompleted"])
                self.assertFalse(result["boundSecretRemoved"])
                self.assertFalse(result["witnessRejectedBeforeExpiry"])

                actions["delete_bound_secret"] = delete
                native_rejection = rejection
                for rejection in (
                    {},
                    {"error": "request timed out", "user": {}},
                    {"authenticated": False, "error": {}},
                    {"error": "[invalid bearer token, service account token has been invalidated, timed out]"},
                ):
                    result = issuer.retire(**actions, **checks)
                    self.assertTrue(result["boundSecretRemoved"])
                    self.assertFalse(result["witnessRejectedBeforeExpiry"])
                    self.assertFalse(result["verified"])
                rejection = native_rejection
                result = issuer.retire(**actions, **checks)
                self.assertTrue(result["issuerDenied"])
                self.assertTrue(result["witnessRejectedBeforeExpiry"])
                self.assertFalse(result["verified"])
                self.assertTrue(all(call == [preparation["audience"]] for call in review_log[2:]))
                with self.assertRaises(Refused):
                    issuer.issue()
            with Issuer({**preparation, "preparation": "d" * 64}, **params) as replacement:
                with self.assertRaisesRegex(Refused, "verified retirement"):
                    replacement.prepare()
            with Issuer(preparation, **params) as resumed:
                resumed.resume()
                self.assertEqual(resumed.evidence["recipient"], metadata)
                self.assertEqual(resumed.evidence["deliveryAttempts"], 1)
                with self.assertRaises(Refused):
                    resumed.deliver()
                with self.assertRaises(Refused):
                    resumed.issue()
                retirement = resumed.retire(**{**actions, "stop": lambda: True}, **checks)
                self.assertTrue(retirement["verified"])
            for change in ({"uid": "replacement-job"}, {"cutoff": "2026-12-01T09:04:00Z"}):
                replacement_job = {**preparation["job"], **change}
                with Issuer({**preparation, "job": replacement_job}, **params) as replacement:
                    with self.assertRaisesRegex(Refused, "original preparation"):
                        replacement.resume()
                renewal = {**preparation, "preparation": "d" * 64, "job": replacement_job}
                with Issuer(renewal, **params) as replacement:
                    with self.assertRaisesRegex(Refused, "verified retirement"):
                        replacement.prepare()
            worker.join(4)
            self.assertFalse(worker.is_alive())
