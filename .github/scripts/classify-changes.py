#!/usr/bin/env python3
"""Classify changed paths for the PR workflow's suite selection.

Reads the GitHub Actions event variables and writes js/native/native_ui/
windows_keypool/phone_e2e/phone_mygo/release_only to $GITHUB_OUTPUT.
Pull requests and push-to-main runs use the changed files; a release-only
commit (changelog plus version constants/fields) skips the macOS view-test
matrix and runs version-check on Ubuntu instead. CI and workflow changes
fail open to every suite.
"""

import fnmatch
import json
import os
import re
import subprocess
import sys

ALL_TRUE = {
    "js": True,
    "native": True,
    "native_ui": True,
    "windows_keypool": True,
    "phone_e2e": True,
    "phone_mygo": True,
    "release_only": False,
}

# Workflow, action and CI-script changes can affect any suite.
CI_PREFIXES = (".github/", "scripts/")

RULES = {
    "js": [
        "apps/mobile/**",
        "packages/**",
        "tests/**",
        "package.json",
        "pnpm-lock.yaml",
        "pnpm-workspace.yaml",
        "tsconfig.json",
        "vitest.config.ts",
        ".oxlintrc.json",
        ".oxfmtrc.json",
    ],
    "native": [
        "apps/native/**",
        "go.work",
    ],
    # Exact `go list -deps` closure of the 5 Windows-tested packages.
    "windows_keypool": [
        "apps/native/pkg/droidhook/**",
        "apps/native/pkg/keypool/**",
        "apps/native/pkg/llmproxy/**",
        "apps/native/pkg/host/**",
        "apps/native/pkg/gateway/**",
        "apps/native/pkg/sessions/**",
        "apps/native/pkg/sessiontimes/**",
        "apps/native/pkg/brand/**",
        "apps/native/pkg/dashkit/**",
        "apps/native/pkg/icons/**",
        "apps/native/pkg/kit/**",
        "apps/native/pkg/l10n/**",
        "apps/native/pkg/theme/**",
        "apps/native/internal/llmusage/**",
        "apps/native/internal/relay/**",
        "apps/native/assets/**",
        "apps/native/go.mod",
        "apps/native/go.sum",
        "go.work",
    ],
    # Includes apps/native/mygo.json because app.config.ts and fixtures.ts assert version parity.
    "phone_e2e": [
        "apps/mobile/**",
        "packages/daemon-layer/**",
        "tests/**",
        "apps/native/mygo.json",
        "package.json",
        "pnpm-lock.yaml",
        "pnpm-workspace.yaml",
    ],
    # Go code in apps/native/phone is also type-checked by go-checks (`go vet ./apps/native/...`).
    "phone_mygo": [
        "apps/native/phone/**",
        "apps/native/go.mod",
        "apps/native/go.sum",
        "go.work",
    ],
}

# A release commit (scripts/release.sh) changes only the changelog and the
# version constants/fields. Its identity tests run in version-check on Ubuntu.
RELEASE_FILES = {
    "CHANGELOG.md",
    "apps/native/main.go",
    "apps/native/mygo.json",
    "apps/native/phone/main.go",
    "apps/native/phone/mygo.json",
}
RELEASE_GO_RE = re.compile(r'^const devVersion = "[^"]*"$')
# Top-level fields in mygo.json are indented by two spaces; nested objects
# (such as updates.version) are indented further and must not match.
RELEASE_JSON_RE = re.compile(r'^  "version": "[^"]*",?$')


def emit(flags, out_path=None):
    out_path = out_path or os.environ["GITHUB_OUTPUT"]
    with open(out_path, "a") as f:
        for k, v in flags.items():
            val = "true" if v else "false"
            print(f"{k}={val}")
            f.write(f"{k}={val}\n")


def matches_any(path, patterns):
    for pat in patterns:
        if pat.endswith("/**"):
            prefix = pat[:-3]
            if path == prefix or path.startswith(prefix + "/"):
                return True
        elif fnmatch.fnmatch(path, pat):
            return True
    return False


def is_release_only(infos):
    if not infos:
        return False
    names = [f.get("filename", "") for f in infos]
    if not all(name in RELEASE_FILES for name in names):
        return False
    if len(set(names)) != len(names):
        return False
    version_changed = False
    for f in infos:
        name = f.get("filename", "")
        if f.get("status") != "modified" or f.get("previous_filename"):
            return False
        if name == "CHANGELOG.md":
            continue
        patch = f.get("patch")
        if not patch:
            return False
        changed = [
            line
            for line in patch.splitlines()
            if (line.startswith("+") or line.startswith("-"))
            and not line.startswith("+++")
            and not line.startswith("---")
        ]
        removed = [line[1:] for line in changed if line.startswith("-")]
        added = [line[1:] for line in changed if line.startswith("+")]
        if len(removed) != 1 or len(added) != 1:
            return False
        pattern = RELEASE_GO_RE if name.endswith(".go") else RELEASE_JSON_RE
        if not pattern.match(removed[0]) or not pattern.match(added[0]):
            return False
        version_changed = True
    return version_changed


def classify(files, release_only=False):
    flags = {
        key: any(matches_any(f, pats) for f in files)
        for key, pats in RULES.items()
    }
    flags["native_ui"] = flags["native"] and not release_only
    flags["release_only"] = release_only
    return flags


def fetch_pr_files(repo, pr):
    raw = subprocess.check_output(
        ["gh", "api", "--paginate", f"repos/{repo}/pulls/{pr}/files", "--jq", ".[].filename"],
        text=True,
    )
    return [line.strip() for line in raw.splitlines() if line.strip()]


def fetch_push_files(repo, before, head):
    raw = subprocess.check_output(
        ["gh", "api", f"repos/{repo}/compare/{before}...{head}"],
        text=True,
    )
    return json.loads(raw)


def main():
    event = os.environ.get("EVENT_NAME", "")
    repo = os.environ.get("REPO", "")

    def fail_open(message):
        print(f"::warning::{message}; failing open to run all suites.")
        emit(ALL_TRUE)
        return 0

    files = []
    release_only = False

    if event == "pull_request":
        pr = os.environ.get("PR_NUMBER", "")
        try:
            files = fetch_pr_files(repo, pr)
        except Exception as exc:
            return fail_open(f"Failed to fetch PR files ({exc})")
        if not files:
            return fail_open("No PR files were returned")
    elif event == "push":
        before = os.environ.get("PUSH_BEFORE", "")
        head = os.environ.get("PUSH_HEAD", "")
        if not before or set(before) == {"0"} or not head:
            return fail_open("The push has no usable before/head range")
        try:
            data = fetch_push_files(repo, before, head)
        except Exception as exc:
            return fail_open(f"Failed to fetch the push comparison ({exc})")
        status = data.get("status")
        if status not in ("ahead", "identical"):
            return fail_open(f"The push comparison is {status!r}")
        infos = data.get("files") or []
        if len(infos) >= 300:
            return fail_open("The push comparison reached GitHub's 300-file limit")
        files = [f.get("filename", "") for f in infos if f.get("filename")]
        if not files:
            return fail_open("No changed files were returned for the push")
        release_only = is_release_only(infos)
    else:
        emit(ALL_TRUE)
        return 0

    if any(path.startswith(CI_PREFIXES) for path in files):
        emit(ALL_TRUE)
        return 0

    emit(classify(files, release_only))
    return 0


if __name__ == "__main__":
    sys.exit(main())
