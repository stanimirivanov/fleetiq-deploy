"""Connect FleetIQ's generated Argo inputs to the pinned provider's offline fixture."""

import json
import sys
from pathlib import Path
from unittest.mock import patch

from scripts import delegated_argo_config, minimal_argo
from scripts.capabilities.host_admission.policy import digest
from scripts.providers.local_kind.minimal_demo import preparation
from tests.test_minimal_staging import ARTIFACT, INCARNATION, ReviewedImageStagingTests


def rehearse(delegation_path: Path, inputs: dict) -> dict:
    fixture = ReviewedImageStagingTests()
    try:
        fixture.setUp()
        fixture.prepare_attempt()
        fixture.fake_provider()
        fixture.write(
            fixture.inventory, {"control-plane": [], "worker": inputs["workerImages"]}
        )
        code, staged = fixture.execute(phase="argo")
        assert code == 0 and staged["status"] == "staged"

        target = fixture.target
        delegation = delegated_argo_config.load_delegation(delegation_path, target)
        assert delegation.digest == inputs["delegationDigest"]
        original = {
            **minimal_argo.binding(target, delegation, fixture.owner),
            "sourceArtifactDigest": ARTIFACT,
            "installation": INCARNATION,
            "phase": "running",
        }
        receipt = minimal_argo.receipt_path(target)
        fixture.write(receipt, original)
        (fixture.root / "reviewed-provider").mkdir()
        args = [
            "cycle",
            "--consumer",
            target.consumer,
            "--docker-context",
            target.docker_context,
            "--state-root",
            str(fixture.attempt),
            "--https-port",
            str(target.https_port),
            "--delegation",
            str(delegation_path),
            "--staging-receipt",
            staged["receipt"],
        ]
        with patch.object(preparation, "reviewed_checkout"):
            code, preview = fixture.invoke_cycle(args)
            assert code == 0 and preview["execution"] == "not-performed"
            assert preview["stagingReceiptDigest"] == digest(staged)
            assert preview["originalLifecycleDigest"] == digest(original)
            assert preview["delegationDigest"] == delegation.digest

            fixture.write(receipt, {**original, "history": {"fixture": "changed"}})
            code, refused = fixture.invoke_cycle(
                [
                    *args,
                    "--execute",
                    "--confirm-target",
                    target.name,
                    "--cycle-digest",
                    preview["cycleDigest"],
                ]
            )
            assert code == 1 and refused["failure"]["category"] == "cycle-changed"

        return {
            "target": target.name,
            "delegationDigest": delegation.digest,
            "workerImages": len(inputs["workerImages"]),
            "staging": "fixture-passed",
            "cyclePreview": preview["execution"],
            "staleCycleApproval": "refused",
        }
    finally:
        fixture.doCleanups()


if __name__ == "__main__":
    print(
        json.dumps(
            rehearse(Path(sys.argv[1]), json.loads(Path(sys.argv[2]).read_text()))
        )
    )
