"""Fast offline safety/config contract; native/OCI checks are separate."""
import json
from pathlib import Path
import re
import subprocess
import unittest

ROOT = Path(__file__).resolve().parent


class StackContract(unittest.TestCase):
    def test_images_match_resolved_digest_lock(self):
        lock = json.loads((ROOT / 'images.lock.json').read_text())
        images = re.findall(r'^    image: (.+)$', (ROOT / 'compose.yaml').read_text(), re.M)
        self.assertEqual(set(images), {lock[k]['image'] for k in ('postgres', 'redis', 'clickhouse')})
        for image in images:
            self.assertRegex(image, r'^.+:[0-9.]+@sha256:[a-f0-9]{64}$')
        self.assertEqual(lock['postgres']['version'], '19.0')
        self.assertEqual(lock['redis']['version'], '8.12.0')
        self.assertEqual(lock['clickhouse']['version'], '26.9.42.15')

    def test_no_production_mount_or_analytics_hot_path(self):
        source = (ROOT / 'compose.yaml').read_text()
        self.assertIn('name: newapi-shards-lab', source)
        self.assertIn('internal: true', source)
        self.assertNotIn('external:', source)
        self.assertNotIn('LOG_SQL_DSN:', source)
        self.assertNotIn('SQL_DSN:', source)
        self.assertNotIn('network_mode: host', source)
        self.assertIn('profiles: [analytics]', source)
        self.assertEqual(len(re.findall('127.0.0.1:', source)), 4)
        for secret in ('LAB_POSTGRES_PASSWORD', 'LAB_REDIS_PASSWORD', 'LAB_CLICKHOUSE_PASSWORD'):
            self.assertIn('${' + secret + ':?', source)
        self.assertIn('pg19-lab:/var/lib/postgresql', source)
        self.assertNotIn('/var/run/docker.sock', source)

    def test_durability_not_relaxed(self):
        source = (ROOT / 'compose.yaml').read_text()
        for setting in ('fsync=on', 'synchronous_commit=on', 'full_page_writes=on', 'noeviction', '--appendfsync, always'):
            self.assertIn(setting, source)
        native = (ROOT / 'run-native.sh').read_text()
        for setting in ('fsync = on', 'synchronous_commit = on', 'full_page_writes = on', '--appendfsync always'):
            self.assertIn(setting, native)
        self.assertIn('LAB_WORK_ROOT', native)
        self.assertIn('filesystem.txt', native)

    def test_scripts_parse(self):
        for script in ROOT.glob('*.sh'):
            subprocess.run(['bash', '-n', str(script)], check=True)

    def test_native_runner_fails_before_touching_services_without_args(self):
        result = subprocess.run(['bash', str(ROOT / 'run-native.sh')], env={}, text=True, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('LAB_PG_BIN', result.stderr)

    def test_compose_smoke_requires_isolation_confirmation(self):
        result = subprocess.run(['bash', str(ROOT / 'smoke-compose.sh')], env={}, text=True, capture_output=True)
        self.assertEqual(result.returncode, 2)
        self.assertIn('LAB_ISOLATED_ONLY=yes', result.stderr)


if __name__ == '__main__':
    unittest.main()
