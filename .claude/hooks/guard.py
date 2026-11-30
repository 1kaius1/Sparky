#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""PreToolUse guard for the mechanical rules in CLAUDE.md.

Registered in .claude/settings.json for the Bash, Write and Edit tools. It turns
rules that were only advice into enforced ones:

  - no commit or push on master, and no push that targets master
  - no AI-attribution text in commit messages, PR titles/bodies or comments
  - no new non-ASCII character (em/en-dashes, curly quotes, emoji, ...) in files
    written inside the project, except in Go test files (_test.go)
  - no new .go file without the SPDX license header
  - a force push is put to the user instead of running

A block is exit code 2 with the reason on stderr (Claude sees it). A force push
returns an "ask" decision so the user chooses. Any internal error exits 1, which
is shown but does not block, so a bug here can never lock a session out.
"""
import json
import os
import re
import shlex
import subprocess
import sys
import unicodedata

LICENSE_LINE = "SPDX-License-Identifier: AGPL-3.0-or-later"
PROTECTED_BRANCHES = ("master", "main")

# Project files are ASCII only. Checking for "not ASCII" rather than listing bad
# characters also catches curly quotes, the ellipsis character, non-breaking
# spaces and accented letters, with nothing to keep up to date.
NON_ASCII = re.compile(r"[^\x00-\x7F]")

# Files whose content is not ours to police.
SKIP_PATH_PARTS = ("/.git/", "/node_modules/", "/vendor/")
SKIP_SUFFIXES = (".min.js", ".min.css", "go.sum")

# Go tests may hold literal non-ASCII text: fixtures that check Unicode handling
# (clipping mid-character, header injection, name sanitizing) are the point of the
# test. Only the ASCII check is waived; the license header is still required.
NON_ASCII_EXEMPT_SUFFIX = "_test.go"

ATTRIBUTION_PATTERNS = (
    re.compile(r"(?im)^\s*co-authored-by:"),
    re.compile(r"(?i)generated with \[?claude"),
    re.compile(r"(?i)claude\.com/claude-code"),
    re.compile(r"(?i)claude\.ai/code/session"),
    re.compile("\U0001F916"),
)

# A command that writes a commit message or PR/issue text.
TEXT_COMMAND = re.compile(
    r"(?:^|[;&|(\n])\s*(?:git\s+(?:-\S+\s+\S+\s+)*commit\b|gh\s+(?:pr|issue)\s+(?:create|edit|comment|review)\b)"
)
GIT_COMMIT = re.compile(r"(?:^|[;&|(\n])\s*git\s+(?:-\S+\s+\S+\s+)*commit\b")
GIT_PUSH = re.compile(r"(?:^|[;&|(\n])\s*git\s+(?:-\S+\s+\S+\s+)*push\b([^\n;&|]*)")


def deny(reason):
    print(reason, file=sys.stderr)
    sys.exit(2)


def ask(reason):
    print(json.dumps({
        "hookSpecificOutput": {
            "hookEventName": "PreToolUse",
            "permissionDecision": "ask",
            "permissionDecisionReason": reason,
        }
    }))
    sys.exit(0)


def current_branch(cwd):
    out = subprocess.run(
        ["git", "-C", cwd, "branch", "--show-current"],
        capture_output=True, text=True, timeout=10,
    )
    return out.stdout.strip()


def check_bash(command, cwd):
    if TEXT_COMMAND.search(command):
        for pattern in ATTRIBUTION_PATTERNS:
            if pattern.search(command):
                deny(
                    "Blocked: AI-attribution text (a Co-Authored-By trailer, a "
                    "'Generated with' line, a session link or a robot emoji) is "
                    "never allowed in commits or PRs in this project. See "
                    "CLAUDE.md Non-Negotiable Rules. Remove it and retry."
                )

    branch = current_branch(cwd) if cwd else ""

    if GIT_COMMIT.search(command) and branch in PROTECTED_BRANCHES:
        deny(
            f"Blocked: you are on '{branch}'. Never commit directly to {branch}. "
            "Create a feature branch named type/short-description first "
            "(CLAUDE.md Non-Negotiable Rules)."
        )

    for match in GIT_PUSH.finditer(command):
        try:
            tokens = shlex.split(match.group(1))
        except ValueError:
            tokens = match.group(1).split()
        args = [t for t in tokens if not t.startswith("-")]
        refspecs = args[1:]  # args[0] is the remote
        targets = {r.lstrip("+").split(":")[-1].removeprefix("refs/heads/") for r in refspecs}
        if branch in PROTECTED_BRANCHES or targets & set(PROTECTED_BRANCHES):
            deny(
                "Blocked: never push to master. Push a feature branch and open a "
                "pull request instead (CLAUDE.md Non-Negotiable Rules)."
            )
        forced = any(
            t in ("-f", "--force") or t.startswith("--force=") for t in tokens
        ) or any(r.startswith("+") for r in refspecs)
        if forced:
            ask(
                "This is a force push. CLAUDE.md says never force-push commits "
                "that have been shared. Confirm the branch is unshared."
            )


def count_flagged(text):
    return len(NON_ASCII.findall(text))


def check_file_write(tool_name, tool_input, project_dir):
    path = tool_input.get("file_path", "")
    if not path or not path.startswith(project_dir.rstrip("/") + "/"):
        return  # memory files, scratchpad and the like are not project files
    if any(part in path for part in SKIP_PATH_PARTS) or path.endswith(SKIP_SUFFIXES):
        return

    if tool_name == "Write":
        new = tool_input.get("content", "")
        exists = os.path.exists(path)
        try:
            old = open(path, encoding="utf-8").read() if exists else ""
        except (OSError, UnicodeDecodeError):
            old = ""
        if path.endswith(".go") and not exists:
            head = "\n".join(new.splitlines()[:10])
            if LICENSE_LINE not in head:
                deny(
                    f"Blocked: new Go file must start with '// {LICENSE_LINE}' "
                    "(CLAUDE.md License Headers)."
                )
    else:  # Edit
        new = tool_input.get("new_string", "")
        old = tool_input.get("old_string", "")

    # Counting rather than rejecting any non-ASCII keeps a file that already has
    # some editable: only an edit that adds more is refused.
    if path.endswith(NON_ASCII_EXEMPT_SUFFIX):
        return
    if count_flagged(new) > count_flagged(old):
        found = sorted({f"U+{ord(c):04X} {unicodedata.name(c, 'unnamed')}" for c in NON_ASCII.findall(new)})
        deny(
            "Blocked: project files are ASCII only, and this adds non-ASCII "
            f"characters: {'; '.join(found)}. Use a plain hyphen, straight "
            "quotes, '...' and no emoji. If a non-ASCII value is genuinely needed "
            "(a test fixture, say), use Go byte escapes (\\xc3\\xa9) or Python "
            "chr(0x00E9). Do not type the literal character or a backslash-u escape: "
            "the Write and Edit tools decode that into the literal character "
            "(CLAUDE.md Character Usage and Formatting)."
        )


def main():
    payload = json.load(sys.stdin)
    tool_name = payload.get("tool_name", "")
    tool_input = payload.get("tool_input", {}) or {}
    cwd = payload.get("cwd", "") or os.environ.get("CLAUDE_PROJECT_DIR", "")
    project_dir = os.environ.get("CLAUDE_PROJECT_DIR") or cwd

    if tool_name == "Bash":
        check_bash(tool_input.get("command", ""), cwd)
    elif tool_name in ("Write", "Edit"):
        check_file_write(tool_name, tool_input, project_dir)


if __name__ == "__main__":
    try:
        main()
    except SystemExit:
        raise
    except Exception as exc:  # fail open: never lock a session out over a hook bug
        print(f"guard.py error (not blocking): {exc!r}", file=sys.stderr)
        sys.exit(1)
