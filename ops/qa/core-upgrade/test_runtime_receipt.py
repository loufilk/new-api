"""Source-only candidate tests. No network, subprocess, or load is started."""
import contextlib
import hashlib
import io
import json
import pathlib
import runpy
import stat
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

import harness
from summarize import artifact_manifest

HERE = pathlib.Path(__file__).resolve().parent


class RuntimeReceiptTests(unittest.TestCase):
    def capture(self, package=None, affinity=(1, 3)):
        output = io.StringIO()
        package = package or types.SimpleNamespace(__version__="3.13.2", __file__="/private/pkg.py")
        with patch.object(harness, "file_digest", side_effect=["a" * 64, "b" * 64]) as digest, \
                patch.object(harness.os, "sched_getaffinity", return_value=set(affinity), create=True), \
                patch.object(harness.os, "fdopen", return_value=contextlib.nullcontext(output)) as opened:
            harness.write_receipt("mock", package)
        opened.assert_called_once_with(3, "w", encoding="utf-8")
        self.assertEqual(digest.call_args_list[0].args, ("/proc/self/exe",))
        self.assertEqual(digest.call_args_list[1].args, (package.__file__,))
        return json.loads(output.getvalue())

    def test_regular_file_digest(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "fixture"
            path.write_bytes(b"local fixture")
            self.assertEqual(harness.file_digest(path), hashlib.sha256(b"local fixture").hexdigest())

    def test_missing_file_unknown(self):
        with tempfile.TemporaryDirectory() as directory:
            self.assertIsNone(harness.file_digest(pathlib.Path(directory) / "missing"))
        self.assertIsNone(harness.file_digest(None))

    def test_nonregular_file_unknown(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "fixture"
            path.write_bytes(b"fixture")
            with patch.object(harness.os, "fstat", return_value=types.SimpleNamespace(st_mode=stat.S_IFIFO)):
                self.assertIsNone(harness.file_digest(path))

    def test_changed_metadata_unknown(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "fixture"
            path.write_bytes(b"fixture")
            before = path.stat()
            fields = ("st_dev", "st_ino", "st_size", "st_mtime_ns", "st_ctime_ns")
            after = types.SimpleNamespace(**{name: getattr(before, name) for name in fields})
            after.st_size += 1
            with patch.object(harness.os, "fstat", side_effect=[before, after]):
                self.assertIsNone(harness.file_digest(path))

    def test_receipt_schema_and_privacy(self):
        receipt = self.capture()
        self.assertEqual(set(receipt), {"schema", "role", "pid", "scope", "python_version",
                         "python_executable_sha256", "aiohttp_version", "aiohttp_entry_file_sha256",
                         "sched_affinity_cpus", "cpu_quota", "host_identity", "dependency_graph"})
        self.assertEqual(receipt["schema"], "coreqa-runtime-startup-v1")
        self.assertEqual(receipt["python_version"], list(sys.version_info))
        self.assertEqual(receipt["python_executable_sha256"], "a" * 64)
        self.assertEqual(receipt["aiohttp_entry_file_sha256"], "b" * 64)
        self.assertEqual(receipt["aiohttp_version"], "3.13.2")
        self.assertEqual(receipt["sched_affinity_cpus"], [1, 3])
        for key in ("cpu_quota", "host_identity", "dependency_graph"):
            self.assertIsNone(receipt[key])
        self.assertNotIn("/private", json.dumps(receipt))
        self.assertNotIn("/proc", json.dumps(receipt))
        self.assertIn("not_loaded_memory_or_environment_equivalence", receipt["scope"])

    def test_bad_affinity_unknown(self):
        for affinity in ((), (-1,), (True,)):
            with self.subTest(affinity=affinity):
                self.assertIsNone(self.capture(affinity=affinity)["sched_affinity_cpus"])

    def test_unavailable_measurements_unknown(self):
        output = io.StringIO()
        with patch.object(harness, "file_digest", return_value=None), \
                patch.object(harness.os, "sched_getaffinity", side_effect=OSError("private detail"), create=True), \
                patch.object(harness.os, "fdopen", return_value=contextlib.nullcontext(output)):
            harness.write_receipt("load", types.SimpleNamespace())
        receipt = json.loads(output.getvalue())
        for key in ("python_executable_sha256", "aiohttp_entry_file_sha256",
                    "aiohttp_version", "sched_affinity_cpus"):
            self.assertIsNone(receipt[key])
        self.assertNotIn("private detail", output.getvalue())

    def test_invalid_version_not_disclosed(self):
        package = types.SimpleNamespace(__version__="/private/version", __file__="/private/pkg.py")
        self.assertIsNone(self.capture(package=package)["aiohttp_version"])

    def run_main(self, role, extra, runner, output):
        argv = ["harness.py", role, "--output", "never-opened.jsonl", *extra]
        with patch.object(sys, "argv", argv), \
                patch("asyncio.run", side_effect=runner) as run, \
                patch.object(harness.os, "fdopen", return_value=contextlib.nullcontext(output)) as opened:
            runpy.run_path(str(HERE / "harness.py"), run_name="__main__")
        return run, opened

    def test_both_real_entrypoints_emit_before_coroutine_runs(self):
        for role in ("mock", "load"):
            with self.subTest(role=role):
                output = io.StringIO()
                def runner(coroutine):
                    try:
                        receipt = json.loads(output.getvalue())
                        self.assertEqual(receipt["role"], role)
                        self.assertEqual(receipt["aiohttp_version"], harness.aiohttp.__version__)
                    finally:
                        coroutine.close()
                run, opened = self.run_main(role, ["--record-runtime-startup"], runner, output)
                run.assert_called_once()
                opened.assert_called_once()

    def test_manual_default_does_not_write_receipt(self):
        output = io.StringIO()
        run, opened = self.run_main("load", [], lambda coroutine: coroutine.close(), output)
        run.assert_called_once()
        opened.assert_not_called()
        self.assertEqual(output.getvalue(), "")

    def test_invalid_timing_still_fails_before_receipt(self):
        with patch.object(sys, "argv", ["harness.py", "load", "--output", "unused",
                                       "--record-runtime-startup", "--seconds", "0"]), \
                patch("asyncio.run") as run, patch.object(harness.os, "fdopen") as opened, \
                contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as result:
                runpy.run_path(str(HERE / "harness.py"), run_name="__main__")
        self.assertEqual(result.exception.code, 2)
        run.assert_not_called()
        opened.assert_not_called()

    def test_unwritable_receipt_prevents_network_coroutine(self):
        with patch.object(sys, "argv", ["harness.py", "mock", "--output", "unused",
                                       "--record-runtime-startup"]), \
                patch("asyncio.run") as run, patch.object(harness.os, "fdopen", side_effect=OSError("/private/detail")), \
                contextlib.redirect_stderr(io.StringIO()) as errors:
            with self.assertRaises(SystemExit) as result:
                runpy.run_path(str(HERE / "harness.py"), run_name="__main__")
        self.assertEqual(result.exception.code, 2)
        self.assertIn("runtime startup receipt unavailable", errors.getvalue())
        self.assertNotIn("/private/detail", errors.getvalue())
        run.assert_not_called()

    def test_runner_wires_fixed_private_files_for_both_roles(self):
        script = (HERE / "run.sh").read_text()
        for role in ("mock", "load"):
            lines = [line for line in script.splitlines() if '/harness.py" ' + role + " " in line]
            self.assertEqual(len(lines), 1)
            self.assertIn("--record-runtime-startup", lines[0])
            self.assertIn('3>"$QA_EVIDENCE/' + role + '-runtime-startup.json"', lines[0])
            self.assertLess(script.index('mkdir -- "$QA_EVIDENCE"'), script.index(lines[0]))
        self.assertIn("o['runtime_startup_artifacts']=artifact_manifest(p)", (HERE / "summarize.py").read_text())

    def test_actual_manifest_binds_bytes_with_fixed_names(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory)
            (path / "mock-runtime-startup.json").write_bytes(b'{"schema":"coreqa-runtime-startup-v1","role":"mock"}\n')
            manifest = artifact_manifest(path)
        self.assertEqual(manifest["files"]["mock"],
                         {"name": "mock-runtime-startup.json",
                          "sha256": hashlib.sha256(b'{"schema":"coreqa-runtime-startup-v1","role":"mock"}\n').hexdigest(),
                          "receipt_status": "schema_role_match_only"})
        self.assertEqual(manifest["files"]["load"], {"name": "load-runtime-startup.json",
                                                    "sha256": None, "receipt_status": "unavailable"})
        self.assertNotIn(directory, json.dumps(manifest))

    def test_artifact_hash_is_not_a_validity_or_environment_claim(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory)
            (path / "load-runtime-startup.json").write_bytes(b"not JSON")
            manifest = artifact_manifest(path)
        self.assertEqual(manifest["scope"], "file_hashes_only_not_environment_equivalence")
        self.assertEqual(manifest["files"]["load"]["sha256"], hashlib.sha256(b"not JSON").hexdigest())
        self.assertEqual(manifest["files"]["load"]["receipt_status"], "unavailable")
        self.assertNotIn("passed", manifest)
        self.assertNotIn("qualified", manifest)


if __name__ == "__main__":
    unittest.main()
