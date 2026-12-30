"""Validate a shared base-image release independently of application Git tags."""
import argparse
import builder_policy
import json
import os
from pathlib import Path
import re
import runpy
import subprocess

# Reuse the release workflow's strict Docker Hub lookup and conflict policy.
registry = runpy.run_path(str(Path(__file__).resolve().parents[2] / 'scripts/promote-images.py'))


BASES = ('builder', 'runtime-core', 'runtime-web')


def release_version(ref):
    prefix = 'refs/tags/base-'
    if not ref.startswith(prefix):
        raise ValueError('expected a base-vMAJOR.MINOR.PATCH Git tag')
    version = ref[len(prefix):]
    target('builder', version)
    return version


def target(name, version):
    if name not in BASES:
        raise ValueError('unknown maintainer image')
    if not re.fullmatch(r'v(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}', version) or len(version) > 128:
        raise ValueError('expected vMAJOR.MINOR.PATCH')
    return f'barishoku/vmcp-{name}:{version}'


def promote(tag, digest):
    repo, _, release = tag.partition(':')
    if target(repo.removeprefix('barishoku/vmcp-'), release) != tag:
        raise ValueError('invalid publication repository')
    if not re.fullmatch(r'sha256:[a-f0-9]{64}', digest):
        raise ValueError('invalid digest')
    if repo == builder_policy.IMAGE:
        builder_policy.verify_candidate(repo + '@' + digest, Path('reports/builder'))
    if registry['matches'](tag, digest):
        return
    source = tag.split(':')[0] + '@' + digest
    subprocess.run(['docker', 'buildx', 'imagetools', 'create', '--tag', tag, source],
                   check=True, timeout=120)
    if not registry['matches'](tag, digest):
        raise RuntimeError(f'Cannot confirm {tag} at {digest}')


def preflight(version):
    for name in BASES:
        tag = target(name, version)
        if registry['lookup'](tag) is not None:
            raise RuntimeError(f'Refusing to replace {tag}. Retry only the failed promotion job.')


def promote_all(version, revision, identity):
    candidates = []
    for name in BASES:
        tag = target(name, version)
        repo = tag.split(':')[0]
        record = json.loads((Path('reports') / name / 'candidate.json').read_text())
        digest = record['digest']
        if (record['image'], record['version'], record['revision']) != (repo, version, revision):
            raise ValueError(f'Unexpected candidate for {tag}')
        if not re.fullmatch(r'sha256:[a-f0-9]{64}', digest):
            raise ValueError('invalid digest')
        registry['matches'](tag, digest)
        subprocess.run(['scripts/verify-image-signature.sh', repo + '@' + digest, identity], check=True)
        candidates.append((tag, digest))

    # Verify the complete set before writing. Builder goes first to recheck its expiry.
    for tag, digest in candidates:
        promote(tag, digest)
        print(f'Published {tag} at {digest}')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('validate', 'preflight', 'promote'))
    args = parser.parse_args()
    version = release_version(os.environ['GITHUB_REF'])
    if args.action == 'preflight':
        preflight(version)
    elif args.action == 'promote':
        promote_all(version, os.environ['GITHUB_SHA'], 'https://github.com/' + os.environ['GITHUB_WORKFLOW_REF'])
    else:
        print(version)
