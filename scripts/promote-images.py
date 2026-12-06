"""Promote a complete verified inventory. Enable immutable version tags at the registry too."""
import argparse
import importlib.util
import json
from pathlib import Path
import re
import subprocess
import time

spec = importlib.util.spec_from_file_location("images", Path(__file__).with_name("prepare-image-release.py"))
images = importlib.util.module_from_spec(spec)
spec.loader.exec_module(images)


def lookup(tag):
    result = subprocess.run(
        ["docker", "buildx", "imagetools", "inspect", "--format", "{{json .Manifest}}", tag],
        capture_output=True, text=True, timeout=60,
    )
    if result.returncode:
        # Never interpret an authentication, network or ambiguous lookup failure as absence.
        if re.fullmatch(r"ERROR: (?:docker\.io/)?" + re.escape(tag) + r": not found", result.stderr.strip()):
            return None
        raise RuntimeError(f"Cannot resolve {tag}: {result.stderr.strip()}")
    digest = json.loads(result.stdout)["digest"]
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        raise ValueError(f"Invalid registry digest for {tag}")
    return digest


def matches(tag, expected):
    actual = lookup(tag)
    if actual is not None and actual != expected:
        raise RuntimeError(f"Refusing to replace {tag} ({actual}, expected {expected})")
    return actual == expected


def promote(data, version):
    if data["version"] != version:
        raise ValueError("unexpected inventory version")
    records = images.validate(data["images"], version)
    targets = [(f"{r['image']}:{version}", r["image"], r["digest"]) for r in records.values()]
    # Detect conflicts anywhere in the set before making the first write.
    for tag, _, digest in targets:
        matches(tag, digest)
    for tag, image, digest in targets:
        if matches(tag, digest):
            print(f"Already published {tag} at {digest}")
            continue
        subprocess.run(["docker", "buildx", "imagetools", "create", "--tag", tag,
                        f"{image}@{digest}"], check=True, timeout=120)
        for delay in (0, 2, 5, 10, 20, 30):
            if delay:
                time.sleep(delay)
            if matches(tag, digest):
                print(f"Published {tag} at {digest}")
                break
        else:
            raise RuntimeError(f"Cannot confirm {tag}. Retry promotion with the saved inventory.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    parser.add_argument("version")
    args = parser.parse_args()
    promote(json.loads(args.manifest.read_text()), args.version)
