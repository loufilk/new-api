#!/usr/bin/env python3
"""Own loopback dependencies, migration checks and two bounded load phases.

Run this whole supervisor in one executor network namespace. It preserves each
attempt, keeps credentials private, and never connects to a supplied remote DSN.
"""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import resource
import secrets
import signal
import subprocess
import sys
import time
import urllib.request

DSN = 'postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable'
RUNTIME_DSN = 'postgres://synthetic_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable'
PRESERVED_SQL = """
SELECT jsonb_build_object(
 'users',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,username,status,role,auth_version,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count FROM users WHERE id IN (5301,5302) ORDER BY id) x),
 'tokens',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,user_id,md5(key) AS key_digest,status,remain_quota,used_quota,unlimited_quota,expired_time FROM tokens WHERE id IN (5401,5402) ORDER BY id) x),
 'options',(SELECT jsonb_object_agg(key,md5(value)) FROM options WHERE key IN ('quota_setting.trust_quota_usd','PasswordRegisterEnabled','quota_setting.output_reserve_mode','ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode'))
);
"""
SCHEMA_SQL = """
SELECT jsonb_build_object(
 'columns',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT table_name,column_name,ordinal_position,data_type,udt_name,is_nullable,column_default FROM information_schema.columns WHERE table_schema='public' ORDER BY table_name,ordinal_position) x),
 'indexes',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT tablename,indexname,indexdef FROM pg_indexes WHERE schemaname='public' ORDER BY tablename,indexname) x),
 'constraints',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT conrelid::regclass::text AS table_name,conname,pg_get_constraintdef(oid) AS definition FROM pg_constraint WHERE connamespace='public'::regnamespace ORDER BY conrelid::regclass::text,conname) x)
);
"""
ROLE_SQL = """
SELECT jsonb_build_object(
 'superuser',(SELECT rolsuper FROM pg_roles WHERE rolname='synthetic_runtime'),
 'create_database',(SELECT rolcreatedb FROM pg_roles WHERE rolname='synthetic_runtime'),
 'create_role',(SELECT rolcreaterole FROM pg_roles WHERE rolname='synthetic_runtime'),
 'schema_create',has_schema_privilege('synthetic_runtime','public','CREATE'),
 'database_create',has_database_privilege('synthetic_runtime','coreupgrade','CREATE'),
 'database_temp',has_database_privilege('synthetic_runtime','coreupgrade','TEMP'),
 'owned_relations',(SELECT count(*) FROM pg_class WHERE relnamespace='public'::regnamespace AND relowner=(SELECT oid FROM pg_roles WHERE rolname='synthetic_runtime')),
 'all_tables_dml',(SELECT bool_and(has_table_privilege('synthetic_runtime',c.oid,'SELECT') AND has_table_privilege('synthetic_runtime',c.oid,'INSERT') AND has_table_privilege('synthetic_runtime',c.oid,'UPDATE') AND has_table_privilege('synthetic_runtime',c.oid,'DELETE')) FROM pg_class c WHERE c.relnamespace='public'::regnamespace AND c.relkind IN ('r','p')),
 'policy_rows',(SELECT count(*) FROM casbin_rule),
 'built_in_roles',(SELECT count(*) FROM authz_roles WHERE built_in=true)
);
"""


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + '\n')


class Integration:
    def __init__(self, args):
        self.args = args
        self.repo = args.repo.resolve()
        self.harness = self.repo / 'ops/qa/soleapi-speed-first'
        self.root = args.output.resolve()
        self.root.mkdir(mode=0o700, parents=True, exist_ok=False)
        provenance = json.loads((args.candidate.parent / 'binaries.json').read_text())
        if provenance['baseline-api']['revision'] != '1332f2450b21f01a6db94a83e7d1e7bb05980778':
            raise RuntimeError('Baseline executable must come from the requested 1332f245 checkpoint')
        self.provenance = provenance
        write_json(self.root / 'binary-provenance.json', provenance)
        for name, path in (('candidate-full',args.candidate), ('baseline-api',args.baseline), ('seed',args.seed)):
            digest = hashlib.sha256()
            with path.open('rb') as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b''):
                    digest.update(block)
            if digest.hexdigest() != provenance[name]['sha256']:
                raise RuntimeError('Executable does not match the recorded build: ' + name)
        self.revision = provenance['candidate-full']['revision']
        current = subprocess.check_output(['git','-C',str(self.repo),'rev-parse','HEAD'], text=True).strip()
        if current != self.revision:
            raise RuntimeError('Harness checkout must match the candidate executable checkpoint')
        self.children = {}
        self.fixture_dir = None
        self.environment = {
            'PATH': str(args.pg_bin) + ':' + str(args.redis_bin) + ':' + os.environ.get('PATH', '/usr/bin:/bin'),
            'LD_LIBRARY_PATH': os.environ.get('LD_LIBRARY_PATH', ''), 'LANG': 'C.UTF-8', 'TZ': 'UTC',
            'PGCONNECT_TIMEOUT': '3', 'PGPASSFILE': '/dev/null', 'PGSERVICEFILE': '/dev/null',
        }
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def run(self, command, log, *, env=None, timeout=240, input_text=None):
        with log.open('wb') as output:
            process = subprocess.Popen([str(arg) for arg in command], env=env or self.environment,
                                       cwd=log.parent, stdout=output, stderr=subprocess.STDOUT,
                                       stdin=subprocess.PIPE if input_text is not None else subprocess.DEVNULL,
                                       start_new_session=True)
            try:
                process.communicate(input_text.encode() if input_text is not None else None, timeout=timeout)
            except BaseException:
                if process.poll() is None:
                    os.killpg(process.pid, signal.SIGKILL)
                process.wait()
                raise
        if process.returncode:
            raise RuntimeError(f'{log.name} failed with exit {process.returncode}; raw evidence preserved')

    def sql(self, statement, *, parse_json=False):
        result = subprocess.run([str(self.args.pg_bin / 'psql'), DSN, '-XqAt', '-v', 'ON_ERROR_STOP=1'],
                                input=statement, env=self.environment, text=True, capture_output=True, timeout=45)
        if result.returncode:
            (self.root / 'sql-error.log').write_text(result.stderr)
            raise RuntimeError('Isolated SQL check failed; error retained')
        return json.loads(result.stdout) if parse_json else result.stdout.strip()

    def start_fixture(self, directory):
        directory.mkdir(mode=0o700, parents=True, exist_ok=False)
        self.fixture_dir = directory / 'dependencies'
        try:
            self.run([self.harness / 'fixture.sh', 'start', '--data-dir', self.fixture_dir,
                      '--pg-bin', self.args.pg_bin, '--redis-bin', self.args.redis_bin], directory / 'fixture-start.log')
        except BaseException:
            # A failed port preflight creates no fixture and owns no processes.
            if not (self.fixture_dir / 'fixture-owner').exists():
                self.fixture_dir = None
            raise
        print('Started disposable dependencies: ' + directory.name, flush=True)

    def stop_fixture(self):
        if self.fixture_dir is None:
            return
        fixture = self.fixture_dir
        self.run([self.harness / 'fixture.sh', 'stop', '--data-dir', fixture,
                  '--pg-bin', self.args.pg_bin, '--redis-bin', self.args.redis_bin], fixture.parent / 'fixture-stop.log', timeout=60)
        self.fixture_dir = None

    def app_env(self, directory, *, speed=True, estimate=131072):
        private = directory / 'session-secret.private'
        if not private.exists():
            private.write_text(secrets.token_hex(32) + '\n')
            private.chmod(0o600)
        result = {**self.environment, 'SQL_DSN': DSN, 'LOG_SQL_DSN': DSN,
                  'SESSION_SECRET': private.read_text().strip(), 'SESSION_COOKIE_SECURE': 'false',
                  'REDIS_CONN_STRING': 'redis://127.0.0.1:56562/0', 'NODE_TYPE': 'master',
                  'NODE_NAME': 'integration-combined', 'HTTP_BIND_ADDRESS': '127.0.0.1', 'PORT': '56563',
                  'SQL_MAX_OPEN_CONNS': '50', 'SQL_MAX_IDLE_CONNS': '20',
                  'LOG_SQL_MAX_OPEN_CONNS': '8', 'LOG_SQL_MAX_IDLE_CONNS': '4',
                  'GOMAXPROCS': '4', 'GIN_MODE': 'release', 'GLOBAL_API_RATE_LIMIT': '20000',
                  'GLOBAL_API_RATE_LIMIT_DURATION': '60', 'TRUSTED_PROXIES': 'none',
                  'MEMORY_CACHE_ENABLED': 'true', 'SHUTDOWN_TIMEOUT_SECONDS': '45'}
        if speed:
            result.update(BILLING_MODE='speed_first', SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS=str(estimate))
        return result

    def start_child(self, name, command, directory, env):
        log = (directory / (name + '.log')).open('wb')
        process = subprocess.Popen([str(arg) for arg in command], cwd=directory, env=env, stdout=log,
                                   stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, start_new_session=True)
        self.children[name] = (process, log, directory)
        return process

    def stop_child(self, name, *, allow_failure=False):
        process, log, directory = self.children.pop(name)
        timed_out = False
        term_sent = process.poll() is None
        if term_sent:
            try:
                os.killpg(process.pid, signal.SIGTERM)
            except ProcessLookupError:
                term_sent = False
        try:
            code = process.wait(timeout=60)
        except subprocess.TimeoutExpired:
            timed_out = True
            os.killpg(process.pid, signal.SIGKILL)
            code = process.wait()
        log.close()
        record = {'exit_code': code, 'term_sent': term_sent, 'timeout_seconds': 60,
                  'timed_out': timed_out, 'passed': code == 0 and not timed_out}
        write_json(directory / (name + '-shutdown.json'), record)
        if not allow_failure and not record['passed']:
            raise RuntimeError(name + ' failed graceful shutdown; evidence retained')
        return record

    def wait_ready(self, name, port):
        process = self.children[name][0]
        started = time.perf_counter()
        while time.perf_counter() - started < 60:
            if process.poll() is not None:
                raise RuntimeError(name + ' exited before readiness; startup log retained')
            try:
                with self.opener.open(f'http://127.0.0.1:{port}/api/readyz', timeout=.3) as response:
                    body = json.load(response)
                    if response.status == 200 and body.get('success') is True:
                        return {'status': 200, 'body': body, 'ready_seconds': time.perf_counter() - started}
            except Exception:
                time.sleep(.15)
        raise RuntimeError(name + ' did not become ready')

    def migrate_and_split(self):
        case = self.root / 'upgrade-and-split'
        self.start_fixture(case)
        baseline_env = self.app_env(case, speed=False)
        self.start_child('baseline', [self.args.baseline, '--log-dir', case / 'baseline-logs'], case, baseline_env)
        write_json(case / 'baseline-ready.json', self.wait_ready('baseline', 56563))
        self.stop_child('baseline')
        write_json(case / 'baseline-schema.json', self.sql(SCHEMA_SQL, parse_json=True))
        old_speed_tables = int(self.sql("SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('speed_billing_receipts','speed_billing_usage_buckets');"))
        if old_speed_tables != 0:
            raise RuntimeError('Baseline fixture unexpectedly already contains speed billing tables')
        seed_env = {**self.environment, 'SQL_DSN': DSN, 'QA_RESERVATION_MODE': 'off'}
        self.run([self.args.seed, case / 'fixture.private.json'], case / 'seed.log', env=seed_env)
        self.sql("""
UPDATE users SET quota=999987655,quota_paid=999987655,used_quota=12345,request_count=7 WHERE id=5301;
UPDATE tokens SET remain_quota=999987655,used_quota=12345 WHERE id=5401;
UPDATE users SET quota=499999000,quota_paid=499999000,used_quota=1000,request_count=2 WHERE id=5302;
UPDATE tokens SET remain_quota=499999000,used_quota=1000 WHERE id=5402;
""")
        before = self.sql(PRESERVED_SQL, parse_json=True)
        write_json(case / 'before-upgrade.json', before)
        migrations = []
        schemas = []
        for number in (1, 2):
            env = {**self.app_env(case), 'CORE_IM21_MIGRATION_MODE': 'migrate'}
            self.run([self.args.candidate, '--log-dir', case / f'migration-{number}-logs'],
                     case / f'migration-{number}.log', env=env)
            snapshot = self.sql(PRESERVED_SQL, parse_json=True)
            write_json(case / f'after-migration-{number}.json', snapshot)
            schemas.append(self.sql(SCHEMA_SQL, parse_json=True))
            write_json(case / f'schema-after-migration-{number}.json', schemas[-1])
            migrations.append({'migration': number, 'balances_keys_options_unchanged': snapshot == before})
            if snapshot != before:
                raise RuntimeError('Upgrade changed synthetic balances, keys or explicit pricing options')
        if schemas[0] != schemas[1]:
            raise RuntimeError('The second migration changed the prepared schema')
        schema_before = schemas[-1]
        write_json(case / 'schema-before-split.json', schema_before)
        self.sql("""
CREATE ROLE synthetic_runtime LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
REVOKE TEMP ON DATABASE coreupgrade FROM PUBLIC;
GRANT CONNECT ON DATABASE coreupgrade TO synthetic_runtime;
GRANT USAGE ON SCHEMA public TO synthetic_runtime;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO synthetic_runtime;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO synthetic_runtime;
ALTER ROLE synthetic_runtime SET log_statement='ddl';
ALTER SYSTEM SET log_line_prefix='%m [%p] user=%u db=%d ';
SELECT pg_reload_conf();
""")
        permissions = self.sql(ROLE_SQL, parse_json=True)
        write_json(case / 'runtime-permissions.json', permissions)
        if (any(permissions[key] for key in ('superuser','create_database','create_role','schema_create','database_create','database_temp','owned_relations'))
                or not permissions['all_tables_dml'] or permissions['policy_rows'] <= 0):
            raise RuntimeError('DML runtime permission or authorization policy prerequisite failed')
        pg_log = case / 'dependencies/pg.log'
        audit_offset = pg_log.stat().st_size
        readiness = {}
        runtime_envs = {}
        for role, port, pool, log_pool in [('gateway',56563,50,8), ('admin',56565,8,4), ('worker',56566,16,4)]:
            env = {**self.app_env(case), 'CORE_IM21_MIGRATION_MODE': 'serve',
                   'NEWAPI_PROCESS_PROFILE': 'speed-v1', 'NEWAPI_PROCESS_ROLE': role,
                   'SQL_DSN': RUNTIME_DSN, 'LOG_SQL_DSN': RUNTIME_DSN,
                   'NODE_TYPE': 'master' if role == 'worker' else 'slave',
                   'NODE_NAME': 'integration-' + role, 'PORT': str(port),
                   'SQL_MAX_OPEN_CONNS': str(pool), 'SQL_MAX_IDLE_CONNS': str(min(pool,8)),
                   'LOG_SQL_MAX_OPEN_CONNS': str(log_pool), 'LOG_SQL_MAX_IDLE_CONNS': '2'}
            runtime_envs[role] = env
            self.start_child(role, [self.args.candidate, '--log-dir', case / (role + '-logs')], case, env)
            readiness[role] = self.wait_ready(role, port)
        write_json(case / 'split-readiness.json', readiness)
        with self.opener.open('http://127.0.0.1:56565/', timeout=5) as response:
            html = response.read()
            frontend = {'http_status': response.status, 'bytes': len(html), 'has_root_element': b'id="root"' in html,
                        'has_javascript_asset': b'.js' in html, 'sha256': hashlib.sha256(html).hexdigest()}
        write_json(case / 'embedded-frontend.json', frontend)
        schema_after = self.sql(SCHEMA_SQL, parse_json=True)
        write_json(case / 'schema-after-split.json', schema_after)
        for role in ('gateway', 'admin', 'worker'):
            self.stop_child(role)
        with pg_log.open('rb') as stream:
            stream.seek(audit_offset)
            audit = stream.read().decode(errors='replace')
        (case / 'runtime-ddl-audit.log').write_text(audit)
        runtime_ddl = [line for line in audit.splitlines() if 'user=synthetic_runtime ' in line and re.search(r'\b(?:CREATE|ALTER|DROP|TRUNCATE|GRANT|REVOKE)\s',line,re.I)]
        self.sql('ALTER TABLE speed_billing_receipts RENAME COLUMN payload TO payload_missing_qa;')
        missing = None
        try:
            process = self.start_child('missing-column', [self.args.candidate, '--log-dir', case / 'missing-column-logs'],
                                       case, runtime_envs['gateway'])
            started = time.perf_counter()
            ever_ready = False
            while time.perf_counter() - started < 20 and process.poll() is None:
                try:
                    with self.opener.open('http://127.0.0.1:56563/api/readyz', timeout=.2) as response:
                        ever_ready |= response.status == 200 and json.load(response).get('success') is True
                except Exception:
                    pass
                time.sleep(.1)
            shutdown = self.stop_child('missing-column', allow_failure=True)
            log_text = (case / 'missing-column.log').read_text(errors='replace')
            missing = {'passed': not ever_ready and shutdown['exit_code'] != 0 and not shutdown['term_sent'] and not shutdown['timed_out'] and 'speed billing schema is not ready' in log_text,
                       'ever_ready': ever_ready, 'exit_code': shutdown['exit_code'],
                       'exited_before_supervisor_term': not shutdown['term_sent'],
                       'actionable_migration_error': 'speed billing schema is not ready' in log_text}
            write_json(case / 'missing-column-validation.json', missing)
        finally:
            self.sql('ALTER TABLE speed_billing_receipts RENAME COLUMN payload_missing_qa TO payload;')
        result = {'passed': all(row['balances_keys_options_unchanged'] for row in migrations)
                  and schema_before == schema_after and not runtime_ddl and missing['passed']
                  and frontend['has_root_element'] and frontend['has_javascript_asset'],
                  'baseline_revision': '1332f2450b21f01a6db94a83e7d1e7bb05980778',
                  'candidate_sha256': self.provenance['candidate-full']['sha256'],
                  'baseline_speed_tables': old_speed_tables, 'repeated_migration_schema_identical': schemas[0] == schemas[1],
                  'migrations': migrations, 'schema_unchanged_during_dml_startup': schema_before == schema_after,
                  'runtime_ddl_statements': runtime_ddl, 'role_permissions': permissions,
                  'split_readiness': readiness, 'missing_column': missing, 'frontend': frontend}
        write_json(case / 'validation.json', result)
        self.stop_fixture()
        if not result['passed']:
            raise RuntimeError('Migration or DML split startup check failed')
        print('Baseline upgrade, repeated migration and DML split startup passed', flush=True)
        return result

    def performance(self, estimate):
        case = self.root / ('estimate-' + str(estimate))
        self.start_fixture(case)
        write_json(case / 'binary-provenance.json', self.provenance)
        env = {**self.environment, 'SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS': str(estimate),
               'SPEED_REQUEST_MAX_OUTPUT_TOKENS': '131072'}
        run_args = [self.harness / 'run.sh', 'init', self.args.candidate, self.args.seed, self.args.pg_bin, case]
        self.run(run_args, case / 'init.log', env=env)
        fresh = self.sql("SELECT jsonb_build_object('policy_rows',(SELECT count(*) FROM casbin_rule),'speed_tables',(SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('speed_billing_receipts','speed_billing_usage_buckets')));", parse_json=True)
        write_json(case / 'fresh-migration.json', fresh)
        if fresh['policy_rows'] <= 0 or fresh['speed_tables'] != 2:
            raise RuntimeError('Fresh speed migration did not prepare schema and policies')
        self.run([sys.executable, self.harness / 'accounting-snapshot.py', '--pg-bin', self.args.pg_bin,
                  '--output', case / 'before.json'], case / 'before-snapshot.log')
        serve_args = [self.harness / 'run.sh', 'serve', self.args.candidate, self.args.seed, self.args.pg_bin, case]
        self.start_child('combined', serve_args, case, env)
        write_json(case / 'ready.json', self.wait_ready('combined',56563))
        self.run([sys.executable, self.harness / 'status-snapshot.py', '--fixture', case / 'fixture.private.json',
                  '--output', case / 'status-before.json'], case / 'status-before.log')
        print(f'Starting estimate {estimate}: 60 s, hot 10000 RPM + control 60 RPM, 10% 2 s streams and 1 stat/s', flush=True)
        self.run([self.harness / 'run-phase.sh', self.repo, case / 'fixture.private.json', case / 'phase60', '60', '2', 'on'],
                 case / 'phase.log', env=env, timeout=180)
        self.run([sys.executable, self.harness / 'status-snapshot.py', '--fixture', case / 'fixture.private.json',
                  '--output', case / 'status-after60.json', '--wait-drain'], case / 'status-after60.log')
        self.stop_child('combined')
        self.run([sys.executable, self.harness / 'accounting-snapshot.py', '--pg-bin', self.args.pg_bin,
                  '--output', case / 'after60.json'], case / 'after-snapshot.log')
        logs = self.sql('COPY (SELECT id,request_id,user_id,token_id,quota FROM logs WHERE user_id IN (5301,5302) AND type=2 ORDER BY id) TO STDOUT WITH (FORMAT CSV, HEADER TRUE);')
        (case / 'after60.logs.csv.gz').write_bytes(gzip.compress((logs + '\n').encode(), compresslevel=6, mtime=0))
        queues = {}
        for name, command in [('stream_length',['XLEN','newapi:speed:settle:pending']),
                              ('pending',['XPENDING','newapi:speed:settle:pending','settle-workers']),
                              ('dead_letters',['XLEN','newapi:speed:settle:pending:dead'])]:
            value = subprocess.check_output([str(self.args.redis_bin / 'redis-cli'), '-h', '127.0.0.1', '-p', '56562', '--json', *command], env=self.environment, text=True)
            queues[name] = json.loads(value)
        queues['passed'] = queues['stream_length'] == queues['dead_letters'] == 0 and queues['pending'][0] == 0
        write_json(case / 'redis-validation.json', queues)
        self.run([sys.executable, Path(__file__).with_name('reconcile-estimates.py'), '--repo', self.repo,
                  '--directory', case, '--estimate', str(estimate)], case / 'reconcile.log')
        report = json.loads((case / 'reconciliation.json').read_text())
        self.run([sys.executable, self.harness / 'archive-evidence.py', case], case / 'compression.log')
        self.stop_fixture()
        if not queues['passed']:
            raise RuntimeError('Redis did not drain')
        print('Estimate ' + str(estimate) + ' passed per-request reconciliation and queue drain', flush=True)
        return report

    def close(self):
        failures = []
        for name in list(self.children):
            try:
                self.stop_child(name)
            except Exception as error:
                failures.append(str(error))
        try:
            self.stop_fixture()
        except Exception as error:
            failures.append(str(error))
        return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for argument in ('repo','candidate','baseline','seed','pg-bin','redis-bin','output'):
        parser.add_argument('--' + argument, type=Path, required=True)
    parser.add_argument('--section', choices=('all','upgrade','estimate-4096','estimate-131072'), default='all')
    args = parser.parse_args()
    def terminate(signum, frame):
        raise RuntimeError('Integration supervisor received SIGTERM')
    signal.signal(signal.SIGTERM, terminate)
    os.umask(0o077)
    soft, hard = resource.getrlimit(resource.RLIMIT_NOFILE)
    resource.setrlimit(resource.RLIMIT_NOFILE, (min(65536, hard) if hard != resource.RLIM_INFINITY else 65536, hard))
    integration = Integration(args)
    write_json(integration.root / 'limits.json', {'open_files_soft': resource.getrlimit(resource.RLIMIT_NOFILE)[0],
               'gomaxprocs': 4, 'gateway_sql_pool': 50, 'gateway_log_pool': 8, 'rpm_hot': 10000,
               'rpm_control': 60, 'phase_seconds': 60, 'stream_fraction': .1, 'stream_seconds': 2,
               'request_max_tokens': 131072, 'stat_requests_per_second': 1})
    result = {'passed': False}
    code = 1
    try:
        result['section'] = args.section
        if args.section in ('all','upgrade'):
            result['upgrade'] = integration.migrate_and_split()
        values = (4096, 131072) if args.section == 'all' else (() if args.section == 'upgrade' else (int(args.section.removeprefix('estimate-')),))
        result['estimates'] = {str(value): integration.performance(value) for value in values}
        result['passed'] = True
        code = 0
    except Exception as error:
        result['error'] = type(error).__name__ + ': ' + str(error)
        print(result['error'], flush=True)
    finally:
        result['cleanup_failures'] = integration.close()
        if result['cleanup_failures']:
            result['passed'] = False
            code = 1
        write_json(integration.root / 'integration.json', result)
    return code


if __name__ == '__main__':
    raise SystemExit(main())
