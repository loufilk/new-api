"""Owned diagnostic: initial short lease and post-kill read-only evidence only."""
import argparse
import asyncio
import copy
from pathlib import Path
import sys
import time

sys.dont_write_bytecode = True
BASE = Path(__file__).resolve().parent
sys.path.insert(0, str(BASE))
from common import read_json, require, sha256, write_json
from campaign import Campaign
from gateway_crash_check import (DIAGNOSTIC_ARTIFACTS, capture_after_kill,
    capture_candidate, require_same_candidate, validate_configuration)


class CrashCampaign(Campaign):
    async def step(self, spec, name):
        await super().step(spec, name)
        if name != 'setup-0':
            return
        command_path = self.root / 'grant-commands.json'
        require(not (self.root / 'fund-receipts.json').exists(), 'initial lease must precede the first funding commit')
        before = read_json(command_path)
        require(len(before) == 2 and all(c['action'] == 'fund' for c in before), 'expected two initial fund commands')
        before_hash = sha256(command_path)
        observed_before = time.time()
        expiry = int(observed_before) + self.config['initial_grant_lease_seconds']
        after = copy.deepcopy(before)
        for command in after:
            command['lease_expires_at'] = expiry
        write_json(command_path, after)
        plan = {'schema': 'funded-lanes-initial-lease-plan-v1', 'duration_seconds': 90,
            'observed_before_wall': observed_before, 'observed_after_wall': time.time(),
            'lease_expires_at': expiry, 'grant_commands_before_sha256': before_hash,
            'grant_commands_after_sha256': sha256(command_path),
            'commands_before': before, 'commands_after': after}
        write_json(self.root / 'gateway-crash-lease-plan.json', plan)

    async def stop_service(self, name, kill=False):
        stopped, spec = await super().stop_service(name, kill=kill)
        if name == 'gateway' and kill:
            snapshot_path = self.root / 'gateway-crash-after-kill.json'
            require(not snapshot_path.exists(), 'post-kill original cohort was already captured')
            snapshot = await asyncio.to_thread(capture_after_kill, self.root / 'fixture-infra.private.json')
            await asyncio.to_thread(write_json, snapshot_path, snapshot)
        return stopped, spec


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('config', type=Path)
    args = parser.parse_args()
    config_path = args.config.resolve()
    config = read_json(config_path)
    revision = validate_configuration(config)
    root = Path(config['root']).resolve()
    require(config_path.parent == root.parent,
        'keep the frozen diagnostic config next to its owned run directory')
    receipt = root.parent / 'gateway-crash-driver-preflight.json'
    require(not receipt.exists(), 'diagnostic driver preflight already exists')
    before = capture_candidate(config, config_path)
    preflight = {'schema': 'funded-lanes-repository-diagnostic-driver-v1',
        'config_path': str(config_path), 'config_sha256': before['configuration_sha256'],
        'candidate_revision': revision, 'provenance_before': before,
        'diagnostic_artifacts': {name: before['harness_sha256'][name] for name in DIAGNOSTIC_ARTIFACTS},
        'observed_before_wall': time.time()}
    write_json(receipt, preflight)
    asyncio.run(CrashCampaign(config, config_path).run())
    after = capture_candidate(config, config_path)
    require_same_candidate(before, after)
    require(sha256(config_path) == preflight['config_sha256'], 'diagnostic config changed during execution')
    preflight.update(provenance_after=after, observed_after_wall=time.time(), same_candidate_after_cleanup=True)
    write_json(receipt, preflight)


if __name__ == '__main__':
    main()
