"""Tests scripts/canary.py on answers shaped like the GitHub API's."""
import contextlib
import io
import os
import pathlib
import sys
import unittest
import urllib.error
from datetime import UTC, datetime, timedelta
from unittest import mock

ROOT = pathlib.Path(__file__).parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
import canary  # noqa: E402

NOW = datetime(2026, 12, 27, 12, 53, tzinfo=UTC)
X64, LARGE = "errand-x64", "errand-x64-large"
LABELS = f'["{X64}", "{LARGE}"]'


def stamp(when):
    return f"{when:%Y-%m-%dT%H:%M:%SZ}"


def job(label, minutes=1.0, conclusion="success", attempt=1):
    """A job that took this long from created to finished; minutes=None is one still queued."""
    return {"labels": [label] if label else [], "minutes": minutes, "conclusion": conclusion, "run_attempt": attempt}


def api(runs):
    """A fake GitHub holding {minutes ago: jobs}."""
    created = {n: NOW - timedelta(minutes=ago) for n, ago in enumerate(runs)}

    def record(entry, begin):
        minutes = entry["minutes"]
        return {
            "labels": entry["labels"],
            "run_attempt": entry["run_attempt"],
            "status": "queued" if minutes is None else "completed",
            "conclusion": None if minutes is None else entry["conclusion"],
            "created_at": stamp(begin),
            "completed_at": None if minutes is None else stamp(begin + timedelta(minutes=minutes)),
        }

    def get(path, **query):
        if path.endswith("/workflows/canary.yaml/runs"):
            assert query["event"] == "schedule"
            low, high = (datetime.fromisoformat(t) for t in query["created"].split(".."))
            hits = [{"id": n, "created_at": stamp(t)} for n, t in created.items() if low <= t <= high]
            page = query["page"]
            return {"total_count": len(hits), "workflow_runs": hits[(page - 1) * 100 : page * 100]}
        assert query["filter"] == "all"
        n = int(path.split("/")[-2])
        jobs = [record(entry, created[n]) for entry in list(runs.values())[n]]
        return {"total_count": len(jobs), "jobs": jobs}

    return get


def run(get, *argv, token="SECRET"):
    out, err = io.StringIO(), io.StringIO()
    clock = mock.Mock(wraps=datetime)
    clock.now.return_value = NOW
    with (
        mock.patch.dict(os.environ, {"GH_TOKEN": token}),
        mock.patch.object(canary, "github", return_value=get),
        mock.patch.object(canary, "datetime", clock),
        contextlib.redirect_stdout(out),
        contextlib.redirect_stderr(err),
    ):
        status = canary.main(list(argv))
    return status, out.getvalue(), err.getvalue()


def check(runs, labels=LABELS):
    status, out, _ = run(api(runs), "check", "org/app", "--labels", labels)
    return status, out


GOOD = [job(X64), job(LARGE)]


class Check(unittest.TestCase):
    def test_finished_canaries_pass(self):
        status, out = check({30: GOOD, 90: GOOD})
        self.assertEqual(status, 0)
        self.assertNotIn("::error", out)

    def test_a_queued_canary_names_its_label_only(self):
        status, out = check({30: [job(X64, None), job(LARGE)], 90: GOOD})
        self.assertEqual(status, 1)
        self.assertIn(f"::error title=canary missed::{X64} ", out)
        self.assertNotIn(LARGE + " missed", out)
        self.assertNotIn("in a row", out)

    def test_two_in_a_row_is_the_alert(self):
        # The next canary cancels the one that is still queued.
        status, out = check({30: [job(X64, None), job(LARGE)], 90: [job(X64, 60, "cancelled"), job(LARGE)]})
        self.assertEqual(status, 1)
        self.assertIn(f"::error title=ErrandCanaryMissedTwice::{X64} ", out)

    def test_failed_slow_and_absent_jobs_are_missed(self):
        for jobs in ([job(X64, 1, "failure")], [job(X64, 10.1)], []):
            with self.subTest(jobs):
                self.assertEqual(check({30: [*jobs, job(LARGE)], 90: GOOD})[0], 1)
        self.assertEqual(check({30: [job(X64, 10), job(LARGE)], 90: GOOD})[0], 0)

    def test_an_old_miss_is_over(self):
        self.assertEqual(check({30: GOOD, 90: [job(X64, None), job(LARGE)]})[0], 0)

    def test_a_canary_with_time_left_is_not_judged(self):
        self.assertEqual(check({5: [job(X64, None), job(LARGE, None)], 65: GOOD})[0], 0)

    def test_no_recent_canary_names_every_label(self):
        for runs in ({}, {125: GOOD}, {30: [job(None, 0, "skipped")]}):
            with self.subTest(runs):
                status, out = check(runs)
                self.assertEqual(status, 1)
                self.assertIn(X64, out)
                self.assertIn(LARGE, out)
                self.assertIn("no canary", out)

    def test_a_rerun_does_not_hide_a_miss(self):
        self.assertEqual(check({30: [job(X64, 1, "failure"), job(X64, attempt=2), job(LARGE)], 90: GOOD})[0], 1)

    def test_bad_labels_are_rejected(self):
        for labels in ("errand-x64", "[]", '"errand-x64"', "[1]", '[""]'):
            with self.subTest(labels), self.assertRaises(SystemExit) as stop:
                check({}, labels)
            self.assertEqual(stop.exception.code, 2)


class Availability(unittest.TestCase):
    def test_share_of_canaries_by_label(self):
        runs = {30 + 60 * n: [job(X64, None if n < 3 else 1), job(LARGE)] for n in range(200)}
        status, out, _ = run(api(runs), "availability", "org/app")
        self.assertEqual(status, 0)
        self.assertIn(f"| {X64} | 200 | 3 | 98.50% | missed |", out)
        self.assertIn(f"| {LARGE} | 200 | 0 | 100.00% | met |", out)
        self.assertIn("200 of about 672", out)

    def test_exactly_99_percent_meets_the_objective(self):
        runs = {30 + 60 * n: [job(X64, None if n < 1 else 1)] for n in range(100)}
        self.assertIn(f"| {X64} | 100 | 1 | 99.00% | met |", run(api(runs), "availability", "org/app")[1])

    def test_leaves_out_what_is_outside_the_window_or_still_running(self):
        runs = {5: [job(X64, None)], 30: [job(X64)], 24 * 60 + 5: [job(X64, None)]}
        self.assertIn(f"| {X64} | 1 | 0 |", run(api(runs), "availability", "org/app", "--days", "1")[1])

    def test_no_canaries_is_not_full_availability(self):
        status, out, err = run(api({}), "availability", "org/app")
        self.assertEqual((status, out), (1, ""))
        self.assertIn("no canary", err)


class Cli(unittest.TestCase):
    def test_no_arguments_prints_usage(self):
        status, out, _ = run(None)
        self.assertEqual(status, 2)
        self.assertIn("usage", out)

    def test_missing_token_says_how_to_get_one(self):
        status, _, err = run(None, "availability", "org/app", token="")
        self.assertEqual(status, 2)
        self.assertIn("gh auth token", err)

    def test_errors_do_not_print_secrets(self):
        error = urllib.error.HTTPError("https://SECRET", 404, "SECRET", {}, io.BytesIO())
        self.addCleanup(error.close)

        def get(path, **_):
            raise error

        status, out, err = run(get, "availability", "org/app")
        self.assertEqual(status, 1)
        self.assertIn("HTTP 404", err)
        self.assertNotIn("SECRET", out + err)


if __name__ == "__main__":
    unittest.main()
