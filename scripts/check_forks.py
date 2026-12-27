#!/usr/bin/env python3
"""Check that GitHub's settings keep fork pull requests off errand's runners.

Prints one line for each setting to change and exits 1 if there are any. A
setting that GH_TOKEN cannot read is reported as not checked and does not fail.
`make doctor` runs this.

Environment:
  GH_TOKEN  reads the settings; needs the admin:org and repo scopes
"""

import argparse
import http.client
import os
import sys
import urllib.error

from report import github, pages, problem


def check_group(get, org, name):
    """The change that closes the runner group to public repositories, or None."""
    for group in pages(get, f"/orgs/{org}/actions/runner-groups", "runner_groups"):
        if group["name"].lower() != name.lower():
            continue
        if not group["allows_public_repositories"]:
            return None
        where = f"https://github.com/organizations/{org}/settings/actions/runner-groups"
        if group.get("inherited"):
            where = "the enterprise that owns the group, under Policies > Actions > Runner groups"
        return f"runner group '{group['name']}' of {org} is open to forks: clear 'Allow public repositories' at {where}"
    raise LookupError(f"{org} has no runner group '{name}'; name the one errand uses, as in make doctor RUNNER_GROUP=Default")


def check_repo(get, repo):
    """The change that keeps fork pull requests from starting jobs by themselves, or None."""
    settings = f"/repos/{repo}/actions/permissions"
    where = f"https://github.com/{repo}/settings/actions"
    if get(f"/repos/{repo}")["private"]:
        if get(f"{settings}/fork-pr-workflows-private-repos")["run_workflows_from_fork_pull_requests"]:
            return f"{repo} is open to forks: clear 'Run workflows from fork pull requests' at {where}"
    elif get(f"{settings}/fork-pr-contributor-approval")["approval_policy"] != "all_external_contributors":
        return f"{repo} is open to forks: select 'Require approval for all external contributors' at {where}"
    return None


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("repos", nargs="*", metavar="owner/repo", help="repositories that use the runners")
    parser.add_argument("--group", default="errand", help="runner group errand registers with (default: errand)")
    args = parser.parse_args(argv)
    if not args.repos:
        parser.print_help()
        return 2
    if any(repo.count("/") != 1 for repo in args.repos):
        parser.error("write each repository as owner/repo")
    token = os.environ.get("GH_TOKEN")
    if not token:
        print('fork settings not checked: GH_TOKEN is not set. Run export GH_TOKEN="$(gh auth token)"')
        return 0

    get = github(token)
    checks = []
    for org in dict.fromkeys(repo.split("/")[0] for repo in args.repos):
        scope = f"GH_TOKEN needs the 'admin:org' scope from an owner of {org}, or the fine-grained 'Self-hosted runners: read' permission. A personal account has no runner groups"
        checks.append((f"runner groups of {org}", scope, lambda org=org: check_group(get, org, args.group)))
    for repo in dict.fromkeys(args.repos):
        scope = "GH_TOKEN needs the 'repo' scope from an administrator of it, or the fine-grained 'Administration: read' permission"
        checks.append((f"fork settings of {repo}", scope, lambda repo=repo: check_repo(get, repo)))

    status = 0
    for subject, scope, check in checks:
        try:
            change = check()
        except LookupError as error:
            print(f"{subject} not checked: {error.args[0]}")
        except (OSError, ValueError, http.client.HTTPException) as error:
            # GitHub answers 404 as well as 403 when a token may not read a setting.
            hidden = isinstance(error, urllib.error.HTTPError) and error.code in (403, 404)
            hint = scope if hidden else "check GH_TOKEN and the network, then try again"
            print(f"{subject} not checked ({problem(error)}): {hint}")
        else:
            if change:
                print(change)
                status = 1
    return status


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
