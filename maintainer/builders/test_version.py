"""Exercise tag validation and registry decisions without registry access."""
import json
import subprocess
import unittest
from unittest.mock import patch

import version


class BaseVersionTest(unittest.TestCase):
    tag = 'barishoku/vmcp-runtime-core:v1.2.3'
    digest = 'sha256:' + 'a' * 64

    def test_targets(self):
        for name in ('builder', 'runtime-core', 'runtime-web'):
            self.assertEqual(version.target(name, 'v1.2.3'), f'barishoku/vmcp-{name}:v1.2.3')
        for invalid in ('latest', 'v1', '1.2.3', 'v01.2.3', 'v1.2.3-rc', 'v1.2.3\n'):
            with self.assertRaises(ValueError):
                version.target('runtime-core', invalid)
        with self.assertRaises(ValueError):
            version.target('control-plane', 'v1.2.3')

    @patch('subprocess.run')
    @patch('builder_policy.verify_candidate', side_effect=ValueError('rejected'))
    def test_builder_requires_candidate_before_registry_access(self, verify, run):
        with self.assertRaisesRegex(ValueError, 'rejected'):
            version.promote('barishoku/vmcp-builder:v1.2.3', self.digest)
        self.assertEqual(verify.call_args.args[0], 'barishoku/vmcp-builder@' + self.digest)
        run.assert_not_called()

    @patch('subprocess.run')
    def test_reject_invalid_digest(self, run):
        with self.assertRaises(ValueError):
            version.promote(self.tag, 'latest')
        run.assert_not_called()

    @patch('subprocess.run')
    def test_no_write_on_lookup_failure_or_conflict(self, run):
        for response in (
            subprocess.CompletedProcess([], 1, '', 'unauthorized'),
            subprocess.CompletedProcess([], 0, '{"digest":"sha256:' + 'b' * 64 + '"}', ''),
        ):
            run.reset_mock()
            run.return_value = response
            with self.assertRaises(RuntimeError):
                version.promote(self.tag, self.digest)
            run.assert_called_once()
            self.assertIn('inspect', run.call_args.args[0])

    @patch('subprocess.run')
    def test_create_only_by_digest_and_recheck(self, run):
        missing = subprocess.CompletedProcess([], 1, '', f'ERROR: {self.tag}: not found')
        existing = subprocess.CompletedProcess([], 0, '{"digest":"' + self.digest + '"}', '')
        run.side_effect = [missing, subprocess.CompletedProcess([], 0), existing]
        version.promote(self.tag, self.digest)
        self.assertEqual(run.call_args_list[1].args[0][-3:],
                         ['--tag', self.tag, 'barishoku/vmcp-runtime-core@' + self.digest])
        self.assertIn('inspect', run.call_args.args[0])

    def test_shared_release(self):
        release = version.release_version('refs/tags/base-v0.0.1')
        self.assertEqual(release, 'v0.0.1')
        self.assertEqual([version.target(name, release) for name in version.BASES], [
            'barishoku/vmcp-builder:v0.0.1',
            'barishoku/vmcp-runtime-core:v0.0.1',
            'barishoku/vmcp-runtime-web:v0.0.1',
        ])
        for ref in ('refs/tags/v0.0.1', 'refs/heads/base-v0.0.1', 'refs/tags/base-v00.0.1',
                    'refs/tags/base-v1', 'refs/tags/base-v0.0.1-rc', 'refs/tags/base-latest'):
            with self.assertRaises(ValueError):
                version.release_version(ref)

    def test_preflight_rejects_any_existing_tag(self):
        with patch.dict(version.registry, lookup=lambda tag: self.digest if 'runtime-web' in tag else None):
            with self.assertRaisesRegex(RuntimeError, 'runtime-web'):
                version.preflight('v0.0.1')

    def records(self):
        return [json.dumps(dict(image='barishoku/vmcp-' + name, version='v0.0.1',
                                        revision='abc', digest=self.digest)) for name in version.BASES]

    @patch('version.promote')
    @patch('subprocess.run')
    def test_bad_last_candidate_prevents_all_writes(self, run, promote):
        for bad in ['missing', 'v0.0.2', 'wrong-image', 'wrong-commit', 'invalid-digest', 'conflict', 'signature']:
            with self.subTest(bad=bad):
                records = self.records()
                for original, replacement in [('v0.0.1', 'v0.0.2'), ('runtime-web', 'wrong-image'),
                                               ('abc', 'wrong-commit'), (self.digest, 'invalid-digest')]:
                    if bad == replacement:
                        records[-1] = records[-1].replace(original, replacement)
                if bad == 'missing':
                    records[-1] = FileNotFoundError()
                run.side_effect = [None, None, RuntimeError() if bad == 'signature' else None]
                matches = [False, False, RuntimeError() if bad == 'conflict' else False]
                with patch.object(version.Path, 'read_text', side_effect=records), \
                     patch.dict(version.registry, matches=unittest.mock.Mock(side_effect=matches)), \
                     self.assertRaises((ValueError, FileNotFoundError, RuntimeError)):
                    version.promote_all('v0.0.1', 'abc', 'identity')
                promote.assert_not_called()

    @patch('builder_policy.verify_candidate')
    @patch('subprocess.run')
    def test_resume_partial_release(self, run, verify):
        published = {version.target('builder', 'v0.0.1'): self.digest}
        def execute(command, **kwargs):
            if 'create' in command:
                published[command[-2]] = command[-1].split('@')[1]
        run.side_effect = execute
        with patch.object(version.Path, 'read_text', side_effect=self.records()), \
             patch.dict(version.registry, matches=lambda tag, digest: published.get(tag) == digest):
            version.promote_all('v0.0.1', 'abc', 'identity')
        verify.assert_called_once()
        commands = [call.args[0] for call in run.call_args_list]
        self.assertEqual([cmd[0] for cmd in commands], ['scripts/verify-image-signature.sh'] * 3 + ['docker'] * 2)
        self.assertEqual(list(published), [version.target(name, 'v0.0.1') for name in version.BASES])
