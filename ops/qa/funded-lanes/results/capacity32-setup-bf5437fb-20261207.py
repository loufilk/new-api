#!/usr/bin/env python3
"""Apply the declared request-pool-only diagnostic override before initial funding."""
import argparse
import copy
import hashlib
import json
from pathlib import Path
import sys
import time

sys.dont_write_bytecode = True


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def load(path):
    return json.loads(Path(path).read_text())


def dump(path, value):
    path.write_text(json.dumps(value, sort_keys=True, indent=2) + '\n')
    path.chmod(0o600)


parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--root', type=Path, required=True)
args = parser.parse_args()
root = args.root.resolve()
configuration = load(root / 'campaign.private.json')
provenance = load(root / 'provenance.json')
declaration = configuration['capacity_diagnostic']
require(configuration['exact_revision'] == provenance['source_revision']
        == 'bf5437fb1f228c76bbf012b234ce6fd202dc23df', 'Original candidate binding differs')
require(declaration['request_connections_before'] == 16 and declaration['request_connections_after'] == 32
        and declaration['control_connections'] == 4 and declaration['ordinary_connections'] == 16,
        'Only the declared 16-to-32 request-pool diagnostic is supported')
require(declaration['setup_helper_sha256'] == digest(__file__)
        and Path(declaration['setup_helper']).resolve() == Path(__file__).resolve(),
        'Frozen external setup helper differs')
require(not configuration.get('fault') and not configuration.get('graceful'),
        'Capacity diagnostic has no injected fault or early SIGTERM')
require(not (root / 'fund-receipts.json').exists() and not (root / 'request-pool-override.json').exists(),
        'Override must precede all original funding and must run once')
require(not any(row['name'] in ('gateway', 'worker') for row in load(root / 'processes.json')),
        'Business runtime already started')
runtime_path, env_path = root / 'funded-runtime.json', root / 'runtime-env.private.json'
runtime_before, env_before = load(runtime_path), load(env_path)
require(runtime_before == json.loads(env_before['BILLING_FUNDED_LANE_CONFIG_JSON']),
        'Original runtime file and environment differ')
require(runtime_before['request_connections'] == 16 and runtime_before['control_connections'] == 4
        and env_before['SQL_MAX_OPEN_CONNS'] == env_before['SQL_MAX_IDLE_CONNS'] == '16'
        and env_before['GOMAXPROCS'] == '2', 'Original pool or CPU configuration differs')
require(runtime_before['runtime']['candidate_sha256'] == provenance['binary_sha256'],
        'Actual original runtime authority binds another candidate')
runtime_after, env_after = copy.deepcopy(runtime_before), copy.deepcopy(env_before)
runtime_after['request_connections'] = 32
env_after['BILLING_FUNDED_LANE_CONFIG_JSON'] = json.dumps(runtime_after, separators=(',', ':'))
require({key for key in runtime_before if runtime_before[key] != runtime_after[key]} == {'request_connections'}
        and {key for key in env_before if env_before[key] != env_after[key]} == {'BILLING_FUNDED_LANE_CONFIG_JSON'},
        'Unexpected configuration mutation')
before = {'funded_runtime_sha256': digest(runtime_path), 'runtime_env_sha256': digest(env_path),
          'grant_commands_sha256': digest(root / 'grant-commands.json')}
(root / 'funded-runtime.before-pool-override.json').write_bytes(runtime_path.read_bytes())
(root / 'runtime-env.before-pool-override.private.json').write_bytes(env_path.read_bytes())
(root / 'runtime-env.before-pool-override.private.json').chmod(0o600)
dump(runtime_path, runtime_after)
dump(env_path, env_after)
require(load(runtime_path) == runtime_after and load(env_path) == env_after
        and digest(root / 'grant-commands.json') == before['grant_commands_sha256'],
        'Stored override or original grant inventory differs')
receipt = {'schema': 'funded-lanes-request-pool-override-v1', 'diagnostic_only': True,
    'observed_wall': time.time(), 'source_revision': provenance['source_revision'],
    'candidate_sha256': provenance['binary_sha256'], 'configuration_sha256': digest(root / 'campaign.private.json'),
    'setup_helper_sha256': digest(__file__), 'before': before,
    'after': {'funded_runtime_sha256': digest(runtime_path), 'runtime_env_sha256': digest(env_path),
              'grant_commands_sha256': digest(root / 'grant-commands.json')},
    'runtime_changed_fields': {'request_connections': {'before': 16, 'after': 32}},
    'environment_changed_fields': ['BILLING_FUNDED_LANE_CONFIG_JSON'],
    'control_connections': 4, 'ordinary_connections': 16, 'gomaxprocs': 2,
    'before_initial_funding': True, 'business_processes_not_started': True,
    'database_mutations': 0}
dump(root / 'request-pool-override.json', receipt)
print(json.dumps(receipt, sort_keys=True))
