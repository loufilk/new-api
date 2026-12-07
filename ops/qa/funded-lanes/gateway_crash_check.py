#!/usr/bin/env python3
"""Read-only evidence for the pinned 12-arrival gateway SIGKILL/90-second-lease diagnosis.

Import capture_after_kill(infra_path) immediately after confirmed SIGKILL and before
restart. It returns the snapshot; the runner preserves it as gateway-crash-after-kill.json.
The drain subcommand waits for genuine completed usage/projection jobs while retaining
the original ambiguous holds. The verify subcommand reads exported files only.
"""
import argparse
from collections import Counter, defaultdict
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from urllib.parse import urlsplit

sys.dont_write_bytecode = True
BASE = Path(__file__).resolve().parent
SOURCE = BASE.parents[2]
sys.path.insert(0, str(BASE))
from common import (ATTEMPT, MARKER, REQUEST, argv_fingerprint, read_json, read_rows, require,
    sha256, strict_json, valid_number, validate_service_identity, write_json)
import provenance as candidate_provenance
from reconcile import indexed, integer, verify_projection
from importlib import import_module

AFTER = import_module('export').AFTER
AMBIGUOUS = {'lane_dispatched_v1', 'lane_unknown_v1'}
SETTLED = 'lane_settled_v1'
REFUNDED = 'lane_refunded_v1'
IDENTITY = ('request_id', 'user_id', 'token_id', 'token_fingerprint', 'source',
    'pre_consumed', 'source_held', 'token_held', 'paid', 'bonus', 'reward',
    'lane_id_v1', 'lane_epoch_v1', 'lane_generation_v1', 'lane_quote_v1',
    'lane_token_revision_v1', 'lane_user_auth_version_v1', 'lane_user_revision_v1')
GRANT_IDENTITY = ('lane_id', 'funding_epoch', 'holder_generation', 'user_id', 'token_id',
    'token_fingerprint', 'token_revision', 'user_auth_version', 'user_revision')
CAPTURE_TABLES = ('owners', 'grants', 'settlements', 'cancellations', 'usage-evidence',
    'lane-applied', 'lane-pending', 'lane-log-pending', 'outbox')
FINANCIAL = (*AFTER, 'wallets-before', 'wallets-after', 'tokens-before', 'tokens-after',
    'ch-current', 'ch-raw', 'ch-conflicts')
DIAGNOSTIC_ARTIFACTS = tuple('ops/qa/funded-lanes/' + name for name in
    ('gateway_crash_runner.py', 'gateway_crash_check.py'))
PROVENANCE_IDENTITY = ('schema', 'qualification_candidate', 'source_revision', 'source_tree',
    'source_clean', 'source_status_sha256', 'binary', 'binary_sha256', 'build_settings',
    'configuration_sha256', 'go', 'harness_sha256', 'component_binaries')


def validate_configuration(config, root=None):
    require(config.get('schema') == 'funded-lanes-campaign-v1' and config.get('acceptance') is True,
        'gateway crash diagnosis requires exact clean candidate qualification')
    revision = config.get('exact_revision')
    require(isinstance(revision, str) and re.fullmatch('[0-9a-f]{40}', revision) is not None,
        'gateway crash diagnosis requires the full frozen candidate revision')
    require(Path(config['source_root']).resolve() == SOURCE,
        'diagnostic scripts must belong to the declared source checkout')
    declared_root = Path(config['root']).resolve()
    require(not declared_root.is_relative_to(SOURCE) and (root is None or declared_root == Path(root).resolve()),
        'diagnostic evidence must use its declared directory outside the source checkout')
    profile = config['profile']
    require(profile['rpm'] == 60 and profile['control_rpm'] == 0 and profile['seconds'] == 12
        and profile['stream_seconds'] == 120 and profile['headers_delay_seconds'] == 2 and profile['long_every'] == 10,
        'gateway crash profile differs from the predeclared diagnostic')
    require(config['fault'] == {'service': 'gateway', 'at_seconds': 3, 'duration_seconds': 2},
        'wrong diagnostic fault')
    require(config['initial_grant_lease_seconds'] == 90, 'wrong initial lease plan')
    require(len(config['drain']) == 1, 'unknown owners must retain funded escrow')
    argv = [value.replace('{ROOT}', str(declared_root)).replace('{SOURCE_ROOT}', str(SOURCE))
        for value in config['drain'][0]['argv']]
    require(len(argv) == 7 and Path(argv[0]).is_absolute()
        and Path(argv[1]).resolve() == BASE / 'gateway_crash_check.py'
        and argv[2:6] == ['drain', '--infra', str(declared_root / 'fixture-infra.private.json'), '--timeout-seconds']
        and argv[6].isdigit() and 1 <= int(argv[6]) <= 300,
        'diagnostic drain must use the original-hold checker without closing grants')
    require(not config.get('external_diagnostic_artifacts'),
        'repository diagnostics must use tracked source rather than external script copies')
    return revision


def capture_candidate(config, config_path):
    """Read actual clean git/build/file identity, not a revision asserted by a report."""
    revision = validate_configuration(config)
    observed = candidate_provenance.capture(config, config_path)
    require(observed['source_revision'] == observed['build_settings']['vcs.revision'] == revision
        and observed['source_clean'] is True and observed['qualification_candidate'] is True,
        'diagnosis did not use its actual frozen clean candidate')
    require(set(observed['component_binaries']) == {'exporter', 'projector', 'seed'},
        'missing same-candidate analytical or seed component provenance')
    require(all(name in observed['harness_sha256'] for name in DIAGNOSTIC_ARTIFACTS),
        'diagnostic runner/checker must be tracked in the frozen candidate')
    return observed


def require_same_candidate(recorded, observed):
    require(all(recorded.get(field) == observed.get(field) for field in PROVENANCE_IDENTITY),
        'actual candidate/source/build/config differs from its original provenance')


def row_file(root, name):
    found = [path for path in (root / (name + '.jsonl.gz'), root / (name + '.jsonl')) if path.is_file()]
    require(len(found) == 1, 'missing or ambiguous raw export: ' + name)
    return found[0]


def load_infra(path):
    path = Path(path).resolve()
    infra = read_json(path)
    require(infra.get('schema') == 'funded-lanes-fixture-v1' and infra.get('synthetic_only') is True,
        'only the owned synthetic fixture is permitted')
    root = Path(infra['root']).resolve()
    require(path == root / 'fixture-infra.private.json',
        'unexpected diagnostic root or infra path')
    validate_configuration(read_json(root / 'campaign.private.json'), root)
    require(re.fullmatch('[0-9a-f]{12}', infra['fixture_id']) is not None, 'invalid fixture identity')
    url = urlsplit(infra['pg_dsn'])
    require(url.scheme in ('postgres', 'postgresql') and url.hostname == '127.0.0.1'
        and url.path == '/funded_lanes' and url.port is not None, 'PG must be the owned loopback fixture')
    return infra


def read_snapshot(infra, include_capture=True):
    """One bounded REPEATABLE READ READ ONLY transaction; never updates a row or clock."""
    started_counter, started_wall = time.perf_counter(), time.time()
    queries = {'identity': "SELECT system_identifier::text,(SELECT oid::text FROM pg_database WHERE datname=current_database()) AS database_oid FROM pg_control_system()"}
    if include_capture:
        queries.update({name: AFTER[name] for name in CAPTURE_TABLES})
    queries['status'] = """SELECT extract(epoch FROM clock_timestamp())::double precision AS database_wall,
      (SELECT count(*) FROM billing_finalizations) AS owners,
      (SELECT count(*) FROM billing_finalizations WHERE source<>'lane_paid_v1' OR state NOT IN
        ('lane_settled_v1','lane_refunded_v1','lane_dispatched_v1','lane_unknown_v1')) AS unexpected_owners,
      (SELECT count(*) FROM billing_finalizations WHERE state IN ('lane_dispatched_v1','lane_unknown_v1')) AS ambiguous,
      (SELECT count(*) FROM billing_finalizations WHERE state='lane_settled_v1') AS settled,
      (SELECT count(*) FROM billing_finalizations o WHERE state='lane_settled_v1' AND
        (next_retry_at<>0 OR settlement_log_retry_at<>0 OR NOT EXISTS
          (SELECT 1 FROM logs l WHERE l.request_id=o.request_id AND l.type=2 AND l.quota=o.actual_quota))) AS unsettled_display,
      (SELECT count(*) FROM billing_lane_projection_pending_v1) AS lane_statistics_pending,
      (SELECT count(*) FROM billing_lane_log_pending_v1) AS lane_log_pending,
      (SELECT count(*) FROM billing_lane_log_pending_v1 WHERE next_retry_at=0) AS lane_log_parked,
      (SELECT count(*) FROM billing_projection_events WHERE delivered_at=0) AS projection_pending,
      (SELECT count(*) FROM billing_projection_events e WHERE NOT EXISTS
        (SELECT 1 FROM billing_projection_deliveries d WHERE d.request_id=e.request_id AND d.delivered_at>0)) AS export_pending,
      (SELECT count(*) FROM billing_lane_returns_v1) AS unused_returns,
      (SELECT count(*) FROM billing_lane_used_returns_v1) AS used_returns,
      (SELECT max(lease_expires_at) FROM billing_lane_grants_v1) AS latest_original_lease"""
    sql = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL statement_timeout='5s'; SET LOCAL lock_timeout='500ms';\n"
    sql += '\n'.join("SELECT json_build_object('table','" + name + "','row',row_to_json(t)) FROM (" + query + ")t LIMIT 129;"
        for name, query in queries.items())
    sql += '\nCOMMIT;'
    env = {**os.environ, 'LD_LIBRARY_PATH': infra['pg_lib_dir'], 'PGCONNECT_TIMEOUT': '3'}
    try:
        result = subprocess.run([str(Path(infra['pg_bin_dir']) / 'psql'), infra['pg_dsn'], '-XqAt', '-v',
            'ON_ERROR_STOP=1', '-c', sql], env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=15)
    except subprocess.TimeoutExpired:
        raise ValueError('owned read-only PG snapshot exceeded its 15-second deadline') from None
    require(result.returncode == 0, 'owned read-only PG snapshot failed')
    require(len(result.stdout) <= 2 * 1024 * 1024, 'read-only snapshot exceeded the diagnostic evidence bound')
    rows = {name: [] for name in queries}
    for line in result.stdout.splitlines():
        record = strict_json(line)
        require(record['table'] in rows, 'unexpected snapshot table')
        rows[record['table']].append(record['row'])
    require(all(len(value) <= 128 for value in rows.values()), 'diagnostic snapshot exceeds its row budget')
    require(rows.pop('identity') == [infra['pg_identity']], 'PG instance/database identity changed')
    status = rows.pop('status')
    require(len(status) == 1, 'missing original PG clock/status observation')
    return {'schema': 'funded-lanes-gateway-crash-snapshot-v1', 'fixture_id': infra['fixture_id'],
        'pg_identity': infra['pg_identity'], 'started_counter': started_counter, 'started_wall': started_wall,
        'finished_counter': time.perf_counter(), 'finished_wall': time.time(), 'status': status[0], 'tables': rows}


def capture_after_kill(infra_path):
    """Return the original post-SIGKILL/pre-restart rows; the runner owns file persistence."""
    result = read_snapshot(load_infra(infra_path))
    owners = indexed(result['tables']['owners'])
    require(0 < len(owners) <= 12 and len(result['tables']['grants']) == 2, 'unexpected original crash snapshot size')
    cohort = sorted(key[0] for key, owner in owners.items() if owner['state'] in AMBIGUOUS)
    require(cohort, 'SIGKILL did not retain a dispatched original cohort')
    result['original_ambiguous_request_ids'] = cohort
    verify_grant_inventory(result['tables'])
    return result


def verify_grant_inventory(tables):
    """Conserve the liabilities at this actual snapshot, including transitional owners."""
    owners = indexed(tables['owners'])
    grants = indexed(tables['grants'], ('lane_id', 'funding_epoch'))
    events = indexed(tables['settlements'])
    require(len(grants) == 2, 'snapshot does not contain both original grants')
    held, opened, spent, event_spent = Counter(), Counter(), Counter(), Counter()
    settled_ids = set()
    for key, owner in owners.items():
        group = (owner['lane_id_v1'], owner['lane_epoch_v1'])
        require(owner['source'] == 'lane_paid_v1' and group in grants
            and owner['lane_generation_v1'] == grants[group]['holder_generation'],
            'snapshot owner is not bound to an original grant')
        if owner['state'] == SETTLED:
            settled_ids.add(key)
            spent[group] += integer(owner['actual_quota'])
        elif owner['state'] != REFUNDED:
            held[group] += integer(owner['source_held'], 1)
            opened[group] += 1
    require(events.keys() == settled_ids, 'snapshot settled owner/event IDs differ')
    for key, event in events.items():
        group = (event['lane_id'], event['funding_epoch'])
        owner = owners[key]
        require(group == (owner['lane_id_v1'], owner['lane_epoch_v1'])
            and event['actual_quota'] == owner['actual_quota'], 'snapshot settlement changed its original owner/amount')
        event_spent[group] += integer(event['actual_quota'])
    for group, grant in grants.items():
        for field in ('paid_available', 'key_available', 'held', 'spent', 'paid_returned', 'key_returned',
                'paid_budget', 'key_budget', 'open_requests'):
            integer(grant[field])
        require(grant['phase'] == 'open' and grant['paid_returned'] == grant['key_returned'] == 0,
            'snapshot grant was stopped or returned')
        require(grant['held'] == held[group] and grant['open_requests'] == opened[group]
            and grant['spent'] == spent[group] == event_spent[group],
            'snapshot original owner inventory does not equal its actual held/open/spent liabilities')
        require(grant['paid_available'] + grant['held'] + grant['spent'] + grant['paid_returned'] == grant['paid_budget']
            and grant['key_available'] + grant['held'] + grant['spent'] + grant['key_returned'] == grant['key_budget'],
            'snapshot paid/Key grant conservation failed')


def verify_cohort(snapshot, owners, tables):
    verify_grant_inventory(snapshot['tables'])
    verify_grant_inventory(tables)
    original = indexed(snapshot['tables']['owners'])
    cohort = set(snapshot['original_ambiguous_request_ids'])
    require(cohort == {key[0] for key, row in original.items() if row['state'] in AMBIGUOUS},
        'saved cohort does not equal the original durable dispatched/unknown set')
    for key, old in original.items():
        require(key in owners and all(owners[key][field] == old[field] for field in IDENTITY),
            'original owner/Key/grant/quote identity changed: ' + key[0])
    for rid in cohort:
        old, owner = original[(rid,)], owners[(rid,)]
        require(owner['state'] in AMBIGUOUS and owner['actual_quota'] == old['actual_quota'] == 0,
            'ambiguous original owner was charged or refunded: ' + rid)
        require(integer(owner['source_held'], 1) == old['source_held'] == owner['token_held']
            == owner['pre_consumed'] == owner['paid'], 'original ambiguous hold changed: ' + rid)
        for name in ('settlements', 'cancellations', 'usage-evidence', 'lane-applied', 'lane-pending', 'lane-log-pending', 'outbox'):
            require(not any(row['request_id'] == rid for row in tables[name]),
                'ambiguous original ID acquired unauthorized evidence/job: ' + name + ':' + rid)
            require(not any(row['request_id'] == rid for row in snapshot['tables'][name]),
                'captured ambiguous ID already contradicted its original state: ' + name + ':' + rid)
    return cohort


def drain(infra_path, timeout_seconds):
    require(1 <= timeout_seconds <= 300, 'drain timeout must be bounded to 1..300 seconds')
    infra = load_infra(infra_path)
    root = Path(infra['root'])
    original = read_json(root / 'gateway-crash-after-kill.json')
    require(original['fixture_id'] == infra['fixture_id'] and original['pg_identity'] == infra['pg_identity'],
        'original crash cohort belongs to a different fixture')
    deadline, samples = time.monotonic() + timeout_seconds, []
    pending = ('unexpected_owners', 'unsettled_display', 'lane_statistics_pending', 'lane_log_pending',
        'projection_pending', 'export_pending')
    while True:
        snapshot = read_snapshot(infra)
        verify_cohort(original, indexed(snapshot['tables']['owners']), snapshot['tables'])
        row = snapshot['status']
        row.update(observed_counter=snapshot['finished_counter'], observed_wall=snapshot['finished_wall'])
        samples.append(row)
        write_json(root / 'gateway-crash-drain-observations.json', samples)
        require(row['unused_returns'] == row['used_returns'] == row['lane_log_parked'] == 0,
            'a grant was returned or a real log correction was parked')
        if (row['settled'] > 0 and row['ambiguous'] > 0 and not any(row[key] for key in pending)
                and row['database_wall'] > row['latest_original_lease']):
            write_json(root / 'gateway-crash-drained.json', snapshot)
            return row
        require(time.monotonic() < deadline, 'genuine settlement/projection work or natural original lease did not drain in time')
        time.sleep(1)


def quote_of(owner):
    value = owner['lane_quote_v1']
    quote = strict_json(value) if isinstance(value, str) else value
    raw = quote['outbound_digest']
    require(isinstance(raw, list) and len(raw) == 32 and all(type(x) is int and 0 <= x <= 255 for x in raw),
        'frozen owner quote lacks the original outbound SHA-256')
    return quote, bytes(raw).hex()


def verify_processes(root, clock, snapshot, provenance):
    fault = read_json(root / 'fault.json')
    history = read_json(root / 'processes.json')
    config = read_json(root / 'campaign.private.json')
    fixture = read_json(root / 'fixture.private.json')
    declared = [row for row in config['services'] if row['name'] == 'gateway']
    require(len(declared) == 1 and declared[0].get('candidate') is True,
        'gateway fault has no unique original candidate command')
    endpoint = urlsplit(fixture['base_url'])
    require(endpoint.scheme == 'http' and endpoint.hostname == '127.0.0.1' and endpoint.port is not None,
        'gateway command is not bound to its owned listener')
    replacements = {'ROOT': str(root), 'SOURCE_ROOT': config['source_root'],
        'CANDIDATE': config['candidate_binary'], 'GATEWAY_PORT': str(endpoint.port)}
    argv = list(declared[0]['argv'])
    for key, value in replacements.items():
        argv = [part.replace('{' + key + '}', value) for part in argv]
    require(not any(re.search(r'\{[A-Z_]+\}', part) for part in argv),
        'gateway command has an unbound original argument')
    command_hash = argv_fingerprint(argv)
    require(fault['schema'] == 'funded-lanes-owned-fault-v1' and fault['service'] == 'gateway'
        and fault['load_clock'] == clock and fault['plan']['service'] == 'gateway'
        and fault['plan']['at_seconds'] == 3 and fault['plan']['duration_seconds'] == 2,
        'actual gateway fault does not match the declared t3 / 2-second plan')
    old, new = fault['killed'], fault['restarted']
    require(old['name'] == new['name'] == 'gateway' and old['pid'] != new['pid']
        and old['start_ticks'] < new['start_ticks'] and old['exit_code'] == -9
        and old['stop_signal'] == 'SIGKILL' and not old.get('forced_after_drain_deadline'),
        'gateway was not actually SIGKILLed and replaced by a new process')
    for field in ('binary_sha256', 'exe', 'spawn_argv_sha256'):
        require(old[field] == new[field], 'gateway restart changed ' + field)
    require(old['binary_sha256'] == provenance['binary_sha256']
        and old['exe'] == str(Path(config['candidate_binary']).resolve())
        and old['spawn_argv_sha256'] == command_hash, 'gateway fault used another binary or original command')
    require(len([row for row in history if row['name'] == 'gateway']) == 2,
        'gateway fault observed an unexpected additional process generation')
    for process in (old, new):
        ready = process.get('ready_identity')
        validate_service_identity(process, ready)
        require(valid_number(ready.get('observed_counter'))
            and process['started_counter'] <= ready['observed_counter'] == process['ready_counter'],
            'gateway fault lacks its original post-readiness command observation')
        matches = [row for row in history if row['pid'] == process['pid'] and row['start_ticks'] == process['start_ticks']]
        require(len(matches) == 1 and all(matches[0][field] == process[field]
            for field in ('binary_sha256', 'exe', 'cmdline_sha256', 'cmdline_bytes', 'spawn_argv_sha256',
                'ready_identity', 'started_counter', 'ready_counter')),
            'fault process identity is missing from the original process history')
    old_history = next(row for row in history if row['pid'] == old['pid'] and row['start_ticks'] == old['start_ticks'])
    presignal = old.get('pre_signal_identity')
    validate_service_identity(old, presignal)
    require(valid_number(presignal.get('observed_counter'))
        and old['ready_counter'] <= presignal['observed_counter'] <= old['stop_requested_counter']
        and old_history.get('pre_signal_identity') == presignal,
        'gateway fault lacks its actual command observation before SIGKILL')
    require(all(old_history[field] == old[field] for field in
        ('exit_code', 'stop_signal', 'stop_requested_counter', 'stopped_counter')),
        'actual process exit history contradicts the claimed SIGKILL')
    require(old['stopped_counter'] >= old['stop_requested_counter'] >= clock['started_counter'] + 3
        and old['stop_requested_counter'] < clock['started_counter'] + 4,
        'actual SIGKILL missed its predeclared arrival-clock window')
    require(old['stopped_counter'] <= snapshot['started_counter'] <= snapshot['finished_counter'] < new['started_counter']
        and new['started_counter'] - old['stopped_counter'] >= 2
        and new['started_counter'] <= new['ready_counter'] < clock['started_counter'] + 10,
        'original cohort was not captured between actual process exit and timely restart')
    return fault


def verify_grants(root, fixture, data, snapshot):
    grants = indexed(data['grants'], ('lane_id', 'funding_epoch'))
    transfers = indexed(data['funding-transfers'], ('lane_id', 'funding_epoch'))
    captured = indexed(snapshot['tables']['grants'], ('lane_id', 'funding_epoch'))
    commands = read_json(root / 'grant-commands.json')
    receipts = read_json(root / 'fund-receipts.json')
    plan = read_json(root / 'gateway-crash-lease-plan.json')
    require(plan['schema'] == 'funded-lanes-initial-lease-plan-v1' and plan['duration_seconds'] == 90
        and plan['observed_before_wall'] <= plan['observed_after_wall']
        and int(plan['observed_before_wall']) + 90 <= plan['lease_expires_at'] <= int(plan['observed_after_wall']) + 90,
        'initial short lease was not an explicit real-clock 90-second plan')
    require(plan['commands_after'] == commands and sha256(root / 'grant-commands.json') == plan['grant_commands_after_sha256'],
        'original submitted fund commands differ from the precommitted short-lease plan')
    before_wire = (json.dumps(plan['commands_before'], sort_keys=True, indent=2, allow_nan=False) + '\n').encode()
    require(hashlib.sha256(before_wire).hexdigest() == plan['grant_commands_before_sha256'],
        'original pre-fund command evidence is incomplete')
    require(len(plan['commands_before']) == len(commands), 'initial lease planning changed the grant set')
    for old, new in zip(plan['commands_before'], commands):
        require({**old, 'lease_expires_at': plan['lease_expires_at']} == new,
            'initial short-lease plan changed a field other than the unfunded initial lease')
    require(len(commands) == len(receipts) == len(grants) == 2 and grants.keys() == transfers.keys() == captured.keys(),
        'two original funded grants/transfers/receipts are not exact')
    require(data['returns'] == data['used-returns'] == [], 'an original grant was closed or returned during the crash diagnosis')
    for command, receipt in zip(commands, receipts):
        ref = command['grant']
        key = (ref['lane_id'], ref['epoch'])
        grant, transfer = grants[key], transfers[key]
        require(command['action'] == 'fund' and receipt['schema'] == 'funded-lane-maintenance-v1'
            and receipt['action'] == 'fund' and receipt['result']['Committed'] is True
            and receipt['result']['Replayed'] is False, 'missing original committed fund receipt')
        result = receipt['result']
        for command_field, receipt_field in (('lane_id', 'LaneID'), ('epoch', 'Epoch'), ('generation', 'Generation'),
                ('user_id', 'UserID'), ('token_id', 'TokenID'), ('token_revision', 'TokenRevision'),
                ('user_auth_version', 'UserAuthVersion'), ('user_revision', 'UserRevision')):
            require(result['Grant'][receipt_field] == ref[command_field], 'committed fund receipt changed the original grant binding')
        require(command['transfer_id'] == result['FundingTransferID'] == grant['funding_transfer_id'] == transfer['transfer_id'],
            'funding transfer identity changed')
        require(command['lease_expires_at'] == result['LeaseExpiresAt'] == transfer['initial_lease_expires_at']
            == grant['lease_expires_at'] == captured[key]['lease_expires_at'], 'original grant lease was renewed or rewritten')
        require(command['quota'] == result['PaidBudget'] == result['KeyBudget']
            == transfer['amount'] == grant['paid_budget'] == grant['key_budget'], 'original funding amount changed')
        for field in GRANT_IDENTITY:
            require(transfer[field] == grant[field] == captured[key][field], 'grant source identity changed: ' + field)
        for field in ('user_id', 'token_id', 'token_fingerprint', 'token_revision', 'user_auth_version', 'user_revision'):
            require(grant[field] == ref[field] == fixture['keys']['hot'][field], 'grant changed original hot account/Key')
        require(grant['holder_generation'] == ref['generation'] and grant['phase'] == 'open'
            and grant['paid_returned'] == grant['key_returned'] == 0, 'original grant was stopped, replaced, or refunded')
    return grants, transfers


def verify_financial(root, fixture, clients, mocks, data, snapshot, fault):
    owners = indexed(data['owners'])
    require(owners and len(owners) <= 12, 'missing or excess durable original owners')
    cohort = verify_cohort(snapshot, owners, data)
    grants, transfers = verify_grants(root, fixture, data, snapshot)
    client_by_marker = {key[0]: row for key, row in indexed(clients, ('fixture_id',)).items()}
    mock_by_marker = {key[0]: row for key, row in indexed(mocks, ('fixture_id',)).items()}
    mock_by_digest = {key[0]: row for key, row in indexed(mocks, ('request_body_sha256',)).items()}
    indexed(mocks, ('upstream_attempt_id',))
    client_by_rid = {key[0]: row for key, row in indexed([row for row in clients if row.get('request_id')]).items()}
    evidence, events, applied, cancels = (indexed(data[name]) for name in
        ('usage-evidence', 'settlements', 'lane-applied', 'cancellations'))
    usage = indexed([row for row in data['usage'] if row['type'] == 2])
    require(not data['lane-pending'] and not data['lane-log-pending'], 'statistics/log jobs remain after genuine drain')
    mapped, settled, cancelled, unknown = {}, {}, {}, {}
    held_by_grant, spent_by_grant, open_by_grant = Counter(), Counter(), Counter()
    total_fields = ('lane_id', 'funding_epoch', 'holder_generation', 'user_id', 'token_id', 'channel_id')
    totals = defaultdict(lambda: [0, 0, 0, 0, 0])
    for key, owner in owners.items():
        rid = key[0]
        require(isinstance(rid, str) and REQUEST.fullmatch(rid) is not None, 'invalid durable request ID')
        require(owner['source'] == 'lane_paid_v1' and owner['state'] in {*AMBIGUOUS, SETTLED, REFUNDED},
            'owner used a foreign source or an unexplained state')
        grant_key = (owner['lane_id_v1'], owner['lane_epoch_v1'])
        grant = grants[grant_key]
        identity = fixture['keys']['hot']
        require(owner['lane_generation_v1'] == grant['holder_generation']
            and all(owner[field] == grant[field] == identity[field] for field in ('user_id', 'token_id', 'token_fingerprint')),
            'owner changed its exact original grant or Key')
        for of, gf in (('lane_token_revision_v1', 'token_revision'), ('lane_user_auth_version_v1', 'user_auth_version'),
                ('lane_user_revision_v1', 'user_revision')):
            require(owner[of] == grant[gf] == identity[gf], 'owner authorization revision changed')
        hold = integer(owner['source_held'], 1)
        require(hold == owner['paid'] == owner['pre_consumed'] == owner['token_held']
            and owner['bonus'] == owner['reward'] == 0, 'original paid/Key hold is not exact')
        quote, body_hash = quote_of(owner)
        upstream = mock_by_digest.get(body_hash)
        client = client_by_marker.get(upstream['fixture_id']) if upstream else client_by_rid.get(rid)
        require(client is not None and (not client.get('request_id') or client['request_id'] == rid),
            'owner cannot be bound to one original client via response ID or frozen wire SHA: ' + rid)
        if client.get('upstream_attempt_id'):
            require(upstream is not None and client['upstream_attempt_id'] == upstream['upstream_attempt_id'],
                'known client attempt ID differs from its frozen-body matched provider attempt')
        marker = client['fixture_id']
        require(marker not in mapped, 'one arrival acquired multiple durable owner identities')
        mapped[marker] = rid
        require(client['account'] == 'hot' and quote['output_limit'] == client['requested_max_tokens'] == identity['max_tokens'],
            'owner quote changed the original output reservation')
        actual = integer(owner['actual_quota'])
        if owner['state'] in AMBIGUOUS:
            require(rid in cohort and actual == 0 and client['outcome'] != 'success' and upstream is not None,
                'ambiguous owner lacks its original killed dispatched cohort')
            require(key not in evidence and key not in events and key not in cancels and key not in applied
                and (key not in usage or usage[key]['quota'] == 0), 'ambiguous owner acquired an unauthorized charge')
            unknown[key] = owner
            held_by_grant[grant_key] += hold
            open_by_grant[grant_key] += 1
        elif owner['state'] == REFUNDED:
            require(upstream is None and marker not in mock_by_marker and actual == 0 and key in cancels
                and key not in events and key not in evidence and key not in applied and key not in usage
                and client['outcome'] != 'success', 'only exact never-dispatched cancellation can return a request hold')
            cancel = cancels[key]
            require(cancel['lane_id'] == grant_key[0] and cancel['funding_epoch'] == grant_key[1]
                and cancel['holder_generation'] == grant['holder_generation'] and cancel['user_id'] == owner['user_id']
                and cancel['token_id'] == owner['token_id'] and cancel['reserved_quota'] == hold,
                'cancellation changed original owner/grant/reservation identity')
            require(cancel['paid_available_after'] == cancel['paid_available_before'] + hold
                and cancel['key_available_after'] == cancel['key_available_before'] + hold
                and cancel['held_after'] == cancel['held_before'] - hold
                and cancel['spent_after'] == cancel['spent_before'] and cancel['open_after'] == cancel['open_before'] - 1,
                'never-dispatched cancellation does not exactly return only its original hold')
            cancelled[key] = owner
        else:
            require(actual == integer(fixture['pricing']['actual_quota'], 1) == 14 and hold >= actual
                and owner['next_retry_at'] == owner['settlement_log_retry_at'] == 0,
                'settled charge is not the original independently priced 128+16-token request')
            require(upstream is not None and upstream['terminal'] is True and key in usage and key in events
                and key in evidence and key in applied and key not in cancels, 'settled original evidence chain is incomplete')
            require(upstream['requested_max_tokens'] == quote['output_limit'] and ATTEMPT.fullmatch(upstream['upstream_attempt_id']),
                'upstream changed the original output limit or attempt identity')
            log, event, proof = usage[key], events[key], evidence[key]
            require(log['upstream_request_id'] == upstream['upstream_attempt_id']
                and (client['outcome'] != 'success' or client['upstream_attempt_id'] == upstream['upstream_attempt_id']),
                'settled log charged a different upstream attempt')
            for field, value in (('user_id', owner['user_id']), ('token_id', owner['token_id']),
                ('channel_id', fixture['channel_id']), ('quota', actual), ('prompt_tokens', 128), ('completion_tokens', 16)):
                require(log[field] == value, 'settled usage identity/amount mismatch: ' + field)
            extra = strict_json(log['other']) if isinstance(log['other'], str) else log['other']
            require(extra['billing_source'] == 'lane_paid_v1', 'usage log retained a different billing source')
            for field, value in (('lane_id', grant_key[0]), ('funding_epoch', grant_key[1]),
                ('holder_generation', grant['holder_generation']), ('user_id', owner['user_id']), ('token_id', owner['token_id']),
                ('channel_id', fixture['channel_id']), ('actual_quota', actual), ('reserved_quota', hold),
                ('prompt_tokens', 128), ('completion_tokens', 16), ('total_tokens', 144)):
                require(event[field] == value, 'immutable settlement event differs from original owner: ' + field)
            require(proof['outbound_digest'] == body_hash and proof['quote_digest'] == event['quote_digest']
                and proof['rounded_quota_decimal'] == str(actual) and proof['review_reason'] == ''
                and proof['reserved_quota'] == hold and (proof['prompt_tokens'], proof['completion_tokens'], proof['total_tokens']) == (128, 16, 144),
                'durable usage does not bind the exact original quote/body/amount')
            require(event['paid_available_after'] == event['paid_available_before'] + hold - actual
                and event['key_available_after'] == event['key_available_before'] + hold - actual
                and event['held_after'] == event['held_before'] - hold
                and event['spent_after'] == event['spent_before'] + actual
                and event['open_after'] == event['open_before'] - 1, 'settlement grant transition does not conserve')
            require(all(applied[key][field] == event[field] for field in
                (*total_fields, 'actual_quota', 'prompt_tokens', 'completion_tokens', 'total_tokens')),
                'statistics applied tuple differs from its original settlement')
            total = totals[tuple(event[field] for field in total_fields)]
            for n, value in enumerate((1, actual, 128, 16, 144)):
                total[n] += value
            settled[key] = owner
            spent_by_grant[grant_key] += actual
    require({key[0] for key in unknown} == cohort, 'original ambiguous cohort changed or acquired a replacement ID')
    require(all(row['quota'] == 0 for row in data['usage'] if row['request_id'] in cohort),
        'an original ambiguous ID acquired a positive quota log')
    require(events.keys() == evidence.keys() == applied.keys() == settled.keys() and cancels.keys() == cancelled.keys(),
        'durable per-request events contain missing or orphan original IDs')
    require({key for key, row in usage.items() if row['quota'] > 0} == settled.keys(), 'positive usage contains an orphan charge')
    require(set(mock_by_marker) <= set(mapped), 'an actual provider attempt lacks its original durable financial owner')
    require(all((row['request_id'],) in settled for row in clients if row['outcome'] == 'success'),
        'successful post-restart request lacks a settled original owner')
    stored_totals = indexed(data['lane-totals'], total_fields)
    require(stored_totals.keys() == totals.keys(), 'lane aggregate identity differs from exact applied IDs')
    for key, values in totals.items():
        require([stored_totals[key][field] for field in ('request_count', 'total_quota', 'prompt_tokens', 'completion_tokens', 'total_tokens')] == values,
            'lane aggregate does not equal original settled events')
    for key, grant in grants.items():
        for field in ('paid_available', 'key_available', 'held', 'spent', 'paid_returned', 'key_returned', 'paid_budget', 'key_budget', 'open_requests'):
            integer(grant[field])
        require(grant['held'] == held_by_grant[key] and grant['open_requests'] == open_by_grant[key]
            and grant['spent'] == spent_by_grant[key], 'grant held/open/spent differs from exact original owner inventory')
        require(grant['paid_available'] + grant['held'] + grant['spent'] + grant['paid_returned'] == grant['paid_budget']
            and grant['key_available'] + grant['held'] + grant['spent'] + grant['key_returned'] == grant['key_budget'],
            'paid or finite-Key grant conservation failed')
    verify_root_money(fixture, data, transfers, grants, sum(spent_by_grant.values()))
    return owners, {'owners': len(owners), 'settled': len(settled), 'original_ambiguous_ids': sorted(cohort),
        'retained_hold': sum(held_by_grant.values()), 'settled_quota': sum(spent_by_grant.values()),
        'never_dispatched_cancellations': len(cancelled), 'active_unreturned_grants': len(grants),
        'mock_attempts': len(mocks), 'arrival_to_original_id': dict(sorted(mapped.items()))}


def verify_root_money(fixture, data, transfers, grants, spent):
    ledger = data['ledger']
    indexed(ledger, ('ledger_id',))
    by_op = defaultdict(list)
    for row in ledger:
        by_op[row['operation_id']].append(row)
    require(len(ledger) == len(transfers) == len(by_op) == 2, 'root ledger has extra per-request debits, credits, or missing allocations')
    for transfer in transfers.values():
        rows = by_op[transfer['ledger_operation_id']]
        require(len(rows) == 1, 'original fund transfer lacks exactly one root ledger row')
        row, amount = rows[0], integer(transfer['amount'], 1)
        require(row['user_id'] == transfer['user_id'] and row['account'] == 'paid' and row['operation'] == 'debit'
            and row['delta'] == -amount and row['request_id'] == ''
            and row['reference_type'] == 'lane_allocation' and row['reference_id'] == transfer['transfer_id']
            and row['reason'] == 'lane_allocation_v1'
            and row['idempotency_key'] == 'lane:allocation:v1:' + transfer['transfer_id']
            and row['balance_before'] == transfer['paid_before'] and row['balance_after'] == transfer['paid_after'],
            'original funding ledger tuple changed')
        require(transfer['paid_after'] - transfer['paid_before'] == -amount
            and transfer['key_remaining_after'] - transfer['key_remaining_before'] == -amount,
            'original allocation wallet/Key transition does not conserve')
    before, after = (indexed(data[name], ('id',)) for name in ('wallets-before', 'wallets-after'))
    kb, ka = (indexed(data[name], ('id',)) for name in ('tokens-before', 'tokens-after'))
    require(before.keys() == after.keys() == {(v['user_id'],) for v in fixture['keys'].values()}
        and kb.keys() == ka.keys() == {(v['token_id'],) for v in fixture['keys'].values()}, 'wallet/Key snapshot identities changed')
    allocated = sum(row['amount'] for row in transfers.values())
    for account, identity in fixture['keys'].items():
        a, b = after[(identity['user_id'],)], before[(identity['user_id'],)]
        ak, bk = ka[(identity['token_id'],)], kb[(identity['token_id'],)]
        if account == 'control':
            require(a == b and ak == bk, 'zero-arrival control wallet/Key changed')
            continue
        require(b['quota_paid'] - a['quota_paid'] == b['quota'] - a['quota'] == allocated
            and a['used_quota'] - b['used_quota'] == spent and a['quota_bonus'] == b['quota_bonus'] == 0
            and a['quota_reward'] == b['quota_reward'] == 0, 'root hot wallet does not match its original funded escrow')
        require(bk['remain_quota'] - ak['remain_quota'] == allocated and ak['used_quota'] - bk['used_quota'] == spent
            and ak['user_id'] == bk['user_id'] == identity['user_id'], 'root finite Key does not match original funded escrow')
        require(a['quota_paid'] + sum(g['paid_available'] + g['held'] + g['spent'] for g in grants.values()) == b['quota_paid']
            and ak['remain_quota'] + sum(g['key_available'] + g['held'] + g['spent'] for g in grants.values()) == bk['remain_quota'],
            'combined root plus grant money does not conserve')


def verify(root):
    root = Path(root).resolve()
    infra = load_infra(root / 'fixture-infra.private.json')
    fixture = read_json(root / 'fixture.private.json')
    provenance = read_json(root / 'provenance.json')
    config = read_json(root / 'campaign.private.json')
    revision = validate_configuration(config, root)
    actual = capture_candidate(config, root / 'campaign.private.json')
    require_same_candidate(provenance, actual)
    driver = read_json(root.parent / 'gateway-crash-driver-preflight.json')
    require(driver['schema'] == 'funded-lanes-repository-diagnostic-driver-v1'
        and driver['candidate_revision'] == revision and driver['same_candidate_after_cleanup'] is True
        and driver['config_sha256'] == provenance['configuration_sha256'] == sha256(root / 'campaign.private.json')
        and driver['diagnostic_artifacts'] == {name: provenance['harness_sha256'][name] for name in DIAGNOSTIC_ARTIFACTS},
        'repository diagnostic driver/config was not pinned before execution')
    original_config = Path(driver['config_path']).resolve()
    require(original_config.parent == root.parent and sha256(original_config) == driver['config_sha256'],
        'original frozen diagnostic config changed or belongs to another evidence directory')
    for phase in ('provenance_before', 'provenance_after'):
        require_same_candidate(driver[phase], actual)
        require(driver[phase]['actual_runner_pid'] == provenance['actual_runner_pid'] > 0,
            'driver lifecycle belongs to a different actual runner')
    require(read_json(root / 'cleanup.json')['all_owned_processes_stopped'] is True,
        'diagnostic candidate lifecycle did not complete owned cleanup')
    require(fixture['fixture_id'] == infra['fixture_id'] and fixture['pg_identity'] == infra['pg_identity'], 'fixture identity changed')
    result = read_json(root / 'campaign-result.json')
    require(result['execution_completed'] is True and result['source_revision'] == revision
        and result['binary_sha256'] == provenance['binary_sha256'], 'campaign did not finish with the pinned binary')
    snapshot = read_json(root / 'gateway-crash-after-kill.json')
    drained = read_json(root / 'gateway-crash-drained.json')
    require(driver['observed_before_wall'] < snapshot['started_wall'] < drained['finished_wall']
        < driver['observed_after_wall'], 'cohort/drain evidence is outside the pinned driver lifecycle')
    for saved in (snapshot, drained):
        require(saved['schema'] == 'funded-lanes-gateway-crash-snapshot-v1' and saved['fixture_id'] == infra['fixture_id']
            and saved['pg_identity'] == infra['pg_identity'], 'snapshot belongs to another fixture/PG instance')
    clock = read_json(root / 'load/load-clock.json')
    summary = read_json(root / 'load/load-summary.json')
    require(clock['fixture_id'] == fixture['fixture_id'] and clock['planned'] == {'hot': 12, 'control': 0}
        and clock['rpm'] == 60 and clock['control_rpm'] == 0 and clock['plateau_seconds'] == 12
        and clock['stream_seconds'] == 120 and clock['headers_delay_seconds'] == 2 and clock['long_every'] == 10,
        'diagnostic arrivals/stream/header schedule changed')
    require(summary['planned'] == clock['planned'] and summary['retry_count'] == 0 and summary['active_after_drain'] == 0
        and summary['unissued_after_stop'] == 0 and summary['interrupted'] is False, 'arrival generator retried or failed to drain')
    fault = verify_processes(root, clock, snapshot, provenance)
    clients = list(read_rows(row_file(root / 'load', 'clients'), maximum=128))
    mocks = list(read_rows(row_file(root, 'mock'), maximum=128))
    require(summary['mock_after_drain']['pid'] == clock['mock_at_start']['pid']
        and summary['mock_after_drain']['fixture_id'] == fixture['fixture_id']
        and summary['mock_after_drain']['received'] - clock['mock_at_start']['received'] == len(mocks)
        and summary['mock_after_drain']['active'] == summary['mock_after_drain']['content_streams'] == 0,
        'provider attempt export is incomplete or actual mock streams did not drain')
    require(len(clients) == 12, 'not every original planned arrival has a record')
    marker_base = 'fundedqa:' + fixture['fixture_id'] + ':' + clock['run'] + ':hot:'
    expected_markers = {marker_base + ('long' if n % 10 == 0 else 'short') + ':' + str(n) for n in range(12)}
    require({row['fixture_id'] for row in clients} == expected_markers, 'original arrival IDs are missing or replaced')
    for row in clients:
        require(row['attempt'] == 1 and row['account'] == 'hot' and row['outcome'] != 'generator_unsent',
            'diagnostic arrival was retried or never issued')
    for row in mocks:
        require(row['fixture_id'] in expected_markers and MARKER.fullmatch(row['fixture_id'])
            and ATTEMPT.fullmatch(row['upstream_attempt_id']) and row['model'] == fixture['model']
            and row['headers_delay_seconds'] == 2 and row['usage'] == {'prompt_tokens': 128, 'completion_tokens': 16, 'total_tokens': 144},
            'actual provider attempt changed the declared fixture contract')
    data = {name: list(read_rows(row_file(root / 'financial', name), maximum=128)) for name in FINANCIAL}
    for phase in ('before', 'after'):
        meta = read_json(root / 'financial' / (phase + '-snapshot.json'))
        require(meta['fixture_id'] == fixture['fixture_id'] and meta['pg_identity'] == infra['pg_identity']
            and all(meta['tables'][name] == len(data[name]) for name in meta['tables']), 'raw PG snapshot export is incomplete')
    owners, financial = verify_financial(root, fixture, clients, mocks, data, snapshot, fault)
    for row in clients:
        if row['outcome'] != 'success':
            require(row['started_counter'] < fault['restarted']['ready_counter']
                and row['started_counter'] + row['duration_ms'] / 1000 >= fault['killed']['stop_requested_counter'],
                'a request failed outside the actual gateway crash/restart interval')
    verify_cohort(snapshot, indexed(drained['tables']['owners']), drained['tables'])
    projection = verify_projection(owners, data, read_json(root / 'analytics-context.json'))
    first_marker, later_marker = marker_base + 'long:0', marker_base + 'long:10'
    by_marker = {row['fixture_id']: row for row in mocks}
    first, later = by_marker[first_marker], by_marker[later_marker]
    first_client = next(row for row in clients if row['fixture_id'] == first_marker)
    first_id = financial['arrival_to_original_id'][first_marker]
    require(first_id in financial['original_ambiguous_ids'] and first['terminal'] is False
        and first_client['request_id'] == first_id and first_client['upstream_attempt_id'] == first['upstream_attempt_id']
        and first_client['started_counter'] + first_client['first_ms'] / 1000 < fault['killed']['stop_requested_counter']
        and first['start_counter'] + first['first_ms'] / 1000 < fault['killed']['stop_requested_counter']
        < first['start_counter'] + first['duration_ms'] / 1000,
        'original long stream was not actually delivering content when SIGKILL interrupted it')
    postrestart = [row for row in clients if row['outcome'] == 'success' and row['started_counter'] >= fault['restarted']['ready_counter']]
    require(postrestart and any(row['fixture_id'] == later_marker for row in postrestart)
        and later['terminal'] is True and later['duration_ms'] - later['first_ms'] >= 120000,
        'restarted gateway did not complete a new genuine 120-second content stream')
    latest_lease = max(row['lease_expires_at'] for row in data['grants'])
    earliest_lease = min(row['lease_expires_at'] for row in data['grants'])
    require(snapshot['status']['database_wall'] < earliest_lease
        and drained['status']['database_wall'] > latest_lease
        and later['start_wall'] + later['duration_ms'] / 1000 > latest_lease,
        'original grant lease did not genuinely expire between capture and later complete usage')
    later_id = financial['arrival_to_original_id'][later_marker]
    later_outbox = next(row for row in data['outbox'] if row['request_id'] == later_id)
    require(later_outbox['settled_at'] > latest_lease, 'post-restart long request was not durably settled after original lease expiry')
    require(drained['finished_counter'] > clock['started_counter'] + 120
        and all(row['start_wall'] < earliest_lease for row in mocks), 'original hold was not observed across natural expiry after all sends')
    return {'schema': 'funded-lanes-gateway-crash-diagnostic-v1', 'accepted': True,
        'diagnostic': 'gateway_sigkill_original_holds_across_natural_grant_expiry', 'source_revision': revision,
        'binary_sha256': provenance['binary_sha256'], 'fixture_id': fixture['fixture_id'], 'pg_identity': infra['pg_identity'],
        'financial': financial, 'projection': projection, 'actual_kill_after_start_seconds': fault['killed']['stop_requested_counter'] - clock['started_counter'],
        'actual_gateway_down_seconds': fault['restarted']['started_counter'] - fault['killed']['stopped_counter'],
        'post_restart_successes': len(postrestart), 'interrupted_original_long_id': first_id,
        'completed_post_restart_long_id': later_id, 'latest_original_grant_lease': latest_lease,
        'final_observed_pg_wall': drained['status']['database_wall'], 'settled_after_expiry_at': later_outbox['settled_at'],
        'lease_expired_observed': True, 'checker_sha256': sha256(Path(__file__))}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest='action', required=True)
    waiting = sub.add_parser('drain')
    waiting.add_argument('--infra', type=Path, required=True)
    waiting.add_argument('--timeout-seconds', type=int, default=180)
    checking = sub.add_parser('verify')
    checking.add_argument('--root', type=Path, required=True)
    args = parser.parse_args()
    try:
        result = drain(args.infra, args.timeout_seconds) if args.action == 'drain' else verify(args.root)
    except (ValueError, KeyError, OSError, subprocess.SubprocessError) as error:
        print(json.dumps({'schema': 'funded-lanes-gateway-crash-diagnostic-v1', 'accepted': False,
            'error': str(error)}, sort_keys=True, allow_nan=False))
        return 1
    print(json.dumps(result, sort_keys=True, indent=2, allow_nan=False))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
