import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

import yaml


BUILDKITE = Path(__file__).resolve().parents[1]
OPERATOR = Path("operators/bb-worker-operator")
INSTALLER_DOCKERFILE = BUILDKITE.parent / OPERATOR / "Dockerfile.runner-installer"
PRIVATE_REGISTRY = "us-east1-docker.pkg.dev/example/builds"
DIGEST = "sha256:" + "a" * 64
INSTALLER_DIGEST = "sha256:" + "e" * 64
INSTALLER_AMD64_DIGEST = "sha256:" + "c" * 64
INSTALLER_ARM64_DIGEST = "sha256:" + "d" * 64
BOOTSTRAP_IMAGE = "google/cloud-sdk:slim@sha256:3a4f4f351ebe7f7449c9238286b2fd3ca6707da93e1085bcb4d60cd949302f1b"
PRIVATE_IMAGE = PRIVATE_REGISTRY + "/bb-worker-operator"
PUBLIC_IMAGE = "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-worker-operator"
PRIVATE_INSTALLER = PRIVATE_REGISTRY + "/bb-runner-network-installer"
PUBLIC_INSTALLER = "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-network-installer"
UPSTREAM = next(line.split("=", 1)[1] for line in INSTALLER_DOCKERFILE.read_text().splitlines()
                if line.startswith("ARG UPSTREAM_RUNNER_INSTALLER="))
INSTALLER_TAG = "v1.2.3-" + UPSTREAM.split("@")[0].rsplit(":", 1)[1]


class PipelineTests(unittest.TestCase):
    def test_image_and_chart_jobs_have_distinct_tags_and_identities(self):
        pipeline = yaml.safe_load((BUILDKITE / "pipeline.yml").read_text())
        steps = {step["key"]: step for step in pipeline["steps"] if "key" in step}
        publish = steps["publish-image"]
        promote = steps["promote-operator-image"]
        sign = steps["sign-operator-image"]
        chart = steps["publish-chart"]
        self.assertEqual(sign["depends_on"], promote["key"])
        self.assertEqual(sign["if"], promote["if"])
        for step, account in ((publish, "bk-bb-worker-operator"), (promote, "bk-bb-worker-operator"),
                              (sign, "bk-operator-image-sign"), (chart, "bk-on-prem-helm")):
            self.assertTrue((BUILDKITE.parent / step["command"].split()[1]).is_file())
            plugin = next(value for plugin in step["plugins"] for key, value in plugin.items()
                          if key.startswith("gcp-workload-identity-federation#"))
            self.assertEqual(plugin["service-account"], account + "@hermetiq-cloud.iam.gserviceaccount.com")
        for step in (publish, promote, sign):
            self.assertIn("build.pull_request.id == null", step["if"])
            self.assertEqual(step["concurrency"], 1)
            self.assertEqual(step["concurrency_group"], "bb-worker-operator/publish")
        for step in (publish, promote):
            self.assertEqual(step["env"]["OPERATOR_PRIVATE_REGISTRY"], "${OPERATOR_PRIVATE_REGISTRY}")
        self.assertIn('build.branch == "main"', publish["if"])
        self.assertIn("build.tag == null", publish["if"])
        for tag, expected in (("bb-worker-operator-image-v1.2.3", [promote, sign]),
                              ("bb-worker-operator-v1.2.3", [chart]),
                              ("bb-worker-operator-image-v1.2.3-rc1", []),
                              ("bb-worker-operator-image-v1x2x3", [])):
            matches = [step for step in (promote, sign, chart) if re.search(step["if"].split("/")[1], tag)]
            self.assertEqual(matches, expected, tag)


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.repo = self.root / "repo"
        self.remote = self.root / "remote.git"
        self.bin = self.root / "bin"
        self.bin.mkdir()
        subprocess.run(["git", "init", "--bare", "--initial-branch=main", str(self.remote)], check=True, capture_output=True)
        subprocess.run(["git", "init", "--initial-branch=main", str(self.repo)], check=True, capture_output=True)
        self.git("config", "user.email", "test@example.com")
        self.git("config", "user.name", "Test")
        self.git("config", "commit.gpgsign", "false")
        self.git("config", "tag.gpgsign", "false")
        self.git("remote", "add", "origin", str(self.remote))
        self.operator = self.repo / OPERATOR
        (self.operator / "hack").mkdir(parents=True)
        for name in ("Dockerfile", "Dockerfile.runner-installer", "hack/runner-installer-upstream.sh"):
            shutil.copy(BUILDKITE.parent / OPERATOR / name, self.operator / name)
        shutil.copytree(BUILDKITE / "scripts/operator", self.repo / ".buildkite/scripts/operator")
        (self.repo / "file").write_text("outside the operator")
        self.git("add", ".")
        self.git("commit", "-m", "main")
        self.commit = self.git("rev-parse", "HEAD").strip()
        self.git("tag", "bb-worker-operator-image-v1.2.3")
        self.git("push", "origin", "main", "--tags")

        cosign = self.bin / "cosign"
        cosign.write_text("""#!/bin/sh
echo cosign "$@" >> "$MOCK_LOG"
for ref; do :; done
case "$1" in
    sign) touch "$SIGNATURE_STATE-${ref##*@}" ;;
    verify)
        [ "${FAIL_VERIFY:-}" != yes ] && {
            [ "${SIGNATURE_EXISTS:-}" = yes ] || [ -f "$SIGNATURE_STATE-${ref##*@}" ]
        } ;;
    *) exit 1 ;;
esac
""")
        mock = self.bin / "mock"
        mock.write_text('''#!/usr/bin/env python3
import json, os, pathlib, sys
name = pathlib.Path(sys.argv[0]).name
args = sys.argv[1:]
with open(os.environ["MOCK_LOG"], "a") as f:
    f.write(name + " " + " ".join(args) + "\\n")
if name == "curl":
    if "-o" in args:
        dest = pathlib.Path(args[args.index("-o") + 1])
        dest.symlink_to(os.environ["MOCK_COSIGN"])
    else:
        print(os.environ.get("MOCK_SIG_STATUS", "404"), end="")
elif name == "docker":
    if "MOCK_DOCKER_CONFIG_LOG" in os.environ:
        with open(os.environ["MOCK_DOCKER_CONFIG_LOG"], "a") as dc:
            dc.write(args[0] + " " + os.environ.get("DOCKER_CONFIG", "") + "\\n")
    installer = any("bb-runner-network-installer" in arg or arg.endswith("/Dockerfile.runner-installer") for arg in args)
    if args[:2] == ["buildx", "build"]:
        context = pathlib.Path(args[-1])
        dockerfile = pathlib.Path(args[args.index("-f") + 1])
        assert dockerfile.is_file() and dockerfile.parent == context
        assert not (context / "file").exists() and not (context / "untracked.go").exists()
    if args[0] == "run": print("token")
    elif args[:3] == ["buildx", "imagetools", "inspect"]:
        print("Digest: " + os.environ["MOCK_INSTALLER_DIGEST" if installer else "MOCK_DIGEST"])
    elif args[:3] == ["buildx", "imagetools", "create"] and "--metadata-file" in args:
        pathlib.Path(args[args.index("--metadata-file") + 1]).write_text(json.dumps({"containerimage.descriptor": {
            "mediaType": os.environ.get("MOCK_INDEX_MEDIA_TYPE", "application/vnd.oci.image.index.v1+json"),
            "digest": os.environ.get("MOCK_INDEX_DIGEST", os.environ["MOCK_INSTALLER_DIGEST"])}}))
    elif args[:2] == ["buildx", "build"] and "--metadata-file" in args:
        if installer:
            arch = args[args.index("--platform") + 1].split("/")[1]
            digest = os.environ.get("MOCK_INSTALLER_BUILD_DIGEST", os.environ["MOCK_INSTALLER_" + arch.upper() + "_DIGEST"])
        else:
            digest = os.environ.get("MOCK_BUILD_DIGEST", os.environ["MOCK_DIGEST"])
        pathlib.Path(args[args.index("--metadata-file") + 1]).write_text(json.dumps({"containerimage.digest": digest}))
elif name == "buildkite-agent" and args[:2] == ["oidc", "request-token"]:
    print("refreshed-token")
elif name == "buildkite-agent" and args[:2] == ["meta-data", "get"]:
    print(os.environ["RECORDED_INSTALLER_DIGEST" if args[2] == "runner-network-installer-release-image-digest" else "RECORDED_DIGEST"])
elif name == "buildkite-agent" and args[:2] == ["artifact", "upload"]:
    if not pathlib.Path(args[2]).is_file():
        sys.exit("artifact does not exist")
    if os.environ.get("FAIL_ARTIFACT_UPLOAD") == "yes":
        sys.exit("artifact upload failed")
''')
        mock.chmod(0o755)
        for command in ("curl", "docker", "sha256sum", "buildkite-agent"):
            (self.bin / command).symlink_to(mock)
        self.log = self.root / "calls.log"
        self.token_file = self.root / "token"
        self.token_file.write_text("initial-token")
        self.creds = self.root / "adc.json"
        self.creds.write_text(json.dumps({"type": "external_account", "audience": "test-audience",
                                          "credential_source": {"file": str(self.token_file)}}))
        self.env = {
            "HOME": str(self.root),
            "PATH": str(self.bin) + os.pathsep + os.environ["PATH"],
            "BUILDKITE_TAG": "bb-worker-operator-image-v1.2.3",
            "BUILDKITE_COMMIT": self.commit,
            "BUILDKITE_BRANCH": "main",
            "OPERATOR_PRIVATE_REGISTRY": PRIVATE_REGISTRY,
            "GOOGLE_APPLICATION_CREDENTIALS": str(self.creds),
            "BUILDKITE_PULL_REQUEST": "false",
            "MOCK_LOG": str(self.log),
            "MOCK_COSIGN": str(cosign),
            "MOCK_DIGEST": DIGEST,
            "RECORDED_DIGEST": DIGEST,
            "MOCK_INSTALLER_DIGEST": INSTALLER_DIGEST,
            "MOCK_INSTALLER_AMD64_DIGEST": INSTALLER_AMD64_DIGEST,
            "MOCK_INSTALLER_ARM64_DIGEST": INSTALLER_ARM64_DIGEST,
            "RECORDED_INSTALLER_DIGEST": INSTALLER_DIGEST,
            "SIGNATURE_STATE": str(self.root / "signature"),
        }

    def git(self, *args):
        return subprocess.run(["git", *args], cwd=self.repo, check=True, capture_output=True, text=True).stdout

    def run_script(self, script, **changes):
        if script == "publish-image.sh":
            changes.setdefault("BUILDKITE_TAG", "")
        return subprocess.run(["bash", ".buildkite/scripts/operator/" + script], cwd=self.repo, env={**self.env, **changes}, capture_output=True, text=True)

    def test_release_signs_exact_promoted_digest_and_verifies(self):
        self.assertEqual(self.run_script("release.sh").returncode, 0)
        result = self.run_script("sign-release-image.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        log = self.log.read_text()
        self.assertIn("meta-data set operator-release-image-digest " + DIGEST, log)
        self.assertIn("cosign sign --yes --key gcpkms://", log)
        self.assertEqual(self.token_file.read_text(), "refreshed-token")
        self.assertEqual(log.count("oidc request-token --audience test-audience"), 7)
        self.assertIn("cosign verify --key gcpkms://", log)
        self.assertIn("bb-worker-operator@" + DIGEST, log)
        self.assertIn("meta-data set runner-network-installer-release-image-digest " + INSTALLER_DIGEST, log)
        self.assertIn("cosign sign --yes --key gcpkms://projects/hermetiq-cloud/locations/us/keyRings/hermetiq-artifact-signing/"
                      "cryptoKeys/container-images/versions/1 " + PUBLIC_INSTALLER + "@" + INSTALLER_DIGEST, log)
        self.assertIn("/hermetiq-public/bb-runner-network-installer/manifests/sha256-" + "e" * 64 + ".sig", log)

    def test_release_builds_verified_checkout_and_promotes_by_digest(self):
        short_sha = self.git("rev-parse", "--short", "HEAD").strip()
        result = self.run_script("release.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = self.log.read_text().splitlines()
        builds = [line for line in lines if line.startswith("docker buildx build ") and " -f " in line and "/Dockerfile " in line]
        self.assertEqual(len(builds), 1, lines)
        self.assertIn("--metadata-file ", builds[0])
        self.assertIn("-t " + PRIVATE_IMAGE + ":v1.2.3 ", builds[0])
        creates = [line for line in lines if line.startswith("docker buildx imagetools create ") and "bb-worker-operator" in line]
        self.assertEqual(creates, ["docker buildx imagetools create --prefer-index=false -t " + PUBLIC_IMAGE + ":v1.2.3 " + PRIVATE_IMAGE + "@" + DIGEST])
        self.assertFalse([line for line in lines if "bb-worker-operator:" + short_sha in line], lines)

    def test_release_publishes_installer_index_by_digest(self):
        result = self.run_script("release.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = self.log.read_text().splitlines()
        builds = [line for line in lines if line.startswith("docker buildx build ") and "Dockerfile.runner-installer" in line]
        self.assertEqual(len(builds), 2, lines)
        for build, arch in zip(builds, ("amd64", "arm64")):
            with self.subTest(arch=arch):
                self.assertIn(" --pull --platform linux/" + arch + " --push ", build)
                self.assertIn(" --build-arg UPSTREAM_RUNNER_INSTALLER=" + UPSTREAM + " ", build)
                self.assertIn(" --build-arg REVISION=" + self.commit + " ", build)
                self.assertIn(" -t " + PRIVATE_INSTALLER + ":" + INSTALLER_TAG + "-" + arch + " ", build)
        creates = [line for line in lines if line.startswith("docker buildx imagetools create ") and "bb-runner-network-installer" in line]
        self.assertEqual(len(creates), 2, creates)
        self.assertRegex(creates[0], r"--metadata-file \S+ -t " + PRIVATE_INSTALLER + ":" + INSTALLER_TAG + " "
                         + PRIVATE_INSTALLER + "@" + INSTALLER_AMD64_DIGEST + " " + PRIVATE_INSTALLER + "@" + INSTALLER_ARM64_DIGEST + "$")
        self.assertEqual(creates[1], "docker buildx imagetools create --prefer-index=false -t " + PUBLIC_INSTALLER + ":" + INSTALLER_TAG + " "
                         + PRIVATE_INSTALLER + "@" + INSTALLER_DIGEST)
        recorded = [line for line in lines if line.startswith("buildkite-agent meta-data set ")]
        self.assertEqual(recorded, [
            "buildkite-agent meta-data set operator-release-image-digest " + DIGEST,
            "buildkite-agent meta-data set runner-network-installer-release-image-digest " + INSTALLER_DIGEST,
        ])

    def test_installer_release_fails_closed_on_bad_digests(self):
        cases = {
            "missing per-architecture digest": ({"MOCK_INSTALLER_BUILD_DIGEST": ""}, "invalid digest"),
            "single image instead of an index": ({"MOCK_INDEX_MEDIA_TYPE": "application/vnd.oci.image.manifest.v1+json"}, "invalid digest"),
            "public tag holds another index": ({"MOCK_INSTALLER_DIGEST": "sha256:" + "b" * 64, "MOCK_INDEX_DIGEST": INSTALLER_DIGEST},
                                               "differs from the build"),
        }
        for name, (changes, message) in cases.items():
            with self.subTest(name):
                self.log.unlink(missing_ok=True)
                result = self.run_script("release.sh", **changes)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(message, result.stderr)
                self.assertNotIn("runner-network-installer-release-image-digest", self.log.read_text())

    def test_release_refuses_unpinned_installer_base_before_registry_access(self):
        dockerfile = self.operator / "Dockerfile.runner-installer"
        repository, digest = UPSTREAM.split("@")
        pins = (repository, repository.rsplit(":", 1)[0] + "@" + digest, "")
        for index, pin in enumerate(pins):
            with self.subTest(pin=pin):
                self.log.unlink(missing_ok=True)
                dockerfile.write_text(INSTALLER_DOCKERFILE.read_text().replace(UPSTREAM, pin))
                self.git("commit", "-am", "invalid pin")
                tag = f"bb-worker-operator-image-v1.2.{index+4}"
                self.git("tag", tag)
                self.git("push", "origin", "main", tag)
                result = self.run_script("release.sh", BUILDKITE_COMMIT=self.git("rev-parse", "HEAD").strip(), BUILDKITE_TAG=tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("must pin UPSTREAM_RUNNER_INSTALLER", result.stderr)
                self.assertFalse(self.log.exists())

    def test_signed_release_publishes_exact_image_digest_manifest(self):
        result = self.run_script("sign-release-image.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        manifest = json.loads((self.repo / "artifacts/release-images.json").read_text())
        self.assertEqual(manifest, {
            "schemaVersion": 1,
            "source": {
                "repository": "https://github.com/Hermetiq/hermetiq-k8s",
                "commit": self.commit,
                "tag": "bb-worker-operator-image-v1.2.3",
            },
            "images": [{
                "name": "bb-worker-operator",
                "repository": PUBLIC_IMAGE,
                "tag": "v1.2.3",
                "digest": DIGEST,
                "reference": PUBLIC_IMAGE + "@" + DIGEST,
            }, {
                "name": "bb-runner-network-installer",
                "repository": PUBLIC_INSTALLER,
                "tag": INSTALLER_TAG,
                "digest": INSTALLER_DIGEST,
                "reference": PUBLIC_INSTALLER + "@" + INSTALLER_DIGEST,
            }],
        })
        self.assertEqual((self.repo / "artifacts/image-digests.txt").read_text(),
                         PUBLIC_IMAGE + ":v1.2.3@" + DIGEST + "\n"
                         + PUBLIC_INSTALLER + ":" + INSTALLER_TAG + "@" + INSTALLER_DIGEST + "\n")
        log = self.log.read_text()
        upload = log.index("buildkite-agent artifact upload artifacts/release-images.json")
        for tagged in (PUBLIC_IMAGE + ":v1.2.3", PUBLIC_INSTALLER + ":" + INSTALLER_TAG):
            self.assertGreater(upload, log.rindex("docker buildx imagetools inspect " + tagged))
        self.assertIn("buildkite-agent artifact upload artifacts/image-digests.txt", log)

    def test_manifest_upload_failure_fails_release(self):
        result = self.run_script("sign-release-image.sh", FAIL_ARTIFACT_UPLOAD="yes")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("artifact upload failed", result.stderr)
        self.assertNotIn("released and signed", result.stdout)
        self.assertNotIn("buildkite-agent annotate", self.log.read_text())

    def test_failed_retry_removes_previous_digest_artifacts(self):
        result = self.run_script("sign-release-image.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.repo / "artifacts/release-images.json").exists())
        self.assertTrue((self.repo / "artifacts/image-digests.txt").exists())
        self.log.unlink()

        result = self.run_script("sign-release-image.sh", RECORDED_DIGEST="sha256:" + "b" * 64)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.repo / "artifacts/release-images.json").exists())
        self.assertFalse((self.repo / "artifacts/image-digests.txt").exists())
        self.assertNotIn("artifact upload", self.log.read_text())

    def test_release_fails_when_published_digest_differs_from_build(self):
        result = self.run_script("release.sh", MOCK_DIGEST="sha256:" + "b" * 64, MOCK_BUILD_DIGEST=DIGEST)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("differs from the build", result.stderr)
        self.assertNotIn("meta-data set", self.log.read_text())

    def test_release_fails_without_build_digest(self):
        result = self.run_script("release.sh", MOCK_BUILD_DIGEST="")
        self.assertNotEqual(result.returncode, 0)
        log = self.log.read_text()
        self.assertNotIn("imagetools create", log)
        self.assertNotIn("meta-data set", log)

    def test_bootstrap_image_is_digest_pinned_and_always_pulled(self):
        for script in ("publish-image.sh", "release.sh", "sign-release-image.sh"):
            with self.subTest(script=script):
                self.log.unlink(missing_ok=True)
                result = self.run_script(script)
                self.assertEqual(result.returncode, 0, result.stderr)
                runs = [line for line in self.log.read_text().splitlines() if line.startswith("docker run ")]
                self.assertTrue(runs)
                for line in runs:
                    self.assertIn("--pull always", line)
                    self.assertIn(" " + BOOTSTRAP_IMAGE + " gcloud auth print-access-token", line)

    def test_image_builds_always_pull_base_images(self):
        for script, count in (("publish-image.sh", 1), ("release.sh", 3)):
            with self.subTest(script=script):
                self.log.unlink(missing_ok=True)
                result = self.run_script(script)
                self.assertEqual(result.returncode, 0, result.stderr)
                builds = [line for line in self.log.read_text().splitlines() if line.startswith("docker buildx build ")]
                self.assertEqual(len(builds), count, builds)
                for build in builds:
                    self.assertIn(" --pull ", build)

    def test_main_build_uses_private_registry_and_committed_operator_only(self):
        (self.operator / "untracked.go").write_text("untracked")
        result = self.run_script("publish-image.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        log = self.log.read_text()
        self.assertIn("-t " + PRIVATE_IMAGE + ":" + self.git("rev-parse", "--short", "HEAD").strip(), log)
        self.assertIn("org.opencontainers.image.revision=" + self.commit, log)
        self.assertIn("org.opencontainers.image.source=https://github.com/Hermetiq/hermetiq-k8s", log)
        self.assertNotIn("us-docker.pkg.dev", log)
        self.assertNotIn("cosign", log)

    def test_main_build_rejects_ineligible_jobs_before_login(self):
        for changes in ({"BUILDKITE_BRANCH": "develop"}, {"BUILDKITE_PULL_REQUEST": "123"},
                        {"BUILDKITE_SOURCE": "schedule"}, {"BUILDKITE_TAG": "main"},
                        {"BUILDKITE_COMMIT": "a" * 40}, {"OPERATOR_PRIVATE_REGISTRY": ""},
                        {"OPERATOR_PRIVATE_REGISTRY": "us-docker.pkg.dev/hermetiq-cloud/hermetiq-public"}):
            with self.subTest(changes=changes):
                self.assertNotEqual(self.run_script("publish-image.sh", **changes).returncode, 0)
                self.assertFalse(self.log.exists())

    def test_image_release_and_signing_reject_wrong_tags_and_unverified_builds(self):
        for script in ("release.sh", "sign-release-image.sh"):
            for changes in ({"BUILDKITE_TAG": "bb-worker-operator-v1.2.3"},
                            {"BUILDKITE_TAG": "bb-worker-operator-image-v1.2.3-rc1"},
                            {"BUILDKITE_TAG": ""}, {"BUILDKITE_PULL_REQUEST": "123"},
                            {"BUILDKITE_COMMIT": "a" * 40}):
                with self.subTest(script=script, changes=changes):
                    self.assertNotEqual(self.run_script(script, **changes).returncode, 0)
                    self.assertFalse(self.log.exists())

    def test_origin_tag_must_still_point_to_the_build_commit(self):
        (self.repo / "file").write_text("another main commit")
        self.git("commit", "-am", "new commit")
        self.git("push", "origin", "main")
        for script in ("release.sh", "sign-release-image.sh"):
            result = self.run_script(script, BUILDKITE_COMMIT=self.git("rev-parse", "HEAD").strip())
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("origin tag", result.stderr)
            self.assertFalse(self.log.exists())

    def test_wrong_digest_and_signature_failure_fail_release(self):
        result = self.run_script("sign-release-image.sh", RECORDED_DIGEST="sha256:" + "b" * 64)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("cosign sign", self.log.read_text())
        # A bad installer record stops the release before cosign touches the
        # operator image.
        for changes in ({"RECORDED_INSTALLER_DIGEST": "sha256:" + "b" * 64}, {"RECORDED_INSTALLER_DIGEST": ""}):
            with self.subTest(changes=changes):
                self.log.unlink(missing_ok=True)
                for signature in self.root.glob("signature-*"):
                    signature.unlink()
                result = self.run_script("sign-release-image.sh", **changes)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("\ncosign ", "\n" + self.log.read_text())
                self.assertFalse((self.repo / "artifacts/release-images.json").exists())
        result = self.run_script("sign-release-image.sh", FAIL_VERIFY="yes")
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("released and signed", result.stdout)
        self.assertNotIn("artifact upload", self.log.read_text())
        self.assertFalse((self.repo / "artifacts/release-images.json").exists())

    def test_retry_keeps_valid_existing_signature(self):
        result = self.run_script("sign-release-image.sh", SIGNATURE_EXISTS="yes")
        self.assertEqual(result.returncode, 0, result.stderr)
        log = self.log.read_text()
        self.assertIn("cosign verify", log)
        self.assertNotIn("cosign sign", log)
        self.assertNotIn("/manifests/", log)

    def test_existing_invalid_signature_and_registry_error_fail_closed(self):
        for status in ("200", "401", "500"):
            with self.subTest(status=status):
                result = self.run_script("sign-release-image.sh", MOCK_SIG_STATUS=status)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("cosign sign", self.log.read_text())

    def test_rejects_tag_outside_main(self):
        self.git("checkout", "-b", "other")
        (self.repo / "file").write_text("untrusted\n")
        self.git("commit", "-am", "untrusted")
        commit = self.git("rev-parse", "HEAD").strip()
        self.git("tag", "bb-worker-operator-image-v2.0.0")
        self.git("push", "origin", "bb-worker-operator-image-v2.0.0")
        for script in ("release.sh", "sign-release-image.sh"):
            result = self.run_script(script, BUILDKITE_TAG="bb-worker-operator-image-v2.0.0", BUILDKITE_COMMIT=commit)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("not reachable", result.stderr)
            self.assertFalse(self.log.exists())

    def test_scripts_isolate_and_cleanup_docker_config(self):
        dc_log = self.root / "docker_config.log"
        home = self.root / "home"
        (home / ".docker" / "buildx").mkdir(parents=True)
        for script in ("publish-image.sh", "release.sh", "sign-release-image.sh"):
            with self.subTest(script=script):
                dc_log.unlink(missing_ok=True)
                result = self.run_script(script, HOME=str(home), MOCK_DOCKER_CONFIG_LOG=str(dc_log))
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse((home / ".docker" / "config.json").exists())
                entries = [line.split(" ", 1) for line in dc_log.read_text().splitlines() if line.startswith("login ")]
                self.assertTrue(entries)
                for _, cfg_dir in entries:
                    self.assertTrue(cfg_dir)
                    self.assertNotEqual(Path(cfg_dir), home / ".docker")
                    self.assertFalse(Path(cfg_dir).exists(), f"temporary DOCKER_CONFIG leaked: {cfg_dir}")

    def test_gcloud_mounts_only_credentials_and_token_read_only(self):
        result = self.run_script("gcloud-access-token.sh")
        self.assertEqual(result.returncode, 0, result.stderr)
        run = self.log.read_text()
        self.assertEqual(run.count(" -v "), 2)
        for path in (self.creds, self.token_file):
            self.assertIn(f"-v {path}:{path}:ro", run)


if __name__ == "__main__":
    unittest.main()
