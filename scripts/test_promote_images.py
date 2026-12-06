import importlib.util
import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("promote", Path(__file__).with_name("promote-images.py"))
publish = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publish)


class PromotionTests(unittest.TestCase):
    def setUp(self):
        self.version = "v3.0.0"
        self.digest = "sha256:" + "a" * 64
        self.data = dict(version=self.version, images=[
            dict(service=s, version=self.version, image="barishoku/vmcp-" + s, digest=self.digest)
            for s in sorted(publish.images.SERVICES)
        ])
        quiet = patch("builtins.print")
        quiet.start()
        self.addCleanup(quiet.stop)
        self.registry = {}
        self.writes = []

    def docker(self, args, **kwargs):
        if args[3] == "inspect":
            tag = args[-1]
            if tag not in self.registry:
                return subprocess.CompletedProcess(args, 1, "", f"ERROR: docker.io/{tag}: not found\n")
            return subprocess.CompletedProcess(args, 0, json.dumps(dict(digest=self.registry[tag])), "")
        self.assertEqual(args[3:5], ["create", "--tag"])
        tag, source = args[5:]
        self.assertEqual(source, tag.split(":")[0] + "@" + self.digest)
        self.assertNotIn(tag, self.registry)
        self.writes.append(tag)
        self.registry[tag] = self.digest

    def test_partial_promotion_resumes_and_repeat_is_read_only(self):
        self.registry["barishoku/vmcp-web:v3.0.0"] = self.digest
        with patch.object(subprocess, "run", side_effect=self.docker):
            publish.promote(self.data, self.version)
            publish.promote(self.data, self.version)
        self.assertEqual(len(self.writes), 9)
        self.assertEqual(len(self.registry), 10)

    def test_last_tag_conflict_blocks_every_write(self):
        self.registry["barishoku/vmcp-web:v3.0.0"] = "sha256:" + "b" * 64
        with patch.object(subprocess, "run", side_effect=self.docker), self.assertRaises(RuntimeError):
            publish.promote(self.data, self.version)
        self.assertFalse(self.writes)

    def test_lookup_errors_never_authorize_creation(self):
        for error in ("unauthorized", "timeout", "host not found", "ERROR: another:tag: not found"):
            result = subprocess.CompletedProcess([], 1, "", error)
            with patch.object(subprocess, "run", return_value=result) as run, self.assertRaises(RuntimeError):
                publish.promote(self.data, self.version)
            self.assertEqual(run.call_count, 1)

    def test_missing_service_never_reaches_registry(self):
        self.data["images"].pop()
        with patch.object(subprocess, "run") as run, self.assertRaises(ValueError):
            publish.promote(self.data, self.version)
        run.assert_not_called()

    def test_wrong_digest_after_tagging_fails(self):
        def race(args, **kwargs):
            result = self.docker(args, **kwargs)
            if args[3] == "create":
                self.registry[args[5]] = "sha256:" + "b" * 64
            return result

        with patch.object(subprocess, "run", side_effect=race), self.assertRaises(RuntimeError):
            publish.promote(self.data, self.version)
        self.assertEqual(len(self.writes), 1)
