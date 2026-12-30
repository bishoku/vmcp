"""Exercise the release gate without registry credentials or a network."""
from datetime import date
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import builder_policy as gate


class BuilderPolicyTest(unittest.TestCase):
    image = gate.IMAGE + '@sha256:' + 'a' * 64

    def setUp(self):
        self.policy = json.loads(gate.POLICY.read_text())
        self.today = date.fromisoformat(self.policy['start'])
        self.findings = []
        packages = [dict(Name='npm', Version=self.policy['npm'], FilePath=gate.NPM + '/package.json')]
        for group in self.policy['exceptions']:
            packages.append(dict(Name=group['package'], Version=group['version'], FilePath=group['path']))
            for cve in group['cves']:
                self.findings.append(dict(VulnerabilityID=cve, PkgName=group['package'],
                                          InstalledVersion=group['version'], PkgPath=group['path'],
                                          Severity='HIGH'))
        self.report = dict(SchemaVersion=2, ArtifactType='container_image', ArtifactName=self.image,
                           Metadata={'ImageConfig': {'architecture': 'amd64'}}, Results=[
                               dict(Type='alpine', Packages=[{'Name': 'bash'}]),
                               dict(Type='gobinary', Packages=[{'Name': 'stdlib'}]),
                               dict(Type='node-pkg', Class='lang-pkgs', Packages=packages,
                                    Vulnerabilities=self.findings),
                           ])

    def evaluate(self):
        return gate.evaluate(self.report, self.image, self.policy, self.today)

    def test_known_high_only(self):
        self.assertEqual(len(self.evaluate()['accepted']), 23)
        self.assertFalse(self.evaluate()['blocked'])
        self.findings.clear()
        self.assertFalse(self.evaluate()['accepted'])

    def test_exact_match(self):
        for key, value in [('Severity', 'CRITICAL'), ('VulnerabilityID', 'CVE-2099-12345'),
                           ('PkgName', 'other'), ('PkgPath', 'other/package.json'),
                           ('InstalledVersion', '7.5.24')]:
            with self.subTest(key=key), patch.dict(self.findings[0], {key: value}):
                self.assertEqual(self.evaluate()['blocked'], [self.findings[0]['VulnerabilityID']])
        self.report['Results'][0]['Vulnerabilities'] = [self.findings[0]]
        self.assertTrue(self.evaluate()['blocked'])

    def test_dates(self):
        self.today = date.fromisoformat(self.policy['expires'])
        with self.assertRaises(ValueError):
            self.evaluate()
        self.today = date.fromisoformat(self.policy['start'])
        self.policy['expires'] = '2099-01-01'
        with self.assertRaises(ValueError):
            self.evaluate()

    def test_scope_and_inventory(self):
        with patch.dict(self.report, ArtifactName=gate.IMAGE + ':local'), self.assertRaises(ValueError):
            self.evaluate()
        with patch.dict(self.policy, npm='11.0.0'), self.assertRaises(ValueError):
            self.evaluate()
        with patch.dict(self.report, Results=[]), self.assertRaises(ValueError):
            self.evaluate()
        self.image = self.report['ArtifactName'] = 'barishoku/vmcp-runtime-web:local'
        with self.assertRaises(ValueError):
            self.evaluate()

    @patch('builder_policy.subprocess.run')
    @patch('builder_policy.datetime')
    def test_candidate_evidence(self, clock, run):
        clock.now.return_value.date.return_value = self.today
        with tempfile.TemporaryDirectory() as tmp:
            reports = Path(tmp)
            raw = reports / 'linux-amd64.json'
            run.return_value.returncode = 42
            def write_report(*args):
                raw.write_text(json.dumps(self.report))
                return run.return_value
            run.side_effect = write_report
            gate.scan(self.image, reports)
            gate.verify_candidate(self.image, reports)
            raw.write_text(json.dumps(self.report, indent=2))
            with self.assertRaises(ValueError):
                gate.verify_candidate(self.image, reports)
            self.findings[0]['Severity'] = 'CRITICAL'
            with self.assertRaisesRegex(ValueError, 'Unapproved'):
                gate.scan(self.image, reports)
            with self.assertRaises(ValueError):
                gate.verify_candidate(self.image, reports)
            for status in (0, 1):
                run.return_value.returncode = status
                with self.assertRaises(ValueError):
                    gate.scan(self.image, reports)
                self.assertFalse((reports / 'builder-decision.json').exists())

    @patch('builder_policy.subprocess.run')
    def test_missing_or_malformed_report(self, run):
        with tempfile.TemporaryDirectory() as tmp:
            reports = Path(tmp)
            raw = reports / 'linux-amd64.json'
            raw.write_text(json.dumps(self.report))
            run.return_value.returncode = 0
            with self.assertRaises(FileNotFoundError):
                gate.scan(self.image, reports)
            raw.write_text('not json')
            with self.assertRaises(ValueError):
                gate.verify_candidate(self.image, reports)
