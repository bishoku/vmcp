"""Exercise the same JSON evidence gate used by core-integration."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class CompositeEvidenceTests(unittest.TestCase):
    def setUp(self):
        self.events = []
        for package, tests in {
            "wasmhost": ["TestEmbeddedSDKReuse"],
            "controlplane": [
                "TestPluginCLIArtifact", "TestEmbeddedComposite", "TestEmbeddedCompositeSystemRoots",
            ],
        }.items():
            event = {"Package": "github.com/bishoku/vmcp/core/internal/" + package, "Action": "pass"}
            self.events.extend(dict(event, Test=name) for name in tests)
            self.events.append(event)

    def check(self):
        script = Path(__file__).with_name("check-test-results.py")
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp, "results.jsonl")
            path.write_text("".join(json.dumps(event) + "\n" for event in self.events))
            return subprocess.run(
                [sys.executable, script, path, "--require-composite"], capture_output=True, text=True,
            )

    def test_complete(self):
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_wrong_package_or_only_subtest_cannot_replace_required_test(self):
        self.events[0]["Package"] = self.events[-1]["Package"]
        self.events[-2]["Test"] += "/child"
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("TestEmbeddedSDKReuse", result.stderr)
        self.assertIn("TestEmbeddedCompositeSystemRoots", result.stderr)

    def test_other_skips_and_failures_still_block_release(self):
        for action in ("skip", "fail"):
            with self.subTest(action=action):
                self.events.append(dict(self.events[0], Test="TestOther", Action=action))
                self.assertNotEqual(self.check().returncode, 0)
                self.events.pop()
