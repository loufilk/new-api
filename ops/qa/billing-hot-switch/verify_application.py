import argparse
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import subprocess
import time
import urllib.error
import urllib.request


parser = argparse.ArgumentParser(description='Verify billing hot switching on the explicitly owned loopback fixture.')
parser.add_argument('--fixture-root', type=Path, required=True)
parser.add_argument('--postgres-port', type=int, default=56561)
parser.add_argument('--redis-port', type=int, default=56562)
parser.add_argument('--http-port', type=int, default=56563)
args = parser.parse_args()
assert all(1024 <= port <= 65535 for port in (args.postgres_port, args.redis_port, args.http_port))
ROOT = args.fixture_root.resolve()
assert (ROOT / 'fixture-owner').read_text().strip() == 'soleapi-speed-first-loopback-v1'
BINARY = ROOT / 'new-api-hot-switch'
REPO = Path(__file__).resolve().parents[3]
run_suffix = secrets.token_hex(4)
DATABASES = ('hot_switch_application_' + run_suffix, 'hot_switch_application_logs_' + run_suffix)
BASE = f'http://127.0.0.1:{args.http_port}'
env = os.environ.copy()
env.update({
    'BILLING_MODE': 'strict',
    'BILLING_HOT_SWITCH_ENABLED': 'true',
    'CORE_IM21_ROLLOUT_MODE': 'active',
    'CORE_IM21_RELEASE_ID': secrets.token_hex(16),
    'NEWAPI_PROCESS_ROLE': 'combined',
    'NEWAPI_PROCESS_PROFILE': '',
    'NODE_TYPE': 'master',
    'NODE_NAME': 'qa-hot-switch-application',
    'SQL_DSN': f'postgres://qa@127.0.0.1:{args.postgres_port}/' + DATABASES[0] + '?sslmode=disable',
    'LOG_SQL_DSN': f'postgres://qa@127.0.0.1:{args.postgres_port}/' + DATABASES[1] + '?sslmode=disable',
    'REDIS_CONN_STRING': f'redis://127.0.0.1:{args.redis_port}/5',
    'HTTP_BIND_ADDRESS': '127.0.0.1',
    'PORT': str(args.http_port),
    'SESSION_SECRET': secrets.token_hex(32),
    'DEFAULT_LANGUAGE': 'en',
    'GIN_MODE': 'release',
    'GOMAXPROCS': '2',
    'SHUTDOWN_TIMEOUT_SECONDS': '20',
})
for key in ('BILLING_FUNDED_LANE_CONFIG_JSON', 'BILLING_ACCOUNT_ADMISSION_CONFIG_JSON', 'NEW_API_ELECTRON_STARTUP_PROOF'):
    env.pop(key, None)

checks = []
running = None
handles = []
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
token = None


def request(method, path, payload=None, authenticated=False):
    headers = {'Content-Type': 'application/json', 'Sec-Fetch-Site': 'same-origin'}
    if authenticated:
        headers['Authorization'] = 'Bearer ' + token
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        response = opener.open(req, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        return response.status, json.load(response)


def stop_server():
    global running
    if running is not None and running.poll() is None:
        running.terminate()
        try:
            result = running.wait(timeout=35)
        except subprocess.TimeoutExpired:
            running.kill()
            running.wait()
            raise AssertionError('application did not drain within its fixture budget')
        assert result == 0, 'application shutdown failed'
    running = None


def start_server(label):
    global running
    handle = (ROOT / ('application-' + label + '.log')).open('wb')
    handles.append(handle)
    running = subprocess.Popen([str(BINARY), '--log-dir', str(ROOT / 'application-logs')],
        cwd=REPO, env=env | {'CORE_IM21_MIGRATION_MODE': 'serve'}, stdout=handle, stderr=subprocess.STDOUT)
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        assert running.poll() is None, 'application exited before serving: ' + label
        try:
            status, body = request('GET', '/api/readyz')
            if status == 200 and body.get('success') is True:
                return running.pid
        except (OSError, ValueError):
            pass
        time.sleep(.2)
    raise AssertionError('application readiness deadline exceeded: ' + label)


def wait_mode(mode, revision):
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        status, body = request('GET', '/api/billing/speed/mode', authenticated=True)
        assert status == 200 and body.get('success') is True, 'authenticated mode status failed'
        data = body['data']
        if data['target_mode'] == mode and data['revision'] == revision and data['ready'] and data['can_switch']:
            assert data['local']['runtime_ready'] and data['nodes_ready']
            return data
        time.sleep(.2)
    raise AssertionError('mode acknowledgment deadline exceeded')


try:
    postgres_version = subprocess.check_output(['psql', '-X', '-At', '-h', '127.0.0.1',
        '-p', str(args.postgres_port), '-U', 'qa', '-d', 'postgres', '-c', 'SHOW server_version'], text=True).strip()
    redis_info = subprocess.check_output(['redis-cli', '-h', '127.0.0.1', '-p', str(args.redis_port), 'INFO', 'server'], text=True)
    redis_version = next(line.split(':', 1)[1] for line in redis_info.splitlines() if line.startswith('redis_version:'))
    for database in DATABASES:
        subprocess.run(['createdb', '-h', '127.0.0.1', '-p', str(args.postgres_port), '-U', 'qa', database], check=True)
    for attempt in ('fresh', 'repeat'):
        with (ROOT / ('application-migrate-' + attempt + '.log')).open('wb') as handle:
            result = subprocess.run([str(BINARY), '--log-dir', str(ROOT / 'application-logs')],
                cwd=REPO, env=env | {'CORE_IM21_MIGRATION_MODE': 'migrate'}, stdout=handle,
                stderr=subprocess.STDOUT, timeout=180)
        assert result.returncode == 0, 'managed migration failed: ' + attempt
        checks.append('managed_migration_' + attempt + '_separate_pg_log_database')
    original_pid = start_server('first')
    status, body = request('GET', '/api/healthz')
    assert status == 200 and body['success']
    checks.append('full_application_health_and_readiness')
    status, _ = request('GET', '/api/billing/speed/mode')
    assert status in (401, 403)
    checks.append('mode_status_rejects_anonymous_request')
    password = secrets.token_urlsafe(30)
    status, body = request('POST', '/api/setup', {'username': 'hotqa', 'password': password,
        'confirmPassword': password, 'SelfUseModeEnabled': False, 'DemoSiteEnabled': False})
    assert status == 200 and body.get('success') is True, 'isolated administrator setup failed'
    status, body = request('POST', '/api/user/login', {'username': 'hotqa', 'password': password})
    assert status == 200 and body.get('success') is True and body.get('data', {}).get('access_token'), 'isolated administrator login failed'
    token = body['data']['access_token']
    wait_mode('strict', 0)
    status, body = request('PUT', '/api/billing/speed/mode', {'target_mode': 'speed_first', 'expected_revision': 0}, True)
    assert status == 200 and body.get('success') is True and body['data']['revision'] == 1
    wait_mode('speed_first', 1)
    assert running.pid == original_pid and running.poll() is None
    checks.append('root_mode_update_and_node_ack_without_process_restart')
    status, _ = request('PUT', '/api/billing/speed/mode', {'target_mode': 'strict', 'expected_revision': 0}, True)
    assert status == 409, 'stale revision did not fail closed'
    checks.append('real_http_revision_conflict')
    status, body = request('PUT', '/api/billing/speed/mode', {'target_mode': 'strict', 'expected_revision': 1}, True)
    assert status == 200 and body.get('success') is True and body['data']['revision'] == 2
    wait_mode('strict', 2)
    assert running.pid == original_pid and running.poll() is None
    checks.append('reverse_mode_update_without_process_restart')
    stop_server()
    start_server('restart')
    wait_mode('strict', 2)
    checks.append('same_binary_restart_restores_control_revision')
    stop_server()
    for label in ('first', 'restart'):
        assert 'failed to parse field' not in (ROOT / ('application-' + label + '.log')).read_text(), 'ORM rejected mode-status response fields'
    checks.append('mode_status_has_no_orm_mapping_errors')
    with (ROOT / 'application-disable-refusal.log').open('wb') as handle:
        result = subprocess.run([str(BINARY), '--log-dir', str(ROOT / 'application-logs')], cwd=REPO,
            env=env | {'CORE_IM21_MIGRATION_MODE': 'serve', 'BILLING_HOT_SWITCH_ENABLED': 'false'},
            stdout=handle, stderr=subprocess.STDOUT, timeout=45)
    assert result.returncode != 0 and 'installed_gate_cannot_be_bypassed' in (ROOT / 'application-disable-refusal.log').read_text()
    checks.append('installed_gate_cannot_be_disabled_on_restart')
    summary = {'passed': True, 'checks': checks, 'count': len(checks), 'fixture': 'owned_loopback',
        'postgres_version': postgres_version, 'redis_version': redis_version,
        'log_database': 'independent_postgresql', 'binary': BINARY.name}
    (ROOT / 'application-verification.json').write_text(json.dumps(summary, indent=2) + '\n')
    print(json.dumps(summary), flush=True)
finally:
    stop_server()
    for handle in handles:
        handle.close()
