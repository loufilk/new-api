#!/usr/bin/env python3
"""Exercise a source-built im.24 -> candidate upgrade on owned loopback servers.

Create the application with the exact merged baseline on PostgreSQL 18.6, seed
synthetic historical data, dump/restore both databases to 19.0, and run the
candidate migration twice. The Redis process is deliberately retained: changing
its identity is a separate fail-closed recovery boundary, not a cache flush.
"""
import argparse
import hashlib
import http.cookiejar
import importlib.util
import json
import os
from pathlib import Path
import secrets
import subprocess
import time
import urllib.error
import urllib.request


class RejectFixtureRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--fixture-root', type=Path, required=True)
    parser.add_argument('--baseline', type=Path, required=True)
    parser.add_argument('--candidate', type=Path, required=True)
    parser.add_argument('--baseline-pg-bin', type=Path, required=True)
    parser.add_argument('--candidate-pg-bin', type=Path, required=True)
    parser.add_argument('--baseline-port', type=int, default=56571)
    parser.add_argument('--candidate-port', type=int, default=56561)
    parser.add_argument('--redis-port', type=int, default=56562)
    parser.add_argument('--redis-db', type=int, default=8)
    parser.add_argument('--http-port', type=int, default=56564)
    args = parser.parse_args()
    root = args.fixture_root.resolve()
    assert (root / 'fixture-owner').read_text().strip() == 'soleapi-speed-first-loopback-v1'
    assert all(1024 <= p <= 65535 for p in (args.baseline_port, args.candidate_port, args.redis_port, args.http_port))
    assert args.baseline_port != args.candidate_port
    assert 0 <= args.redis_db <= 15
    repo = Path(__file__).resolve().parents[3]
    out = root / 'upgrade'
    out.mkdir(exist_ok=True)
    spec = importlib.util.spec_from_file_location('historical_contracts', repo / 'ops/ci/verify_application_lifecycle.py')
    historical = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(historical)
    suffix = secrets.token_hex(4)
    databases = ('dependency_upgrade_' + suffix, 'dependency_upgrade_log_' + suffix)
    env = {k: v for k, v in os.environ.items() if not (k.startswith('TEST_') or k in (
        'SQL_DSN', 'LOG_SQL_DSN', 'REDIS_CONN_STRING', 'BILLING_FUNDED_LANE_CONFIG_JSON',
        'BILLING_ACCOUNT_ADMISSION_CONFIG_JSON', 'NEW_API_ELECTRON_STARTUP_PROOF'))}
    env.update(BILLING_MODE='strict', BILLING_HOT_SWITCH_ENABLED='true', CORE_IM21_ROLLOUT_MODE='active',
        CORE_IM21_RELEASE_ID=secrets.token_hex(16), NEWAPI_PROCESS_ROLE='combined', NEWAPI_PROCESS_PROFILE='',
        NODE_TYPE='master', NODE_NAME='qa-dependency-upgrade', SESSION_SECRET=secrets.token_hex(32),
        CRYPTO_SECRET=secrets.token_hex(32), DEFAULT_LANGUAGE='en', GIN_MODE='release', GOMAXPROCS='2',
        HTTP_BIND_ADDRESS='127.0.0.1', PORT=str(args.http_port), SHUTDOWN_TIMEOUT_SECONDS='20',
        REDIS_CONN_STRING=f'redis://127.0.0.1:{args.redis_port}/{args.redis_db}')
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()), urllib.request.ProxyHandler({}), RejectFixtureRedirects())
    token = None
    running = None
    handles = []
    checks = []

    def sql(port, database, query):
        return subprocess.check_output([str(args.candidate_pg_bin / 'psql'), '-X', '-qAt', '-v', 'ON_ERROR_STOP=1',
            '-h', '127.0.0.1', '-p', str(port), '-U', 'qa', '-d', database, '-c', query], text=True).strip()

    def process_env(port):
        return env | {'SQL_DSN': f'postgres://qa@127.0.0.1:{port}/{databases[0]}?sslmode=disable',
            'LOG_SQL_DSN': f'postgres://qa@127.0.0.1:{port}/{databases[1]}?sslmode=disable'}

    def request(method, path, payload=None, authenticated=False):
        headers = {'Content-Type': 'application/json', 'Sec-Fetch-Site': 'same-origin'}
        if authenticated:
            headers['Authorization'] = 'Bearer ' + token
        req = urllib.request.Request(f'http://127.0.0.1:{args.http_port}' + path, method=method, headers=headers,
            data=None if payload is None else json.dumps(payload).encode())
        try:
            response = opener.open(req, timeout=5)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.status, json.load(response)

    def migrate(binary, port, label):
        with (out / (label + '.log')).open('wb') as log:
            result = subprocess.run([str(binary), '--log-dir', str(out / 'application-logs')], cwd=repo,
                env=process_env(port) | {'CORE_IM21_MIGRATION_MODE': 'migrate'}, stdout=log, stderr=subprocess.STDOUT, timeout=180)
        assert result.returncode == 0, 'migration failed: ' + label
        checks.append(label)

    def start(binary, port, label):
        nonlocal running
        log = (out / (label + '.log')).open('wb')
        handles.append(log)
        running = subprocess.Popen([str(binary), '--log-dir', str(out / 'application-logs')], cwd=repo,
            env=process_env(port) | {'CORE_IM21_MIGRATION_MODE': 'serve'}, stdout=log, stderr=subprocess.STDOUT)
        deadline = time.monotonic() + 45
        while time.monotonic() < deadline:
            assert running.poll() is None, 'application exited: ' + label
            try:
                status, body = request('GET', '/api/readyz')
                if status == 200 and body.get('success'):
                    return running.pid
            except (OSError, ValueError):
                pass
            time.sleep(.1)
        raise AssertionError('readiness deadline: ' + label)

    def stop():
        nonlocal running
        if running is not None and running.poll() is None:
            running.terminate()
            try:
                assert running.wait(timeout=35) == 0
            except subprocess.TimeoutExpired:
                running.kill()
                running.wait()
                raise AssertionError('application did not drain')
        running = None

    def snapshot(port, label):
        result = {}
        for key, database, tables in (('main', databases[0], historical.MAIN_ROWS), ('log', databases[1], historical.LOG_ROWS)):
            current = {}
            for table, predicate in tables.items():
                order = '"key"' if table == 'options' else '1'
                current[table] = json.loads(sql(port, database, f"SELECT COALESCE(jsonb_agg(to_jsonb(t)), '[]') FROM (SELECT * FROM {table} WHERE {predicate} ORDER BY {order}) t"))
            current['columns'] = json.loads(sql(port, database, "SELECT COALESCE(jsonb_object_agg(table_name||'.'||column_name,jsonb_build_object('type',udt_name,'nullable',is_nullable,'default',column_default,'length',character_maximum_length,'precision',numeric_precision,'scale',numeric_scale)),'{}') FROM information_schema.columns WHERE table_schema='public'"))
            current['indexes'] = json.loads(sql(port, database, "SELECT COALESCE(jsonb_object_agg(indexname,indexdef),'{}') FROM pg_indexes WHERE schemaname='public'"))
            current['constraints'] = json.loads(sql(port, database, "SELECT COALESCE(jsonb_object_agg(c.relname||'.'||con.conname,pg_get_constraintdef(con.oid)),'{}') FROM pg_constraint con JOIN pg_class c ON c.oid=con.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'"))
            if key == 'main':
                current['root_aff_code_unique_indexes'] = json.loads(sql(port, database, "SELECT COALESCE(jsonb_agg(ci.relname ORDER BY ci.relname),'[]') FROM pg_index i JOIN pg_class t ON t.oid=i.indrelid JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class ci ON ci.oid=i.indexrelid JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=i.indkey[0] WHERE n.nspname='public' AND t.relname='users' AND a.attname='aff_code' AND i.indisunique AND i.indisvalid AND i.indnkeyatts=1 AND i.indnatts=1 AND i.indexprs IS NULL AND i.indpred IS NULL"))
            result[key] = current
        (out / (label + '-snapshot.json')).write_text(json.dumps(result, indent=2, sort_keys=True) + '\n')
        return result

    try:
        versions = {'baseline': sql(args.baseline_port, 'postgres', 'SHOW server_version'),
            'candidate': sql(args.candidate_port, 'postgres', 'SHOW server_version')}
        assert versions == {'baseline': '18.6', 'candidate': '19.0'}, versions
        client_versions = {
            label: {tool: subprocess.check_output([str(directory / tool), '--version'], text=True).strip()
                for tool in ('psql', 'pg_dump', 'pg_restore')}
            for label, directory in (('baseline', args.baseline_pg_bin), ('candidate', args.candidate_pg_bin))
        }
        for port in (args.baseline_port, args.candidate_port):
            for database in databases:
                subprocess.run([str(args.candidate_pg_bin / 'createdb'), '-h', '127.0.0.1', '-p', str(port), '-U', 'qa', database], check=True)
        migrate(args.baseline, args.baseline_port, 'baseline-fresh-migrate')
        start(args.baseline, args.baseline_port, 'baseline-serve')
        password = secrets.token_urlsafe(30)
        status, body = request('POST', '/api/setup', {'username': 'upgradeqa', 'password': password,
            'confirmPassword': password, 'SelfUseModeEnabled': False, 'DemoSiteEnabled': False})
        assert status == 200 and body.get('success'), 'baseline normal setup failed'
        status, body = request('POST', '/api/user/login', {'username': 'upgradeqa', 'password': password})
        assert status == 200 and body.get('success'), 'baseline login failed'
        token = body['data']['access_token']
        checks.append('baseline-normal-setup-and-login')
        stop()
        sql(args.baseline_port, databases[0], historical.MAIN_SEED)
        sql(args.baseline_port, databases[1], historical.LOG_SEED)
        before = snapshot(args.baseline_port, 'baseline')
        historical.check_snapshot(before, before)
        for index, database in enumerate(databases):
            archive = out / f'owned-database-{index}.dump'
            subprocess.run([str(args.candidate_pg_bin / 'pg_dump'), '-h', '127.0.0.1', '-p', str(args.baseline_port),
                '-U', 'qa', '-Fc', '-f', str(archive), database], check=True)
            subprocess.run([str(args.candidate_pg_bin / 'pg_restore'), '-h', '127.0.0.1', '-p', str(args.candidate_port),
                '-U', 'qa', '--exit-on-error', '-d', database, str(archive)], check=True)
        restored = snapshot(args.candidate_port, 'restored')
        historical.check_snapshot(before, restored, same_schema=True)
        checks.append('postgres-18.6-to-19.0-main-and-log-dump-restore')
        migrate(args.candidate, args.candidate_port, 'candidate-upgrade-migrate')
        upgraded = snapshot(args.candidate_port, 'upgraded')
        historical.check_snapshot(before, upgraded)
        checks.append('seeded-data-indexes-constraints-preserved')
        migrate(args.candidate, args.candidate_port, 'candidate-repeat-migrate')
        historical.check_snapshot(upgraded, snapshot(args.candidate_port, 'repeat'), same_schema=True)
        checks.append('repeat-migration-preserves-schema-and-data')
        for label in ('candidate-first', 'candidate-restart'):
            original_pid = start(args.candidate, args.candidate_port, label)
            status, body = request('GET', '/api/user/self', authenticated=True)
            assert status == 200 and body.get('success') and body['data']['username'] == 'upgradeqa'
            checks.append(label + '-retains-baseline-session')
            deadline = time.monotonic() + 20
            while True:
                status, body = request('GET', '/api/billing/speed/mode', authenticated=True)
                assert status == 200 and body.get('success')
                if body['data']['ready'] and body['data']['can_switch']:
                    break
                assert time.monotonic() < deadline, 'candidate control readiness deadline'
                time.sleep(.1)
            revision = body['data']['revision']
            mode = 'speed_first' if label == 'candidate-first' else 'strict'
            status, body = request('PUT', '/api/billing/speed/mode', {'target_mode': mode, 'expected_revision': revision}, True)
            assert status == 200 and body.get('success') and body['data']['revision'] == revision + 1
            assert running.pid == original_pid and running.poll() is None
            checks.append(label + '-mode-switch-without-restart')
            stop()
        historical.check_snapshot(upgraded, snapshot(args.candidate_port, 'final'), same_schema=True)
        summary = {'passed': True, 'checks': checks, 'count': len(checks), 'postgres_versions': versions,
            'baseline_sha': '4560bf01ced6ed4499736e7abefe51f6317070d1',
            'binary_sha256': {k: hashlib.sha256(v.read_bytes()).hexdigest() for k, v in {'baseline': args.baseline, 'candidate': args.candidate}.items()},
            'postgres_client_versions': client_versions, 'redis_db': args.redis_db,
            'redis_process_retained': True, 'fixture': 'owned_loopback_synthetic_data', 'log_database': 'independent_postgresql'}
        (out / 'upgrade-verification.json').write_text(json.dumps(summary, indent=2) + '\n')
        print(json.dumps(summary), flush=True)
    finally:
        stop()
        for handle in handles:
            handle.close()


if __name__ == '__main__':
    main()
