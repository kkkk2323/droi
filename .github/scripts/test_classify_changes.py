#!/usr/bin/env python3
"""Tests for classify-changes.py, run with python3 -m unittest discover."""

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("classify-changes.py")

FLAG_NAMES = (
    "js",
    "native",
    "native_ui",
    "windows_keypool",
    "phone_e2e",
    "phone_mygo",
    "release_only",
)


class ClassifyChangesTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="classify-changes-")
        self.addCleanup(self.tmp.cleanup)
        root = Path(self.tmp.name)
        self.out = root / "github-output"
        self.out.write_text("")
        bin_dir = root / "bin"
        bin_dir.mkdir()
        fake_gh = bin_dir / "gh"
        fake_gh.write_text(
            """#!/usr/bin/env python3
import json, os, sys
mode = os.environ.get("FAKE_GH_MODE", "ok")
if mode == "error":
    sys.stderr.write("boom\\n")
    sys.exit(1)
if mode == "pr":
    for name in json.loads(os.environ["FAKE_GH_DATA"]):
        print(name)
elif mode == "compare":
    sys.stdout.write(os.environ["FAKE_GH_DATA"])
else:
    sys.stderr.write("unexpected gh call\\n")
    sys.exit(2)
"""
        )
        fake_gh.chmod(0o755)
        self.env = os.environ.copy()
        self.env["PATH"] = str(bin_dir) + os.pathsep + self.env["PATH"]
        self.env["GITHUB_OUTPUT"] = str(self.out)
        self.env["EVENT_NAME"] = "pull_request"
        self.env["REPO"] = "kkkk2323/droi"
        self.env["PR_NUMBER"] = "123"
        self.env["PUSH_BEFORE"] = "1" * 40
        self.env["PUSH_HEAD"] = "2" * 40

    def run_classifier(
        self,
        event,
        *,
        pr_files=None,
        compare=None,
        before="1" * 40,
        head="2" * 40,
        gh_mode=None,
    ):
        self.out.write_text("")
        self.env["EVENT_NAME"] = event
        self.env["PUSH_BEFORE"] = before
        self.env["PUSH_HEAD"] = head
        if pr_files is not None:
            self.env["FAKE_GH_MODE"] = gh_mode or "pr"
            self.env["FAKE_GH_DATA"] = json.dumps(pr_files)
        elif compare is not None:
            self.env["FAKE_GH_MODE"] = gh_mode or "compare"
            self.env["FAKE_GH_DATA"] = (
                compare if isinstance(compare, str) else json.dumps(compare)
            )
        elif gh_mode:
            self.env["FAKE_GH_MODE"] = gh_mode
        result = subprocess.run(
            [sys.executable, str(SCRIPT)],
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(
            result.returncode,
            0,
            f"classifier failed: stdout={result.stdout!r} stderr={result.stderr!r}",
        )
        flags = {}
        for line in self.out.read_text().splitlines():
            key, value = line.split("=", 1)
            flags[key] = value
        self.assertEqual(set(flags), set(FLAG_NAMES))
        return flags

    def expected(self, **overrides):
        flags = {name: "false" for name in FLAG_NAMES}
        for key, value in overrides.items():
            flags[key] = "true" if value else "false"
        return flags

    def release_files(self):
        return [
            {
                "filename": "CHANGELOG.md",
                "status": "modified",
                "patch": "@@ -1,2 +1,4 @@\n # Changelog\n+\n+## 1.2.3 - 2026-12-28\n+\n",
            },
            {
                "filename": "apps/native/main.go",
                "status": "modified",
                "patch": '@@ -7 +7 @@\n-const devVersion = "1.2.2"\n+const devVersion = "1.2.3"',
            },
            {
                "filename": "apps/native/mygo.json",
                "status": "modified",
                "patch": '@@ -5 +5 @@\n-  "version": "1.2.2",\n+  "version": "1.2.3",',
            },
            {
                "filename": "apps/native/phone/main.go",
                "status": "modified",
                "patch": '@@ -25 +25 @@\n-const devVersion = "1.2.2"\n+const devVersion = "1.2.3"',
            },
            {
                "filename": "apps/native/phone/mygo.json",
                "status": "modified",
                "patch": '@@ -5 +5 @@\n-  "version": "1.2.2",\n+  "version": "1.2.3",',
            },
        ]

    def push(self, files, **kw):
        return self.run_classifier(
            "push", compare={"status": "ahead", "files": files}, **kw
        )

    # Pull request path classification.

    def test_pull_request_native_app_change(self):
        got = self.run_classifier(
            "pull_request", pr_files=["apps/native/internal/app/view.go"]
        )
        self.assertEqual(got, self.expected(native=True, native_ui=True))

    def test_pull_request_mobile_change(self):
        got = self.run_classifier(
            "pull_request", pr_files=["apps/mobile/src/a.ts"]
        )
        self.assertEqual(got, self.expected(js=True, phone_e2e=True))

    def test_pull_request_host_package_change(self):
        got = self.run_classifier(
            "pull_request", pr_files=["apps/native/pkg/host/x.go"]
        )
        self.assertEqual(
            got,
            self.expected(native=True, native_ui=True, windows_keypool=True),
        )

    def test_pull_request_relay_package_change(self):
        got = self.run_classifier(
            "pull_request", pr_files=["apps/native/pkg/relay/server.go"]
        )
        self.assertEqual(
            got,
            self.expected(native=True, native_ui=True, windows_keypool=True),
        )

    def test_pull_request_docs_only(self):
        got = self.run_classifier("pull_request", pr_files=["README.md"])
        self.assertEqual(got, self.expected())

    def test_pull_request_fetch_error_fails_open(self):
        got = self.run_classifier("pull_request", gh_mode="error")
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_pull_request_empty_files_fails_open(self):
        got = self.run_classifier("pull_request", pr_files=[])
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_pull_request_workflow_change_fails_open(self):
        got = self.run_classifier(
            "pull_request", pr_files=[".github/workflows/release.yml"]
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    # Release-only detection.

    def test_push_release_only(self):
        got = self.push(self.release_files())
        self.assertEqual(
            got,
            self.expected(
                native=True,
                phone_e2e=True,
                phone_mygo=True,
                release_only=True,
            ),
        )

    def test_push_changelog_only_runs_nothing(self):
        got = self.push([self.release_files()[0]])
        self.assertEqual(got, self.expected())

    def test_push_partial_version_files_is_release_only(self):
        files = self.release_files()
        got = self.push([files[1], files[2]])
        self.assertEqual(
            got,
            self.expected(native=True, phone_e2e=True, release_only=True),
        )

    # CI and workflow paths fail open (P1-1).

    def test_push_release_workflow_only_fails_open(self):
        got = self.push(
            [
                {
                    "filename": ".github/workflows/release.yml",
                    "status": "modified",
                    "patch": "@@ -1 +1 @@\n-x\n+y",
                }
            ]
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_release_workflow_and_readme_fails_open(self):
        got = self.push(
            [
                {"filename": ".github/workflows/release.yml", "status": "modified"},
                {"filename": "README.md", "status": "modified"},
            ]
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_pr_workflow_only_fails_open(self):
        got = self.push([{"filename": ".github/workflows/pr.yml", "status": "modified"}])
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_classifier_script_only_fails_open(self):
        got = self.push(
            [{"filename": ".github/scripts/classify-changes.py", "status": "modified"}]
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_release_script_only_fails_open(self):
        got = self.push([{"filename": "scripts/release.sh", "status": "modified"}])
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    # Hardened release-only checks (P2-1).

    def test_push_renamed_changelog_rejected(self):
        files = self.release_files()
        files[0] = {
            "filename": "CHANGELOG.md",
            "status": "renamed",
            "previous_filename": "apps/native/foo.go",
            "patch": "@@ -1 +1 @@\n-x\n+y",
        }
        got = self.push(files)
        self.assertEqual(
            got,
            self.expected(
                native=True,
                native_ui=True,
                phone_e2e=True,
                phone_mygo=True,
            ),
        )

    def test_push_modified_with_previous_filename_rejected(self):
        files = self.release_files()
        files[2]["previous_filename"] = "apps/native/old.json"
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_added_version_file_rejected(self):
        files = self.release_files()
        files[2]["status"] = "added"
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_removed_version_file_rejected(self):
        files = self.release_files()
        files[2]["status"] = "removed"
        files[2].pop("patch")
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_nested_version_rejected(self):
        files = self.release_files()
        files[2]["patch"] = (
            '@@ -10,3 +10,3 @@\n   "updates": {\n'
            '-    "version": "1.0.0",\n+    "version": "9.9.9",\n   }'
        )
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_public_key_change_rejected(self):
        files = self.release_files()
        files[2]["patch"] = (
            '@@ -10 +10 @@\n-    "publicKey": "a",\n+    "publicKey": "b",'
        )
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_main_logic_change_rejected(self):
        files = self.release_files()
        files[1]["patch"] = '@@ -9 +9 @@\n-func main() {\n+func main() { // changed'
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_extra_hunk_rejected(self):
        files = self.release_files()
        files[1]["patch"] = (
            '@@ -7 +7 @@\n-const devVersion = "1.2.2"\n+const devVersion = "1.2.3"\n'
            "@@ -9 +9 @@\n-func main() {\n+func main() { // x"
        )
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_missing_patch_rejected(self):
        files = self.release_files()
        files[2].pop("patch")
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_release_with_extra_file_rejected(self):
        files = self.release_files() + [
            {
                "filename": "apps/native/internal/app/view.go",
                "status": "modified",
                "patch": "@@ -1 +1 @@\n-x\n+y",
            }
        ]
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    def test_push_two_top_level_version_lines_rejected(self):
        files = self.release_files()
        files[2]["patch"] = (
            '@@ -5,2 +5,3 @@\n-  "version": "1.2.2",\n+  "version": "1.2.3",\n'
            '+  "version": "1.2.3",'
        )
        got = self.push(files)
        self.assertFalse(got["release_only"] == "true")
        self.assertTrue(got["native_ui"] == "true")

    # Compare API boundaries and fail-open.

    def test_push_normal_native_change(self):
        got = self.push(
            [{"filename": "apps/native/internal/app/view.go", "status": "modified"}]
        )
        self.assertEqual(got, self.expected(native=True, native_ui=True))

    def test_push_phone_change_triggers_phone_mygo(self):
        got = self.push(
            [{"filename": "apps/native/phone/pairing.go", "status": "modified"}]
        )
        self.assertEqual(
            got,
            self.expected(native=True, native_ui=True, phone_mygo=True),
        )

    def test_push_300_files_fails_open(self):
        files = [
            {"filename": f"apps/native/f{i}.go", "status": "modified"}
            for i in range(300)
        ]
        got = self.push(files)
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_zero_before_fails_open(self):
        got = self.run_classifier(
            "push",
            compare={"status": "ahead", "files": self.release_files()},
            before="0" * 40,
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_compare_error_fails_open(self):
        got = self.run_classifier("push", gh_mode="error")
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_diverged_fails_open(self):
        got = self.run_classifier(
            "push", compare={"status": "diverged", "files": self.release_files()}
        )
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_push_identical_no_files_fails_open(self):
        got = self.run_classifier("push", compare={"status": "identical", "files": []})
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))

    def test_workflow_dispatch_fails_open(self):
        got = self.run_classifier("workflow_dispatch")
        self.assertEqual(got, self.expected(**{n: True for n in FLAG_NAMES if n != "release_only"}))


if __name__ == "__main__":
    unittest.main()
