import json
import unittest

from tools.minimal_demo_recovery_projection import (
    ProjectionWindow,
    ReaderBinding,
    ReaderClock,
    ReaderEndpoint,
)


CLOCK = ReaderClock("e5241aaa-2172-4e31-bb20-9b46b935fcc8", "0:0")
BEFORE = {
    "generation": "1", "revision": "0", "processedCount": "0",
    "pending": True, "winner": None,
}
AFTER = {
    "generation": "2", "revision": "1", "processedCount": "2", "pending": False,
    "winner": {
        "value": "222", "eventAtMs": "2000", "messageId": "new",
        "deviceAssetId": "device", "endpointId": "main", "signalId": "voltage",
        "packageId": "vendor.fixture", "packageVersion": "1", "bindingId": "voltage",
        "bindingRevision": "1",
    },
}


def dispatch(sequence, tick, clock=CLOCK):
    return {
        "sequence": sequence, "dispatchTick": str(tick),
        "bootId": clock.boot_id, "monotonicOffset": clock.monotonic_offset,
    }


def complete(sequence, tick, snapshot=AFTER, status=200):
    return {
        "sequence": sequence, "completionTick": str(tick),
        "status": status, "snapshot": snapshot,
    }


def logs(*records):
    return "\n".join(json.dumps(record) for record in records) + "\n"


class ProjectionWindowTests(unittest.TestCase):
    def test_selects_first_get_after_terminal_verification(self):
        window = ProjectionWindow(CLOCK, 100, 200, BEFORE, AFTER)
        result = window.read(logs(
            dispatch(1, 80), complete(1, 90, BEFORE),
            dispatch(2, 100), complete(2, 101),
            dispatch(3, 110), complete(3, 120),
        ), observed_tick=130)
        self.assertEqual((result.state, result.sequence), ("verified", 3))

    def test_stalled_read_keeps_its_slot_and_a_later_refresh_can_use_a_fresh_get(self):
        window = ProjectionWindow(CLOCK, 100, 200, BEFORE, AFTER)
        beginning = (dispatch(1, 80), complete(1, 90, BEFORE), dispatch(2, 110))
        pending = window.read(logs(*beginning), observed_tick=160)
        self.assertEqual((pending.state, pending.sequence), ("waiting", 2))
        self.assertEqual(window.read(logs(*beginning), observed_tick=200).state, "timeout")

        recovered = ProjectionWindow(CLOCK, 220, 320, BEFORE, AFTER)
        result = recovered.read(logs(
            *beginning, complete(2, 215), dispatch(3, 240), complete(3, 255),
        ), observed_tick=260)
        self.assertEqual((result.state, result.sequence), ("verified", 3))

    def test_later_success_does_not_replace_first_eligible_failure(self):
        window = ProjectionWindow(CLOCK, 100, 200, BEFORE, AFTER)
        result = window.read(logs(
            dispatch(1, 80), complete(1, 90, BEFORE),
            dispatch(2, 110), complete(2, 120, None, 401),
            dispatch(3, 130), complete(3, 140),
        ), observed_tick=150)
        self.assertEqual((result.state, result.sequence), ("credential-unavailable", 2))

    def test_refuses_missing_baseline_gap_changed_clock_and_late_receipt(self):
        before = (dispatch(1, 80), complete(1, 90, BEFORE))
        for records in [
            (dispatch(1, 110), complete(1, 120)),
            (*before, dispatch(3, 110), complete(3, 120)),
            (*before, dispatch(2, 110, ReaderClock(CLOCK.boot_id, "1:0")), complete(2, 120)),
            (*before, dispatch(2, 110), complete(2, 151)),
        ]:
            with self.subTest(records=records):
                window = ProjectionWindow(CLOCK, 100, 200, BEFORE, AFTER)
                self.assertEqual(window.read(logs(*records), observed_tick=150).state, "unverified")

    def test_refuses_replaced_history_and_wrong_winner(self):
        first = (dispatch(1, 80), complete(1, 90, BEFORE))
        wrong = {**AFTER, "winner": {**AFTER["winner"], "messageId": "unexpected"}}
        window = ProjectionWindow(CLOCK, 100, 200, BEFORE, AFTER)
        self.assertEqual(window.read(logs(
            *first, dispatch(2, 110), complete(2, 120, wrong),
        ), observed_tick=130).state, "reply-mismatch")
        self.assertEqual(window.read(logs(
            *first, dispatch(2, 110), complete(2, 120),
        ), observed_tick=150).state, "unverified")


class ReaderEndpointTests(unittest.TestCase):
    def test_exact_pod_is_required_before_and_after_the_log_read(self):
        binding = ReaderBinding("demo-apps", "reader", "reader-uid", "reader", "cluster-worker", "worker-uid", "cluster-uid")
        pod = {
            "metadata": {"name": "reader", "namespace": "demo-apps", "uid": "reader-uid"},
            "spec": {"serviceAccountName": "reader", "nodeName": "cluster-worker", "activeDeadlineSeconds": 600},
            "status": {"phase": "Running"},
        }
        node = {"metadata": {"name": "cluster-worker", "uid": "worker-uid"}, "status": {"nodeInfo": {"bootID": CLOCK.boot_id}}}
        system = {"metadata": {"name": "kube-system", "uid": "cluster-uid"}, "status": {"phase": "Active"}}
        pod_path = "/api/v1/namespaces/demo-apps/pods/reader"

        class Reader:
            def __init__(self, replacement=False):
                self.paths = []
                self.replacement = replacement

            def get(self, path, deadline):
                self.paths.append(path)
                if self.replacement and len(self.paths) > 1:
                    return {**pod, "metadata": {**pod["metadata"], "uid": "replacement"}}
                return pod

            def text(self, path, deadline):
                self.paths.append(path)
                return "reader observations"

        class Witness:
            def get(self, path, deadline):
                return system if path == "/api/v1/namespaces/kube-system" else node

        reader = Reader()
        endpoint = ReaderEndpoint(binding, reader, Witness(), clock=lambda: CLOCK)
        self.assertEqual(endpoint.read(500), (CLOCK, "reader observations"))
        self.assertEqual(reader.paths, [pod_path, pod_path + "/log?container=reader", pod_path])
        replaced = ReaderEndpoint(binding, Reader(True), Witness(), clock=lambda: CLOCK)
        with self.assertRaisesRegex(ValueError, "original reader Pod"):
            replaced.read(500)
