"""Apply the temporary npm risk acceptance only to maintainer builder releases."""
import argparse
from datetime import date, datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

IMAGE = 'barishoku/vmcp-builder'
POLICY = Path(__file__).with_name('builder-exceptions.json')
NPM = 'usr/local/lib/node_modules/npm'


def evaluate(report, image, policy, today):
    if image != IMAGE + ':local' and not re.fullmatch(IMAGE + r'@sha256:[a-f0-9]{64}', image):
        raise ValueError('Unexpected builder reference')
    if (report['SchemaVersion'] != 2 or report['ArtifactType'] != 'container_image'
            or report['ArtifactName'] != image or report['Metadata']['ImageConfig']['architecture'] != 'amd64'):
        raise ValueError('Wrong Trivy report or image')
    start, end = (date.fromisoformat(policy[k]) for k in ('start', 'expires'))
    if (policy['image'] != IMAGE or not 0 < (end - start).days <= 30
            or not start <= today < end):
        raise ValueError('Invalid or expired builder exceptions. Review npm and remove or renew the policy.')
    allowed = set()
    for item in policy['exceptions']:
        name = item['package']
        if (name not in ('tar', 'promzard') or not item['reason'].strip()
                or item['path'] != f'{NPM}/node_modules/{name}/package.json'):
            raise ValueError('Invalid npm exception')
        for cve in item['cves']:
            key = (cve, name, item['version'], item['path'])
            if not re.fullmatch(r'CVE-\d{4}-\d{4,}', cve) or key in allowed:
                raise ValueError('Invalid or duplicate CVE')
            allowed.add(key)

    types, packages, accepted, blocked = set(), set(), [], []
    for result in report['Results']:
        kind = result['Type']
        if result.get('Packages'):
            types.add(kind)
        if kind == 'node-pkg' and result['Class'] == 'lang-pkgs':
            packages.update((p['Name'], p['Version'], p.get('FilePath')) for p in result['Packages'])
        findings = result.get('Vulnerabilities', [])
        if not isinstance(findings, list):
            raise ValueError('Malformed vulnerability list')
        for v in findings:
            key = (v['VulnerabilityID'], v['PkgName'], v['InstalledVersion'], v.get('PkgPath'))
            matches = (kind == 'node-pkg' and result['Class'] == 'lang-pkgs'
                       and v['Severity'] == 'HIGH' and key in allowed and key[1:] in packages)
            (accepted if matches else blocked).append(v['VulnerabilityID'])
    if (not {'alpine', 'node-pkg', 'gobinary'} <= types
            or ('npm', policy['npm'], NPM + '/package.json') not in packages):
        raise ValueError('Incomplete builder inventory or changed npm version')
    return dict(image=image, expires=policy['expires'], accepted=sorted(accepted), blocked=sorted(blocked))


def decision(image, reports):
    raw = (reports / 'linux-amd64.json').read_bytes()
    result = evaluate(json.loads(raw), image, json.loads(POLICY.read_text()),
                      datetime.now(timezone.utc).date())
    result['report_sha256'] = hashlib.sha256(raw).hexdigest()
    return result


def verify_candidate(image, reports):
    result = decision(image, reports)
    if result['blocked'] or result != json.loads((reports / 'builder-decision.json').read_text()):
        raise ValueError('Missing, changed or rejected builder scan')


def scan(image, reports):
    reports.mkdir(parents=True, exist_ok=True)
    raw = reports / 'linux-amd64.json'
    evidence = reports / 'builder-decision.json'
    raw.unlink(missing_ok=True)
    evidence.unlink(missing_ok=True)
    # Reserve 42 for findings. Scanner failures must never be accepted as findings.
    status = subprocess.run([
        'trivy', 'image', '--platform', 'linux/amd64', '--scanners', 'vuln',
        '--severity', 'HIGH,CRITICAL', '--ignore-unfixed=false', '--ignorefile', '/dev/null',
        '--list-all-pkgs', '--exit-code', '42', '--timeout', '10m',
        '--format', 'json', '--output', str(raw), image,
    ]).returncode
    if status not in (0, 42):
        raise ValueError(f'Trivy failed with status {status}')
    result = decision(image, reports)
    if (status == 42) != bool(result['accepted'] or result['blocked']):
        raise ValueError('Trivy status and report disagree')
    evidence.write_text(json.dumps(result, indent=2) + '\n')
    summary = (f"Builder scan accepted {len(result['accepted'])} HIGH findings until "
               f"{result['expires']} UTC. Blocked findings {len(result['blocked'])}.")
    print(summary)
    if os.getenv('GITHUB_STEP_SUMMARY'):
        with open(os.environ['GITHUB_STEP_SUMMARY'], 'a') as stream:
            print(summary, file=stream)
    if result['blocked']:
        raise ValueError('Unapproved findings: ' + ', '.join(result['blocked']))


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('image')
    parser.add_argument('reports', type=Path)
    args = parser.parse_args()
    scan(args.image, args.reports)
