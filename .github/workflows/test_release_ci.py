import json
import os
import pathlib
import subprocess
import tempfile
import unittest


GATE = pathlib.Path(__file__).resolve().with_name("check-release-ci.sh")
TAG = "v1.2.3-rc.4"
REPO = "owner/project"
RUN_URL = f"https://github.com/{REPO}/actions/runs/123"
MAX_COMMAND_SECONDS = 15
GIT_IDENTITY = ("-c", "user.name=baaaaaaaka",
                "-c", "user.email=204809183+baaaaaaaka@users.noreply.github.com")
FAKE_GH = """#!/usr/bin/env bash
set -euo pipefail
[[ $# == 14 && $1 == api && $2 == --method && $3 == GET &&
   $4 == "repos/$GITHUB_REPOSITORY/actions/workflows/ci.yml/runs" &&
   $5 == -f && $6 == "head_sha=$VERIFIED_COMMIT" && $7 == -f &&
   $9 == -f && ${10} == status=success && ${11} == -F &&
   ${12} == per_page=1 && ${13} == --jq ]]
event=${8#event=}
printf '%s\\n' "$event" >> calls
[[ $event != "${GH_FAIL_EVENT:-}" ]] || { echo "API unavailable" >&2; exit 7; }
jq "${14}" "$event.json"
"""


class ReleaseCIGateTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="pih-release-gate-")
        self.addCleanup(directory.cleanup)
        self.root = pathlib.Path(directory.name)
        self.git("init", "-q")
        self.git("commit", "-qm", "release target", "--allow-empty")
        self.git("tag", "-am", "annotated release", TAG)
        self.commit = self.git("rev-parse", "HEAD").strip()
        gh = self.root / "gh"
        gh.write_text(FAKE_GH, encoding="utf-8")
        gh.chmod(0o700)

    def test_release_gate_accepts_only_successful_ci_runs(self):
        success = {"status": "completed", "conclusion": "success", "html_url": RUN_URL}
        failure = dict(success, conclusion="failure")
        pending = dict(success, status="in_progress", conclusion=None)
        cases = (
            ([success], [], ["push"], 0),
            ([failure], [success], ["push", "workflow_dispatch"], 0),
            ([pending], [failure], ["push", "workflow_dispatch"], 1),
            ([], [], ["push", "workflow_dispatch"], 1),
        )
        for push, dispatch, calls, status in cases:
            with self.subTest(push=push, dispatch=dispatch):
                (self.root / "calls").write_text("", encoding="utf-8")
                self.write_runs("push", push)
                self.write_runs("workflow_dispatch", dispatch)
                run = self.gate()
                self.assertEqual(run.returncode, status, run.stderr)
                self.assertEqual((self.root / "calls").read_text().splitlines(), calls)
                self.assertIn(RUN_URL if status == 0 else "Let CI pass",
                              run.stdout if status == 0 else run.stderr)

    def test_api_error_blocks_release(self):
        run = self.gate(GH_FAIL_EVENT="push")
        self.assertEqual(run.returncode, 7, run.stderr)
        self.assertIn("API unavailable", run.stderr)

    def test_checkout_must_match_the_tag(self):
        self.git("commit", "-qm", "different commit", "--allow-empty")
        run = self.gate()
        self.assertEqual(run.returncode, 1, run.stderr)
        self.assertIn("checkout is at a different commit", run.stderr)
        self.assertFalse((self.root / "calls").exists())

    def write_runs(self, event, runs):
        (self.root / f"{event}.json").write_text(json.dumps({"workflow_runs": runs}), encoding="utf-8")

    def git(self, *args):
        return subprocess.check_output(["git", *GIT_IDENTITY, *args], cwd=self.root,
                                       text=True, timeout=MAX_COMMAND_SECONDS)

    def gate(self, **overrides):
        env = dict(os.environ, PATH=f"{self.root}{os.pathsep}{os.environ['PATH']}",
                   GITHUB_REF_NAME=TAG, GITHUB_REPOSITORY=REPO, VERIFIED_COMMIT=self.commit,
                   GH_FAIL_EVENT="")
        env.update(overrides)
        return subprocess.run(["bash", str(GATE)], cwd=self.root, env=env, text=True,
                              capture_output=True, timeout=MAX_COMMAND_SECONDS)


if __name__ == "__main__":
    unittest.main()
