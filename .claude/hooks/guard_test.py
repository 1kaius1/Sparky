#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Tests for guard.py. Run: python3 -I .claude/hooks/guard_test.py

Each case feeds guard.py a PreToolUse payload the way Claude Code does and checks
the exit code (0 allow, 2 block). Branch cases use throwaway git repos in a temp
directory, never the real checkout.
"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

GUARD = os.path.join(os.path.dirname(os.path.abspath(__file__)), "guard.py")
# Built with chr() so this file stays ASCII (the guard would refuse the literals).
EM_DASH = chr(0x2014)
EN_DASH = chr(0x2013)
ROBOT = "\U0001F916"


def git(repo, *args):
    subprocess.run(["git", "-C", repo, *args], check=True, capture_output=True)


class GuardTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.project = os.path.realpath(self._tmp.name)
        git(self.project, "init", "-q", "-b", "master")

    def on_feature_branch(self):
        git(self.project, "checkout", "-q", "-b", "feat/example")

    def run_guard(self, tool_name, tool_input):
        payload = {"tool_name": tool_name, "tool_input": tool_input, "cwd": self.project}
        env = dict(os.environ, CLAUDE_PROJECT_DIR=self.project)
        return subprocess.run(
            [sys.executable, "-I", GUARD],
            input=json.dumps(payload), capture_output=True, text=True, env=env,
        )

    def bash(self, command):
        return self.run_guard("Bash", {"command": command})

    def assertBlocked(self, result):
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertTrue(result.stderr.strip())

    def assertAllowed(self, result):
        self.assertEqual(result.returncode, 0, result.stderr)

    # branches

    def test_commit_on_master_is_blocked(self):
        self.assertBlocked(self.bash('git commit -m "docs: change"'))

    def test_commit_on_feature_branch_is_allowed(self):
        self.on_feature_branch()
        self.assertAllowed(self.bash('git commit -m "docs: change"'))

    def test_push_on_master_is_blocked(self):
        self.assertBlocked(self.bash("git push origin feat/other"))

    def test_push_targeting_master_from_feature_branch_is_blocked(self):
        self.on_feature_branch()
        self.assertBlocked(self.bash("git push origin HEAD:master"))
        self.assertBlocked(self.bash("git push origin master"))

    def test_push_feature_branch_is_allowed(self):
        self.on_feature_branch()
        self.assertAllowed(self.bash("git push -u origin feat/example"))

    def test_branch_name_containing_master_is_not_confused_with_master(self):
        self.on_feature_branch()
        self.assertAllowed(self.bash("git push origin fix/master-lock"))

    def test_force_push_asks_the_user(self):
        self.on_feature_branch()
        result = self.bash("git push --force origin feat/example")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(
            json.loads(result.stdout)["hookSpecificOutput"]["permissionDecision"], "ask"
        )

    def test_force_with_lease_is_not_treated_as_force(self):
        self.on_feature_branch()
        result = self.bash("git push --force-with-lease origin feat/example")
        self.assertAllowed(result)
        self.assertEqual(result.stdout.strip(), "")

    # attribution

    def test_co_authored_by_trailer_is_blocked(self):
        self.on_feature_branch()
        message = "docs: change\n\nCo-Authored-By: Someone <a@example.com>"
        self.assertBlocked(self.bash(f"git commit -m '{message}'"))

    def test_generated_with_line_in_pr_body_is_blocked(self):
        self.on_feature_branch()
        self.assertBlocked(
            self.bash("gh pr create --title t --body 'Generated with [Claude Code](x)'")
        )

    def test_session_link_and_robot_emoji_are_blocked(self):
        self.on_feature_branch()
        self.assertBlocked(self.bash("gh pr create --body 'https://claude.ai/code/session_x'"))
        self.assertBlocked(self.bash(f"gh pr create --body '{ROBOT} made this'"))

    def test_plain_commit_message_is_allowed(self):
        self.on_feature_branch()
        self.assertAllowed(self.bash("git commit -m 'feat: add the thing'"))

    def test_attribution_text_outside_commit_and_pr_commands_is_ignored(self):
        self.on_feature_branch()
        self.assertAllowed(self.bash("grep -rn 'Co-Authored-By' docs/"))

    # file content

    def test_new_em_dash_in_edit_is_blocked(self):
        path = os.path.join(self.project, "notes.md")
        result = self.run_guard(
            "Edit", {"file_path": path, "old_string": "a - b", "new_string": f"a {EM_DASH} b"}
        )
        self.assertBlocked(result)

    def test_each_kind_of_non_ascii_character_is_blocked(self):
        path = os.path.join(self.project, "notes.md")
        cases = {
            "en-dash": f"1{EN_DASH}2",
            "curly quote": "it" + chr(0x2019) + "s",
            "curly double quote": chr(0x201C) + "quoted" + chr(0x201D),
            "ellipsis character": "wait" + chr(0x2026),
            "non-breaking space": "a" + chr(0xA0) + "b",
            "accented letter": "caf" + chr(0xE9),
        }
        for name, text in cases.items():
            with self.subTest(name):
                result = self.run_guard(
                    "Edit", {"file_path": path, "old_string": "x", "new_string": text}
                )
                self.assertBlocked(result)

    def test_plain_ascii_punctuation_is_allowed(self):
        path = os.path.join(self.project, "notes.md")
        text = "a - b, it's \"quoted\"... done (1-2) <tag> `code`"
        result = self.run_guard(
            "Edit", {"file_path": path, "old_string": "x", "new_string": text}
        )
        self.assertAllowed(result)

    def test_block_message_names_the_offending_character(self):
        path = os.path.join(self.project, "notes.md")
        result = self.run_guard(
            "Edit", {"file_path": path, "old_string": "x", "new_string": f"a {EM_DASH} b"}
        )
        self.assertIn("EM DASH", result.stderr)

    def test_edit_that_keeps_an_existing_em_dash_is_allowed(self):
        path = os.path.join(self.project, "notes.md")
        result = self.run_guard(
            "Edit",
            {"file_path": path, "old_string": f"a {EM_DASH} b", "new_string": f"a {EM_DASH} c"},
        )
        self.assertAllowed(result)

    def test_write_of_new_file_with_emoji_is_blocked(self):
        path = os.path.join(self.project, "notes.md")
        self.assertBlocked(self.run_guard("Write", {"file_path": path, "content": f"hi {ROBOT}"}))

    def test_write_outside_the_project_is_ignored(self):
        with tempfile.TemporaryDirectory() as other:
            path = os.path.join(os.path.realpath(other), "memory.md")
            self.assertAllowed(
                self.run_guard("Write", {"file_path": path, "content": f"a {EM_DASH} b"})
            )

    def test_go_test_files_may_hold_non_ascii_fixtures(self):
        path = os.path.join(self.project, "thing_test.go")
        text = "// SPDX-License-Identifier: AGPL-3.0-or-later\n\nvar s = \"caf" + chr(0xE9) + "\"\n"
        self.assertAllowed(self.run_guard("Write", {"file_path": path, "content": text}))
        self.assertAllowed(
            self.run_guard(
                "Edit", {"file_path": path, "old_string": "x", "new_string": "caf" + chr(0xE9)}
            )
        )

    def test_the_test_file_exemption_covers_go_tests_only(self):
        path = os.path.join(self.project, "thing.go")
        text = "// SPDX-License-Identifier: AGPL-3.0-or-later\n\nvar s = \"caf" + chr(0xE9) + "\"\n"
        self.assertBlocked(self.run_guard("Write", {"file_path": path, "content": text}))

    def test_new_go_test_file_still_needs_the_license_header(self):
        path = os.path.join(self.project, "thing_test.go")
        self.assertBlocked(
            self.run_guard("Write", {"file_path": path, "content": "package thing\n"})
        )

    # license header

    def test_new_go_file_without_header_is_blocked(self):
        path = os.path.join(self.project, "thing.go")
        self.assertBlocked(
            self.run_guard("Write", {"file_path": path, "content": "package thing\n"})
        )

    def test_new_go_file_with_header_is_allowed(self):
        path = os.path.join(self.project, "thing.go")
        content = "// SPDX-License-Identifier: AGPL-3.0-or-later\n\npackage thing\n"
        self.assertAllowed(self.run_guard("Write", {"file_path": path, "content": content}))

    def test_rewriting_an_existing_go_file_is_not_checked_for_the_header(self):
        path = os.path.join(self.project, "thing.go")
        with open(path, "w", encoding="utf-8") as f:
            f.write("package thing\n")
        self.assertAllowed(
            self.run_guard("Write", {"file_path": path, "content": "package thing\n// x\n"})
        )

    # robustness

    def test_garbage_input_fails_open(self):
        result = subprocess.run(
            [sys.executable, "-I", GUARD], input="not json", capture_output=True, text=True
        )
        self.assertEqual(result.returncode, 1)  # shown to the user, not a block


if __name__ == "__main__":
    unittest.main()
