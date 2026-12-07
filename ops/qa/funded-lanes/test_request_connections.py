"""Exercise the declared pool setting through both actual CLI parsers and files."""
from contextlib import redirect_stderr, redirect_stdout
import io
import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import bootstrap
import make_campaign
from common import read_json, write_json


def campaign_arguments(root, connections=None):
    argv = ["make_campaign.py"]
    for name, value in (("source-root", root / "source"), ("candidate", root / "gateway"),
                        ("seed", root / "seed"), ("go", root / "go"),
                        ("runtime-root", root / "runtime"), ("root", root / "run"),
                        ("output", root / "campaign.json")):
        argv.extend(["--" + name, str(value)])
    if connections is not None:
        argv.extend(["--request-connections", connections])
    return argv


def bootstrap_arguments(connections=None):
    argv = ["bootstrap.py", "setup", "--infra", "/unused/infra.json", "--candidate", "/unused/gateway",
            "--seed", "/unused/seed", "--source-root", "/unused/source", "--mock-origin",
            "http://127.0.0.1:57001", "--gateway-origin", "http://127.0.0.1:57002"]
    if connections is not None:
        argv.extend(["--request-connections", connections])
    return argv


class RequestConnectionConfigurationTests(unittest.TestCase):
    def test_default_and_explicit_campaign_values_reach_manifests_and_receipt(self):
        for raw, expected in ((None, 16), ("2", 2), ("32", 32), ("64", 64)):
            with self.subTest(connections=raw), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                with patch.object(sys, "argv", campaign_arguments(root, raw)), \
                        patch.object(make_campaign.subprocess, "check_output", return_value="a" * 40), \
                        patch.object(make_campaign, "sha256", return_value="b" * 64), \
                        redirect_stdout(io.StringIO()):
                    make_campaign.main()
                config = read_json(root / "campaign.json")
                command = config["setup"][0]["argv"]
                self.assertEqual(command[command.index("--request-connections") + 1], str(expected))
                run = root / "run"
                run.mkdir()
                identity = {"system_identifier": "123456", "database_oid": "16384"}
                write_json(run / "fixture-infra.private.json", {
                    "schema": "funded-lanes-fixture-v1", "synthetic_only": True, "root": str(run),
                    "pg_bin_dir": "/unused/pg", "pg_lib_dir": "/unused/lib",
                    "pg_dsn": "postgresql://admin@127.0.0.1:57003/funded_lanes",
                    "pg_identity": identity, "redis_url": "redis://127.0.0.1:57004", "fixture_id": "abcdef123456"})
                roles = {"funded_runtime": 101, "funded_control_owner": 102,
                         "funded_policy_owner": 103, "funded_bootstrap": 104}
                key = {"user_id": 5301, "token_id": 5401, "token_fingerprint": "c" * 64,
                       "token_revision": 1, "user_auth_version": 1, "user_revision": 1}
                # Only external database/process work is stubbed; setup writes
                # the real runtime JSON/env/receipt using the generated argv.
                responses = [json.dumps(identity), "0", "", "", json.dumps(roles), ""]
                sql_results = [SimpleNamespace(returncode=0, stdout=value, stderr="") for value in responses]
                replacements = {"{ROOT}": str(run), "{SOURCE_ROOT}": str(root / "source"),
                                "{CANDIDATE}": str(root / "gateway"), "{MOCK_PORT}": "57001", "{GATEWAY_PORT}": "57002"}
                argv = command[1:]
                for pattern, value in replacements.items():
                    argv = [item.replace(pattern, value) for item in argv]
                with patch.object(sys, "argv", argv), \
                        patch.object(bootstrap.subprocess, "run", side_effect=sql_results), \
                        patch.object(bootstrap, "run"), patch.object(bootstrap, "export"), \
                        patch.object(bootstrap, "sha256", return_value="b" * 64), \
                        patch.object(bootstrap, "fixture_contract", return_value={"keys": {"hot": key}}), \
                        redirect_stdout(io.StringIO()):
                    bootstrap.main()
                manifest = read_json(run / "funded-runtime.json")
                environment = read_json(run / "runtime-env.private.json")
                self.assertEqual(manifest["request_connections"], expected)
                self.assertEqual(json.loads(environment["BILLING_FUNDED_LANE_CONFIG_JSON"]), manifest)
                self.assertEqual(read_json(run / "bootstrap.json")["request_connections"], expected)
                self.assertEqual(manifest["control_connections"], 4)
                self.assertEqual(environment["SQL_MAX_OPEN_CONNS"], "16")
                self.assertEqual(environment["SQL_MAX_IDLE_CONNS"], "16")

    def test_legacy_bootstrap_command_defaults_to_sixteen(self):
        with patch.object(sys, "argv", bootstrap_arguments()), patch.object(bootstrap, "setup") as setup:
            bootstrap.main()
        self.assertEqual(setup.call_args.args[0].request_connections, 16)

    def test_invalid_campaign_values_are_rejected_before_configuration_or_processes(self):
        for value in ("0", "1", "65", "32.5", "many"):
            with self.subTest(value=value), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                with patch.object(sys, "argv", campaign_arguments(root, value)), \
                        patch.object(make_campaign.subprocess, "check_output") as process, \
                        redirect_stderr(io.StringIO()), self.assertRaises((ValueError, SystemExit)):
                    make_campaign.main()
                process.assert_not_called()
                self.assertFalse((root / "campaign.json").exists())
                self.assertFalse((root / "run").exists())

    def test_invalid_bootstrap_values_are_rejected_before_database_setup(self):
        for value in ("0", "1", "65", "32.5", "many"):
            with self.subTest(value=value), patch.object(sys, "argv", bootstrap_arguments(value)), \
                    patch.object(bootstrap, "setup") as setup, redirect_stderr(io.StringIO()), \
                    self.assertRaises((ValueError, SystemExit)):
                bootstrap.main()
            setup.assert_not_called()


if __name__ == "__main__":
    unittest.main()
