"""Tests scripts/check_forks.py on answers shaped like the GitHub API's."""
import contextlib
import io
import os
import pathlib
import sys
import unittest
import urllib.error
from unittest import mock

ROOT = pathlib.Path(__file__).parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
import check_forks  # noqa: E402

GROUPS = "/orgs/org/actions/runner-groups"
REPO = "/repos/org/app"
APPROVAL = f"{REPO}/actions/permissions/fork-pr-contributor-approval"
PRIVATE_FORKS = f"{REPO}/actions/permissions/fork-pr-workflows-private-repos"


def group(name="errand", public=False, **extra):
    return {"name": name, "allows_public_repositories": public, "inherited": False, **extra}


def groups(*found):
    return {"total_count": len(found), "runner_groups": list(found)}


SAFE = {GROUPS: groups(group()), REPO: {"private": False}, APPROVAL: {"approval_policy": "all_external_contributors"}}


def run(answers, *argv, token="SECRET"):
    """Exit status and output. An integer answer is an HTTP error."""
    def get(path, **_):
        answer = answers[path]
        if isinstance(answer, int):
            raise urllib.error.HTTPError(f"https://api.github.com{path}", answer, "SECRET", {}, io.BytesIO())
        if isinstance(answer, Exception):
            raise answer
        return answer

    out = io.StringIO()
    with (
        mock.patch.dict(os.environ, {"GH_TOKEN": token}),
        mock.patch.object(check_forks, "github", return_value=get),
        contextlib.redirect_stdout(out),
    ):
        status = check_forks.main(list(argv) or ["org/app"])
    return status, out.getvalue()


class Forks(unittest.TestCase):
    def test_closed_settings_pass(self):
        self.assertEqual(run(SAFE), (0, ""))

    def test_group_open_to_public_repositories(self):
        status, out = run({**SAFE, GROUPS: groups(group("other"), group(public=True))})
        self.assertEqual(status, 1)
        self.assertIn("https://github.com/organizations/org/settings/actions/runner-groups", out)
        self.assertIn("'Allow public repositories'", out)

    def test_inherited_group_is_changed_in_the_enterprise(self):
        status, out = run({**SAFE, GROUPS: groups(group(public=True, inherited=True))})
        self.assertEqual(status, 1)
        self.assertIn("enterprise", out)

    def test_other_groups_are_ignored(self):
        self.assertEqual(run({**SAFE, GROUPS: groups(group(), group("other", public=True))}), (0, ""))

    def test_group_name_ignores_case_and_can_be_chosen(self):
        answers = {**SAFE, GROUPS: groups(group("Default", public=True))}
        self.assertEqual(run(answers, "--group", "default", "org/app")[0], 1)

    def test_missing_group_is_not_reported_as_safe(self):
        status, out = run({**SAFE, GROUPS: groups(group("other"))})
        self.assertEqual(status, 0)
        self.assertIn("not checked", out)
        self.assertIn("RUNNER_GROUP", out)

    def test_public_repository_must_ask_for_every_outside_contributor(self):
        for policy in ("first_time_contributors", "first_time_contributors_new_to_github"):
            status, out = run({**SAFE, APPROVAL: {"approval_policy": policy}})
            self.assertEqual(status, 1)
            self.assertIn("https://github.com/org/app/settings/actions", out)
            self.assertIn("'Require approval for all external contributors'", out)

    def test_private_repository_must_not_run_fork_workflows(self):
        answers = {GROUPS: SAFE[GROUPS], REPO: {"private": True}}
        self.assertEqual(run({**answers, PRIVATE_FORKS: {"run_workflows_from_fork_pull_requests": False}}), (0, ""))
        status, out = run({**answers, PRIVATE_FORKS: {"run_workflows_from_fork_pull_requests": True}})
        self.assertEqual(status, 1)
        self.assertIn("'Run workflows from fork pull requests'", out)

    def test_missing_scope_is_explained_and_does_not_fail(self):
        for code in (403, 404):
            status, out = run({GROUPS: code, REPO: {"private": False}, APPROVAL: code})
            self.assertEqual(status, 0)
            self.assertEqual(out.count("not checked"), 2)
            self.assertIn("admin:org", out)
            self.assertIn("'repo' scope", out)
            self.assertNotIn("SECRET", out)

    def test_one_unreadable_setting_does_not_hide_an_open_one(self):
        status, out = run({**SAFE, GROUPS: 403, APPROVAL: {"approval_policy": "first_time_contributors"}})
        self.assertEqual(status, 1)
        self.assertIn("not checked", out)

    def test_other_errors_do_not_blame_the_scope(self):
        for error, text in ((401, "HTTP 401"), (urllib.error.URLError("SECRET"), "URLError")):
            status, out = run({GROUPS: error, REPO: error})
            self.assertEqual(status, 0)
            self.assertIn(text, out)
            self.assertNotIn("scope", out)
            self.assertNotIn("SECRET", out)

    def test_without_a_token_nothing_is_checked(self):
        status, out = run({}, token="")
        self.assertEqual(status, 0)
        self.assertIn("not checked", out)
        self.assertIn("GH_TOKEN", out)

    def test_an_organization_is_read_once(self):
        answers = {**SAFE, GROUPS: groups(group(public=True))}
        self.assertEqual(run(answers, "org/app", "org/app")[1].count("runner-groups"), 1)


if __name__ == "__main__":
    unittest.main()
