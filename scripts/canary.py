#!/usr/bin/env python3
"""Check errand's hourly canary, or work out availability from its results.

  canary.py check owner/repo --labels '["errand-x64"]'
  canary.py availability owner/repo [--days 28]

Reads the scheduled runs of canary.yaml in the repository. A canary counts when
its job succeeded within 10 minutes of being created, queue time included; any
other result is a miss. check exits 1 and names each label that missed its last
canary.

Environment:
  GH_TOKEN  required; needs to read Actions on the repository
"""

import argparse
import http.client
import json
import os
import sys
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime, timedelta

from report import github, pages, parse, problem, table

LIMIT = timedelta(minutes=10)  # from created to finished
OBJECTIVE = 0.99
RECENT = timedelta(hours=2)  # canaries are hourly, and GitHub can start one late


def passed(job):
    return job["conclusion"] == "success" and parse(job["completed_at"]) - parse(job["created_at"]) <= LIMIT


def canaries(get, repo, start, end):
    """(created, {label: passed}) for each scheduled run in the range, newest first.

    Only first attempts count, so re-running a missed canary does not hide it.
    Runs from before CANARY_LABELS was set hold one skipped job and are left out.
    """
    created = f"{start:%Y-%m-%dT%H:%M:%S+00:00}..{end:%Y-%m-%dT%H:%M:%S+00:00}"
    runs = list(pages(get, f"/repos/{repo}/actions/workflows/canary.yaml/runs", "workflow_runs", event="schedule", created=created))

    def results(run):
        jobs = pages(get, f"/repos/{repo}/actions/runs/{run['id']}/jobs", "jobs", filter="all")
        return {",".join(job["labels"]): passed(job) for job in jobs if job["run_attempt"] == 1 and job["conclusion"] != "skipped"}

    with ThreadPoolExecutor(8) as pool:
        found = [(parse(run["created_at"]), result) for run, result in zip(runs, pool.map(results, runs)) if result]
    return sorted(found, key=lambda canary: canary[0], reverse=True)


def check(get, repo, labels, now):
    """Prints a GitHub error for each label that missed its last canary."""
    # A canary that still has time left is not judged, so stop at LIMIT ago.
    last = canaries(get, repo, now - RECENT - timedelta(hours=1), now - LIMIT)[:2]
    if not last or last[0][0] < now - RECENT:
        print(
            f"::error title=ErrandCanaryMissedTwice::no canary ran in the last 2 hours for {', '.join(labels)}. "
            f"Check that the canary workflow is enabled: https://github.com/{repo}/actions/workflows/canary.yaml"
        )
        return 1
    status = 0
    for label in labels:
        if last[0][1].get(label):
            print(f"{label} finished its canary of {last[0][0]:%Y-%m-%d %H:%M} UTC")
            continue
        status = 1
        twice = len(last) == 2 and not last[1][1].get(label)
        title, what = ("ErrandCanaryMissedTwice", "missed 2 canaries in a row, the last") if twice else ("canary missed", "missed its canary")
        print(f"::error title={title}::{label} {what} at {last[0][0]:%Y-%m-%d %H:%M} UTC. Next: https://github.com/autobutler-org/errand#alerts")
    return status


def availability(get, repo, days, now):
    """Prints the share of canaries that finished in time, by label."""
    results = canaries(get, repo, now - timedelta(days=days), now - LIMIT)
    if not results:
        print(f"no canary ran in {repo} in the last {days} days: set CANARY_LABELS and check that the canary workflow is enabled", file=sys.stderr)
        return 1
    by_label = defaultdict(list)
    for _, result in results:
        for label, good in result.items():
            by_label[label].append(good)
    rows = []
    for label, good in sorted(by_label.items()):
        share = sum(good) / len(good)
        rows.append([label, len(good), len(good) - sum(good), f"{share:.2%}", "met" if share >= OBJECTIVE else "missed"])
    print(f"# errand availability, {days} days to {now:%Y-%m-%d %H:%M} UTC\n")
    print(f"The objective is {OBJECTIVE:.0%} of canaries finished within 10 min. {len(results)} of about {days * 24} hourly canaries ran.\n")
    print(table(["label", "canaries", "missed", "availability", "objective"], rows))
    return 0


def label_list(text):
    labels = json.loads(text)
    if not isinstance(labels, list) or not labels or not all(isinstance(label, str) and label for label in labels):
        raise ValueError
    return labels


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command")
    checker = commands.add_parser("check", help="fail when a label missed its last canary")
    checker.add_argument("--labels", required=True, type=label_list, metavar="JSON", help="""runner labels, such as '["errand-x64"]'""")
    share = commands.add_parser("availability", help="share of canaries that finished in time, by label")
    share.add_argument("--days", type=int, choices=range(1, 29), default=28, metavar="1-28", help="days to cover (default: 28)")
    for command in (checker, share):
        command.add_argument("repo", metavar="owner/repo", help="repository that runs canary.yaml")
    args = parser.parse_args(argv)
    if not args.command:
        parser.print_help()
        return 2
    if args.repo.count("/") != 1:
        parser.error("write the repository as owner/repo")
    token = os.environ.get("GH_TOKEN")
    if not token:
        print('GH_TOKEN is not set: run export GH_TOKEN="$(gh auth token)"', file=sys.stderr)
        return 2

    get, now = github(token), datetime.now(UTC)
    try:
        if args.command == "check":
            return check(get, args.repo, args.labels, now)
        return availability(get, args.repo, args.days, now)
    except (OSError, ValueError, http.client.HTTPException) as error:
        print(f"cannot read the canaries of {args.repo}: {problem(error)}. Check the name, and that GH_TOKEN can read its Actions.", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
