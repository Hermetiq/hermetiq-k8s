import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


WRAPPER = Path(__file__).with_name("bazel-bes-wrapper.sh")
FAKE_BAZEL = """#!/usr/bin/env python3
import os
from pathlib import Path
import sys

args = iter(sys.argv[1:])
output = ""
for arg in args:
    if arg == "--":
        break
    if arg.startswith("--build_event_json_file="):
        output = arg.split("=", 1)[1]
    elif arg == "--build_event_json_file":
        output = next(args)
    elif arg == "--config=events":
        output = "configured.json"
if output:
    Path(output).write_text(os.environ["BEP"], encoding="utf-8")
sys.exit(int(os.environ["BAZEL_EXIT"]))
"""


def finished(name, code=None):
    exit_code = {"name": name}
    if code is not None:
        exit_code["code"] = code
    return json.dumps(
        {"finished": {"exitCode": exit_code}, "id": {"buildFinished": {}}}
    )


class WrapperTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.bazel = self.root / "bazel"
        self.bazel.write_text(FAKE_BAZEL, encoding="utf-8")
        self.bazel.chmod(0o700)

    def run_wrapper(self, rc, event, *args, output="", strict="0"):
        return subprocess.run(
            [str(WRAPPER.resolve()), *args],
            cwd=self.root,
            env={
                **os.environ,
                "BAZEL": str(self.bazel),
                "BAZEL_EXIT": str(rc),
                "BEP": event,
                "HERMETIQ_BEP_JSON_FILE": output,
                "HERMETIQ_BES_STRICT": strict,
                "TMPDIR": str(self.root),
            },
            capture_output=True,
            text=True,
            check=False,
        )

    def test_build_uses_current_result_despite_stale_copy(self):
        stale = self.root / "previous.json"
        stale.write_text(finished("SUCCESS"), encoding="utf-8")
        failure = finished("BUILD_FAILURE", 1)

        result = self.run_wrapper(
            38, failure, "build", "--config=events", output=str(stale)
        )
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(stale.read_text(encoding="utf-8"), failure)

    def test_explicit_report_path_wins_without_consuming_arguments_after_marker(self):
        failure = finished("TESTS_FAILED", 3)
        result = self.run_wrapper(
            45,
            failure,
            "--output_base=/somewhere",
            "test",
            "--build_event_json_file=ignored.json",
            "--build_event_json_file",
            "requested report.json",
            "--config=events",
            "--",
            "--build_event_json_file=target",
            output="environment.json",
        )
        self.assertEqual(result.returncode, 3, result.stderr)
        self.assertEqual(
            (self.root / "requested report.json").read_text(encoding="utf-8"),
            failure,
        )
        self.assertFalse((self.root / "environment.json").exists())

    def test_bes_only_failure_restores_success(self):
        result = self.run_wrapper(38, finished("SUCCESS"), "coverage")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_copy_failure_preserves_bazel_failure(self):
        result = self.run_wrapper(38, finished("SUCCESS"), "build", output=".")
        self.assertEqual(result.returncode, 38, result.stderr)
        self.assertIn("could not save the build event file", result.stderr)

    def test_missing_or_invalid_build_result_preserves_bazel_failure(self):
        for event in ("", "not JSON", finished("BUILD_FAILURE", "0")):
            with self.subTest(event=event):
                result = self.run_wrapper(45, event, "build")
                self.assertEqual(result.returncode, 45, result.stderr)

    def test_disabled_recovery_or_non_bes_exit_passes_through(self):
        for rc, args, strict in (
            (38, ("test", "--build_event_json_file="), "0"),
            (45, ("build",), "1"),
            (38, ("run",), "0"),
            (8, ("build",), "0"),
        ):
            with self.subTest(args=args, strict=strict):
                result = self.run_wrapper(rc, finished("SUCCESS"), *args, strict=strict)
                self.assertEqual(result.returncode, rc, result.stderr)
