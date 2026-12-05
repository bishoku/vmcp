#!/usr/bin/env python3
"""Reject silent skips and unsuccessful/incomplete JSON test runs in release CI."""
import argparse
import collections
import json
import sys

parser = argparse.ArgumentParser()
parser.add_argument("results")
parser.add_argument("--require-composite", action="store_true")
args = parser.parse_args()
composite_tests = {
    ("github.com/bishoku/vmcp/core/internal/" + package, test)
    for package, test in [
        ("wasmhost", "TestEmbeddedSDKReuse"),
        ("controlplane", "TestPluginCLIArtifact"),
        ("controlplane", "TestEmbeddedComposite"),
        ("controlplane", "TestEmbeddedCompositeSystemRoots"),
    ]
}
required = composite_tests if args.require_composite else set()

counts = collections.Counter()
packages = {}
no_tests = set()
with open(args.results, encoding="utf-8") as results:
    for line in results:
        event = json.loads(line)
        if "[no test files]" in event.get("Output", ""):
            no_tests.add(event["Package"])
        if event.get("Test"):
            counts[event["Action"]] += 1
            if event["Action"] == "pass":
                required.discard((event["Package"], event["Test"]))
        elif event["Action"] in ("start", "pass", "fail", "skip"):
            packages[event["Package"]] = event["Action"]
incomplete = {
    package: status for package, status in packages.items()
    if status != "pass" and not (status == "skip" and package in no_tests)
}
if counts["fail"] or counts["skip"] or not counts["pass"] or incomplete:
    sys.exit(f"Release test gate failed: {dict(counts)}; incomplete packages={incomplete}")
if required:
    sys.exit(f"Missing successful composite tests: {sorted(required)}")
print(f"Passed {counts['pass']} Go tests; no skips; {len(packages)} packages")
