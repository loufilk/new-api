#!/usr/bin/env python3
"""Verify one 60-second estimate comparison phase against its raw request IDs."""
import argparse
import csv
import importlib.util
import json
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--repo', required=True, type=Path)
parser.add_argument('--directory', required=True, type=Path)
parser.add_argument('--estimate', required=True, type=int)
args = parser.parse_args()
source = args.repo / 'ops/qa/soleapi-speed-first/reconcile.py'
spec = importlib.util.spec_from_file_location('speed_reconcile', source)
r = importlib.util.module_from_spec(spec)
spec.loader.exec_module(r)
root = args.directory
contract = r.read_json(root / 'fixture-contract.json')
before = r.read_json(root / 'before.json')
after = r.read_json(root / 'after60.json')
identities = r.account_identities(before)
raw, quota = r.contract_quota(contract)
phase, clients = r.phase_report(root, 'phase60', contract)
snapshots = r.snapshot_comparison(before, after, clients, identities, contract, quota)
receipts, receipt_rows = r.receipt_reconciliation(root / 'after60.receipts.csv', clients, identities, quota)
cross = r.cross_source_comparison(before, after, receipt_rows, identities)
mocks = r.read_jsonl(root / 'phase60/mock.jsonl')
summary = r.read_json(root / 'phase60/client.summary.json')
stats = r.read_json(root / 'phase60/stat.summary.json')
status = r.read_json(root / 'status-after60.json')
log_deltas = {}
for account, identity in identities.items():
    user_id = identity['user_id']
    count = snapshots[account]['successful_requests']
    row = {}
    for section, columns in [('logs',{'logs': count,'quota': count * quota}), ('legacy_quota_data',{'requests':0,'quota':0})]:
        earlier = r.index_unique(before.get(section),'user_id','before ' + section).get(user_id,{})
        later = r.index_unique(after.get(section),'user_id','after ' + section).get(user_id,{})
        for column, expected in columns.items():
            delta = later.get(column,0) - earlier.get(column,0)
            row[section + '.' + column] = {'actual_delta':delta,'expected_delta':expected,'error':delta - expected}
    log_deltas[account] = row
with r.open_input(root / 'after60.logs.csv') as stream:
    logs = list(csv.DictReader(stream))
client_by_id = {row['request_id']:row for row in clients if r.successful(row)}
log_ids = {row['request_id'] for row in logs}
expected_ids = set(client_by_id)
wrong_logs = []
for row in logs:
    client = client_by_id.get(row['request_id'])
    if client is None:
        continue
    identity = identities[client['account']]
    if int(row['user_id']) != identity['user_id'] or int(row['token_id']) != identity['token_id'] or int(row['quota']) != quota:
        wrong_logs.append(row)
log_receipts = {'rows':len(logs),'missing_request_ids':r.samples(expected_ids - log_ids),
                'unexpected_request_ids':r.samples(log_ids - expected_ids),
                'duplicate_request_ids':r.duplicates(row['request_id'] for row in logs),
                'wrong_owner_key_or_quota':{'count':len(wrong_logs),'examples':wrong_logs[:10]},
                'uncompressed_csv_sha256':r.input_sha256(root / 'after60.logs.csv')}
checks = {
    'configured_estimate_matches': status['data']['configuration']['output_estimate_tokens'] == args.estimate,
    'main_and_log_pool_budget': status['data']['main_pool']['max_open'] == 50 and status['data']['log_pool']['max_open'] == 8,
    'async_queue_and_log_drain': status['observed_drained'] is True and status['validation']['accounting_and_log_health']['passed'] is True,
    'planned_10060': summary['planned'] == 10060,
    'all_first_attempt_success': summary['outcomes'] == {'success': 10060},
    'no_retries': summary['retry_count'] == 0,
    'no_unissued': summary['unissued_after_stop'] == 0,
    'not_interrupted': summary['interrupted'] is False,
    'client_drained': summary['active_after_drain'] == 0,
    'exact_hot_requests': phase['accounts']['hot']['requests'] == 10000,
    'exact_control_requests': phase['accounts']['control']['requests'] == 60,
    'mock_count': len(mocks) == 10060,
    'upstream_limit_unchanged_131072': len(mocks) == 10060 and all(row.get('max_tokens') == 131072 for row in mocks),
    'mock_actual_usage_contract': phase['mock_contract_errors']['count'] == 0,
    'client_and_mock_ids_match': phase['client_fixture_ids_without_mock']['count'] == phase['mock_fixture_ids_without_client']['count'] == 0,
    'stats_60_successful': stats['planned'] == stats['completed'] == stats['successful'] == 60 and stats['statuses'] == {'200': 60} and stats['errors'] == {},
    'wallet_key_receipt_bucket_deltas_match': all(row['mismatched_fields'] == 0 for row in snapshots.values()),
    'all_receipt_ids_present': receipts['missing_receipt_request_ids']['count'] == receipts['unexpected_receipt_request_ids']['count'] == 0,
    'no_duplicate_receipt_or_request': all(receipts[name]['extra_rows'] == 0 for name in ('duplicate_receipt_request_ids', 'duplicate_receipt_event_ids', 'duplicate_client_request_ids')),
    'correct_receipt_owner_key_amount_source': all(receipts[name]['count'] == 0 for name in ('wrong_user_rows', 'wrong_token_rows', 'wrong_quota_rows', 'wrong_funding_source_rows')),
    'receipt_total_matches': receipts['receipt_rows'] == 10060 and receipts['receipt_quota_minus_expected'] == 0,
    'cross_source_totals_match': all(row[name] == 0 for row in cross.values() for name in ('wallet_minus_receipts', 'token_minus_receipts', 'bucket_minus_receipts')),
    'consume_log_deltas_match_and_no_legacy_double_count': all(detail['error'] == 0 for account in log_deltas.values() for detail in account.values()),
    'consume_log_request_ids_match': len(logs) == 10060 and not (expected_ids ^ log_ids) and log_receipts['duplicate_request_ids']['extra_rows'] == 0,
    'consume_log_owner_key_and_amount_match': len(wrong_logs) == 0,
}
report = {'schema': 'output-estimate-integration-v1', 'passed': all(checks.values()), 'checks': checks,
          'source_commit': (root / 'source-commit.txt').read_text().strip(),
          'candidate_sha256':r.read_json(root / 'binary-provenance.json')['candidate-full']['sha256'],
          'output_estimate_tokens': args.estimate, 'request_max_tokens': 131072,
          'pricing': {'contract': contract, 'raw_quota': str(raw), 'rounded_quota_per_request': quota},
          'latency_method': 'nearest-rank; client first_ms minus paired mock first_ms includes loopback transport and local scheduling',
          'phase': phase, 'accounting_deltas': snapshots, 'receipt_rows': receipts, 'cross_source': cross,
          'display_log_and_legacy_deltas':log_deltas, 'display_log_request_rows':log_receipts}
(root / 'reconciliation.json').write_text(json.dumps(report, indent=2) + '\n')
print(json.dumps({'estimate': args.estimate, 'passed': report['passed'], 'failed_checks': [name for name, ok in checks.items() if not ok]}))
raise SystemExit(0 if report['passed'] else 1)
