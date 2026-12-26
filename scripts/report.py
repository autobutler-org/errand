#!/usr/bin/env python3
"""Report queue time, infrastructure failures and minutes from GitHub job records.

Prints Markdown for one UTC day. It never prints job names, step names, branches
or log text, because the output may be public.

Environment:
  GH_TOKEN                  required; needs to read Actions on each repository
  PROMETHEUS_URL            optional; base URL of a PromQL API holding errand's metrics
  PROMETHEUS_AUTHORIZATION  optional; complete Authorization header for that API
"""

import argparse
import http.client
import json
import math
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime, timedelta

API = "https://api.github.com"
OBJECTIVE = ((60, 0.95), (300, 0.99))  # seconds queued, share of jobs
SETUP_STEPS = {"Set up job", "Set up runner", "Initialize containers"}
RERUN_WINDOW = timedelta(days=30)  # GitHub allows re-runs for this long
SEARCH_LIMIT = 1000  # the most runs GitHub returns for one filter
PREFIX = "errand-"  # the chart gives every scale set this prefix


def parse(stamp):
    return datetime.fromisoformat(stamp)


def fetch(url, headers):
    """GET JSON, waiting out rate limits and retrying brief failures."""
    failures = 0
    while True:
        try:
            with urllib.request.urlopen(urllib.request.Request(url, headers=headers), timeout=60) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            if error.code in (403, 429) and error.headers.get("retry-after"):
                time.sleep(int(error.headers["retry-after"]) + 1)
                continue
            if error.code in (403, 429) and error.headers.get("x-ratelimit-remaining") == "0":
                time.sleep(max(0, int(error.headers["x-ratelimit-reset"]) - time.time()) + 1)
                continue
            if error.code < 500 or failures == 3:
                raise
        except (urllib.error.URLError, TimeoutError, ConnectionError, http.client.IncompleteRead):
            if failures == 3:
                raise
        failures += 1
        time.sleep(2**failures)


def github(token):
    headers = {"Authorization": f"Bearer {token}", "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
    return lambda path, **query: fetch(f"{API}{path}?{urllib.parse.urlencode(query)}", headers)


def pages(get, path, key, **query):
    page, seen = 1, 0
    while True:
        body = get(path, per_page=100, page=page, **query)
        yield from body[key]
        seen += len(body[key])
        if not body[key] or seen >= body["total_count"]:
            return
        page += 1


def list_runs(get, repo, start, end):
    """Every run created in the range, halving it until it fits the search limit."""
    path = f"/repos/{repo}/actions/runs"
    created = f"{start:%Y-%m-%dT%H:%M:%S+00:00}..{end:%Y-%m-%dT%H:%M:%S+00:00}"
    total = get(path, per_page=1, page=1, created=created)["total_count"]
    if total > SEARCH_LIMIT and end - start > timedelta(seconds=1):
        middle = start + timedelta(seconds=(end - start) // timedelta(seconds=2))
        return list_runs(get, repo, start, middle) + list_runs(get, repo, middle, end)
    return list(pages(get, path, "workflow_runs", created=created))


def fetch_jobs(get, repo, start, end):
    """Job records, all attempts, of every run that may have a job finishing in the window."""
    with ThreadPoolExecutor(8) as pool:
        days = [end - timedelta(days=n) for n in range(1, (end - start + RERUN_WINDOW).days + 1)]
        found = pool.map(lambda day: list_runs(get, repo, day, day + timedelta(days=1)), days)
        runs = {run["id"]: run for batch in found for run in batch}
        # A run still going may not have been touched since its last job ended.
        wanted = [i for i, run in runs.items() if run["status"] != "completed" or parse(run["updated_at"]) >= start]
        jobs = pool.map(lambda i: list(pages(get, f"/repos/{repo}/actions/runs/{i}/jobs", "jobs", filter="all")), wanted)
        return [job for batch in jobs for job in batch]


def finished_jobs(records, start, end):
    """Jobs that finished in the window, each once. Skipped jobs never ran, so they are left out.

    Re-running part of a run lists its other jobs again in the new attempt, with
    a new id and created_at but the first attempt's runner and times.
    """
    first_attempt, jobs = {}, []
    unique = {job["id"]: job for job in records}.values()
    for job in sorted(unique, key=lambda job: (job["run_attempt"], job["id"])):
        if job["status"] != "completed" or job["conclusion"] == "skipped":
            continue
        key = (job["run_id"], job["name"], job["runner_id"], job["started_at"], job["completed_at"])
        if first_attempt.setdefault(key, job["run_attempt"]) == job["run_attempt"] and start <= parse(job["completed_at"]) < end:
            jobs.append(job)
    return jobs


def infrastructure(job):
    """A failure is infrastructure when no step failed, or when setting up the runner or containers did."""
    failed = {step["name"] for step in job["steps"] if step["conclusion"] == "failure"}
    return job["conclusion"] == "failure" and (not failed or bool(failed & SETUP_STEPS))


def seconds(job, begin, finish):
    return max(0.0, (parse(job[finish]) - parse(job[begin])).total_seconds())


def percentile(values, percent):
    """Nearest rank."""
    return sorted(values)[math.ceil(len(values) * percent / 100) - 1]


def metric_minutes(url, authorization, repos, start, end):
    """Minutes by (organization, repository, label) from ARC's execution metric."""
    window = int((end - start).total_seconds())
    query = f"sum by (organization, repository, scale_set) (increase(gha_job_execution_duration_seconds_sum[{window}s])) / 60"
    parameters = urllib.parse.urlencode({"query": query, "time": int(end.timestamp())})
    body = fetch(f"{url.rstrip('/')}/api/v1/query?{parameters}", {"Authorization": authorization} if authorization else {})
    minutes = {}
    for series in body["data"]["result"]:
        labels = series["metric"]
        key = (labels.get("organization", ""), labels.get("repository", ""), labels.get("scale_set", ""))
        if "/".join(key[:2]) in repos:
            minutes[key] = float(series["value"][1])
    return minutes


def table(header, rows):
    lines = [header, ["---"] * len(header), *rows]
    return "\n".join("| " + " | ".join(str(cell) for cell in line) + " |" for line in lines)


def render(jobs_by_repo, metric, start, end):
    """The whole report as Markdown. metric is None when there is nothing to compare with."""
    by_label, by_repo = defaultdict(list), defaultdict(list)
    for repo, jobs in jobs_by_repo.items():
        for job in jobs:
            label = ",".join(job["labels"]) or "(none)"
            by_label[label].append(job)
            by_repo[(*repo.split("/"), label)].append(job)

    queue, failures, minutes = [], [], []
    for label, jobs in sorted(by_label.items()):
        ran = [job for job in jobs if job["runner_id"]]
        waits = [seconds(job, "created_at", "started_at") for job in ran]
        if waits:
            shares = [sum(wait <= limit for wait in waits) / len(waits) for limit, _ in OBJECTIVE]
            met = all(share >= target for share, (_, target) in zip(shares, OBJECTIVE))
            ranks = [f"{percentile(waits, p):.0f}" for p in (50, 90, 95, 99)]
            queue.append([label, len(waits), *ranks, *(f"{share:.1%}" for share in shares), "met" if met else "missed"])
        failed = sum(job["conclusion"] == "failure" for job in jobs)
        broken = sum(infrastructure(job) for job in jobs)
        failures.append([label, len(jobs), failed, broken, f"{broken / len(jobs):.1%}", len(jobs) - len(ran)])

    for key in sorted({*by_repo, *(metric or {})}):
        jobs = by_repo.get(key, [])
        used = sum(seconds(job, "started_at", "completed_at") for job in jobs if job["runner_id"]) / 60
        compared = ["-", "-"]
        if metric is not None and key[2].startswith(PREFIX):
            measured = metric.get(key, 0.0)
            compared = [f"{measured:.1f}", f"{used - measured:+.1f}"]
        minutes.append([*key, len(jobs), f"{used:.1f}", *compared])

    note = "" if metric is not None else "\nMinutes are not compared with the metric: it was not configured or could not be read.\n"
    return f"""# errand jobs finished {start:%Y-%m-%d %H:%M} to {end:%Y-%m-%d %H:%M} UTC

## Queue time in seconds

The objective is 95% of jobs started within 60 s and 99% within 5 min.

{table(["label", "started", "p50", "p90", "p95", "p99", "within 60 s", "within 5 min", "objective"], queue)}

## Failures

{table(["label", "finished", "failed", "infrastructure", "infrastructure rate", "never got a runner"], failures)}

## Minutes
{note}
{table(["organization", "repository", "label", "finished", "minutes", "metric minutes", "difference"], minutes)}
"""


def problem(error):
    """Says what went wrong without the URL or message, which may hold credentials."""
    return f"HTTP {error.code}" if isinstance(error, urllib.error.HTTPError) else type(error).__name__


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("repos", nargs="*", metavar="owner/repo", help="repositories to read")
    parser.add_argument("--day", type=lambda text: datetime.strptime(text, "%Y-%m-%d").replace(tzinfo=UTC), help="UTC day, YYYY-MM-DD (default: yesterday)")
    args = parser.parse_args(argv)
    if not args.repos:
        parser.print_help()
        return 2
    if any(repo.count("/") != 1 for repo in args.repos):
        parser.error("write each repository as owner/repo")
    token = os.environ.get("GH_TOKEN")
    if not token:
        print('GH_TOKEN is not set: run export GH_TOKEN="$(gh auth token)"', file=sys.stderr)
        return 2

    today = datetime.now(UTC).replace(hour=0, minute=0, second=0, microsecond=0)
    start = args.day or today - timedelta(days=1)
    end = start + timedelta(days=1)
    if end > today:
        parser.error("--day must be a UTC day that has ended")

    jobs = {}
    for repo in dict.fromkeys(args.repos):
        try:
            jobs[repo] = finished_jobs(fetch_jobs(github(token), repo, start, end), start, end)
        except (OSError, ValueError, http.client.HTTPException) as error:
            print(f"cannot read {repo}: {problem(error)}. Check the name, and that GH_TOKEN can read its Actions.", file=sys.stderr)
            return 1

    metric, status = None, 0
    if url := os.environ.get("PROMETHEUS_URL"):
        try:
            metric = metric_minutes(url, os.environ.get("PROMETHEUS_AUTHORIZATION"), jobs, start, end)
        except (OSError, ValueError, KeyError, http.client.HTTPException) as error:
            print(f"cannot read the metric: {problem(error)}. Check PROMETHEUS_URL and PROMETHEUS_AUTHORIZATION.", file=sys.stderr)
            status = 1
    print(render(jobs, metric, start, end))
    return status


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
