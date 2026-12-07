import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ".buildkite/scripts/opentofu-checks.sh"
BUNDLE_CHECK = ".buildkite/scripts/check-olap-bundle.py"


class OpenTofuChecksTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="opentofu-ci-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / ".buildkite/scripts").mkdir(parents=True)
        shutil.copy(ROOT / SCRIPT, self.root / SCRIPT)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.cache = self.root / "cache"
        self.cache.mkdir()
        self.log = self.root / "calls.log"
        self.log.write_text("")

    def stub(self, name, body):
        path = self.bin / name
        path.write_text("#!/usr/bin/env bash\n" + body)
        path.chmod(0o755)

    def run_script(self):
        env = {
            **os.environ,
            "PATH": str(self.bin) + os.pathsep + os.environ["PATH"],
            "CACHE_ROOT": str(self.cache),
            "CALL_LOG": str(self.log),
        }
        return subprocess.run(["bash", SCRIPT], cwd=self.root, env=env, capture_output=True, text=True, check=False)

    def test_pins_version_and_checksum_for_each_platform(self):
        script = (ROOT / SCRIPT).read_text()
        self.assertRegex(script, r"(?m)^version=\d+\.\d+\.\d+$")
        for platform in ("linux_amd64", "darwin_arm64", "darwin_amd64"):
            self.assertRegex(script, rf"platform={platform}\n\s+sha256=[0-9a-f]{{64}}\n")

    def test_rejects_archive_with_wrong_checksum_before_running_it(self):
        self.stub("curl", 'out=""; while [[ $# -gt 0 ]]; do [[ "$1" == --output ]] && out="$2"; shift; done\n'
                          'echo "$*" >> "${CALL_LOG}"; printf "not a release" > "${out}"\n')
        self.stub("tar", 'echo "tar $*" >> "${CALL_LOG}"\n')
        result = self.run_script()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("tofu archive checksum mismatch", result.stderr)
        self.assertNotIn("tar ", self.log.read_text())
        self.assertEqual(list(self.cache.rglob("tofu.tar.gz")), [], "a bad archive must not stay cached")

    def test_runs_every_check_against_the_module(self):
        script = (ROOT / SCRIPT).read_text()
        commands = re.findall(r'"\$\{tofu\}" -chdir="\$\{module\}" (.+)', script)
        self.assertEqual(commands, ["init -backend=false -input=false", "fmt -check -recursive", "validate", "test"])
        self.assertIn("module=iac/gcp-analytics", script)
        self.assertIn(f"python3 {BUNDLE_CHECK} iac/bundle", script)
        self.assertIn('sh "${module}/tests/wait_for_bigquery_job_test.sh"', script)
        self.assertIn('sh "${module}/tests/wait_for_metric_descriptors_test.sh"', script)

    def test_pipeline_runs_the_checks_on_untagged_builds(self):
        pipeline = (ROOT / ".buildkite/pipeline.yml").read_text()
        group = pipeline.split('- group: ":helm: chart validation"', 1)[1].split("\n  - group:", 1)[0]
        self.assertIn("if: build.tag == null", group)
        step = group.split('label: ":opentofu: validate iac/gcp-analytics"', 1)[1].split("\n      - label:", 1)[0]
        self.assertIn(f"bash {SCRIPT}", step)
        self.assertIn("test_opentofu_checks.py", step)


class BundleCheckTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="olap-bundle-")
        self.addCleanup(self.temp.cleanup)
        self.bundle = Path(self.temp.name) / "bundle"
        shutil.copytree(ROOT / "iac/bundle", self.bundle)

    def check(self):
        return subprocess.run(["python3", str(ROOT / BUNDLE_CHECK), str(self.bundle)],
                              capture_output=True, text=True, check=False)

    def test_accepts_the_vendored_bundle(self):
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertRegex(result.stdout, r"bundle: contract \d+\.\d+\.\d+, all \d+ file hashes match manifest.json")

    def test_rejects_an_edited_template(self):
        sql = self.bundle / "sql/landing/projects.sql"
        sql.write_text(sql.read_text() + "\n-- edited\n")
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("sql/landing/projects.sql: SHA-256 doesn't match manifest.json", result.stderr)

    def test_rejects_a_missing_template(self):
        (self.bundle / "sql/views/tests.sql").unlink()
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("sql/views/tests.sql: listed in manifest.json but missing", result.stderr)

    def test_rejects_an_unlisted_sql_file(self):
        (self.bundle / "sql/views/extra.sql").write_text("SELECT 1\n")
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("sql/views/extra.sql: not listed in manifest.json", result.stderr)

    def test_rejects_a_source_file_for_another_contract(self):
        source = self.bundle / "SOURCE"
        source.write_text(source.read_text().replace("OLAP contract version:", "OLAP contract version: 0.0.0 was"))
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("SOURCE doesn't name contract", result.stderr)


if __name__ == "__main__":
    unittest.main()
