#!/usr/bin/env python3
"""Offline synthetic release security checks; requires PyYAML for workflow parsing."""
import os
import pathlib
import subprocess
import tempfile
import unittest
import yaml

ROOT = pathlib.Path(__file__).resolve().parent.parent

def run(*args, env=None):
    return subprocess.run(args, cwd=ROOT, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)

class ReleaseSecurity(unittest.TestCase):
    def test_tags(self):
        valid = [('desktop', 'v1.2.3'), ('desktop', 'v123.0.1-rc.9'), ('desktop', 'v1.2.3-fork'),
                 ('mobile', 'ios-v1.2.3-alpha.1'), ('mobile', 'android-v0.0.0-beta.2'),
                 ('mobile', 'mobile-v1.2.3')]
        invalid = ['', 'v1.2', 'v1.2.3-rc', 'v1.2.3-rc.1\n', 'v1.2.3&x',
                   'v1.2.3-fork.1', 'v1.2.3-fork2', 'v1.2.3-FORK',
                   'v1.2.3|x', 'v1.2.3$(x)', 'v1.2.3`x`', 'v1.2.3;x',
                   'v1.2.3 x', 'v1.2.3\r', 'v1.2.3_foo', 'v1.2.3-é', 'v'+'1'*81+'.2.3']
        for mode, tag in valid:
            self.assertEqual(run('scripts/validate-release-tag.sh', mode, tag).returncode, 0, tag)
        for tag in invalid:
            self.assertNotEqual(run('scripts/validate-release-tag.sh', 'desktop', tag).returncode, 0, repr(tag))
        for tag in ['v1.2.3', 'android-v1.2.3;x', 'other-v1.2.3', 'ios-v1.2.3\n']:
            self.assertNotEqual(run('scripts/validate-release-tag.sh', 'mobile', tag).returncode, 0, repr(tag))

    def test_workflow_scripts_and_permissions(self):
        for path in (ROOT / '.github/workflows').glob('*.yml'):
            workflow = yaml.safe_load(path.read_text())
            for job in workflow.get('jobs', {}).values():
                for step in job.get('steps', []):
                    self.assertNotIn('${{', step.get('run', ''), str(path))
            if path.name.startswith('release'):
                self.assertEqual(workflow['permissions'], {'contents': 'read'})
                for name, job in workflow['jobs'].items():
                    self.assertEqual(job.get('permissions', {}).get('contents'), 'write' if name == 'publish' else None)
                    if name == 'publish':
                        self.assertNotIn('secrets.', str(job))

    def test_asset_matrix(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = pathlib.Path(tmp)
            (path / 'a.zip').write_bytes(b'a')
            (path / 'b.apk').write_bytes(b'b')
            cmd = ('scripts/verify-release-assets.sh', tmp, 'a.zip', 'b.apk')
            self.assertEqual(run(*cmd).returncode, 0)
            self.assertEqual(len((path / 'SHA256SUMS.txt').read_text().splitlines()), 2)
            self.assertNotEqual(run(*cmd).returncode, 0)  # existing checksum is unexpected
            (path / 'SHA256SUMS.txt').unlink()
            self.assertNotEqual(run('scripts/verify-release-assets.sh', tmp, 'a.zip', 'a.zip').returncode, 0)
            (path / 'b.apk').unlink()
            self.assertNotEqual(run(*cmd).returncode, 0)

    def test_missing_signing_credentials(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith(('ANDROID_', 'APPLE_', 'IOS_'))}
        env['RELEASE_REQUIRE_SIGNING'] = '1'
        with tempfile.TemporaryDirectory() as tmp:
            for script, tag in [('package-android.sh', 'android-v1.2.3'), ('package-ios.sh', 'ios-v1.2.3')]:
                self.assertNotEqual(run('bash', 'scripts/' + script, tag, tmp, env=env).returncode, 0)
            self.assertNotEqual(run('bash', 'scripts/package-macos.sh', 'v1.2.3', 'arm64', tmp, env=env).returncode, 0)
            self.assertEqual(list(pathlib.Path(tmp).iterdir()), [])

if __name__ == '__main__':
    unittest.main()
