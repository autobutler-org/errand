"""Tests scripts/report.py on job records saved from the GitHub API.

test/jobs.json holds two real runs, each re-run after failures, cut down to the
fields the report reads.
"""
import contextlib
import copy
import io
import json
import pathlib
import sys
import unittest
import urllib.error
from datetime import UTC, datetime, timedelta
from unittest import mock

ROOT = pathlib.Path(__file__).parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
import report  # noqa: E402

RECORDED = json.loads((ROOT / "test/jobs.json").read_text())
QUARK = "autobutler-org/quark"
FLIGHTHOUSE = "autobutler-org/flighthouse"


def day(text):
    start = datetime.fromisoformat(text).replace(tzinfo=UTC)
    return start, start + timedelta(days=1)


def finished(repo, text):
    return report.finished_jobs(copy.deepcopy(RECORDED[repo]), *day(text))


class FinishedJobs(unittest.TestCase):
    def test_reruns_count_once(self):
        # Each attempt lists the jobs it did not run again, under new ids.
        jobs = finished(QUARK, "2026-10-31")
        self.assertEqual(len(jobs), 12)
        self.assertEqual(sum(job["name"] == "changes" for job in jobs), 1)
        self.assertEqual(sum(job["name"] == "build-web" for job in jobs), 2)
        self.assertEqual({job["run_attempt"] for job in jobs}, {1, 2})

    def test_a_job_counts_on_the_day_it_finished(self):
        jobs = finished(QUARK, "2026-11-01")
        self.assertEqual({job["id"] for job in jobs}, {124883879636, 124883879884})

    def test_same_record_twice_counts_once(self):
        records = RECORDED[QUARK] * 2
        self.assertEqual(len(report.finished_jobs(records, *day("2026-10-31"))), 12)

    def test_unfinished_and_skipped_jobs_are_left_out(self):
        records = copy.deepcopy(RECORDED[FLIGHTHOUSE])
        self.assertEqual(len(report.finished_jobs(records, *day("2026-10-21"))), 5)
        records[0].update(status="in_progress", conclusion=None, completed_at=None)
        records = [r for r in records if r["id"] != 118991309397]
        self.assertEqual(len(report.finished_jobs(records, *day("2026-10-21"))), 4)


class Infrastructure(unittest.TestCase):
    def job(self, conclusion="failure", **steps):
        return {"conclusion": conclusion, "steps": [{"name": n.replace("_", " "), "conclusion": c} for n, c in steps.items()]}

    def test_recorded_failures(self):
        failed = [j for j in finished(QUARK, "2026-10-31") if j["conclusion"] == "failure"]
        self.assertEqual([report.infrastructure(j) for j in failed], [False] * 4)
        failed = [j for j in finished(FLIGHTHOUSE, "2026-10-21") if j["conclusion"] == "failure"]
        self.assertEqual([report.infrastructure(j) for j in failed], [True])

    def test_setup_and_lost_runners(self):
        self.assertTrue(report.infrastructure(self.job(Set_up_job="failure")))
        self.assertTrue(report.infrastructure(self.job(Set_up_job="success", Initialize_containers="failure")))
        self.assertTrue(report.infrastructure(self.job(Set_up_job="success", Run_tests=None)))
        self.assertFalse(report.infrastructure(self.job(Set_up_job="success", Run_tests="failure")))
        self.assertFalse(report.infrastructure(self.job("cancelled", Set_up_job="success")))


class Fetch(unittest.TestCase):
    def test_waits_out_a_rate_limit(self):
        limited = urllib.error.HTTPError("", 403, "", {"x-ratelimit-remaining": "0", "x-ratelimit-reset": "0"}, None)
        with (
            mock.patch.object(report.urllib.request, "urlopen", side_effect=[limited, io.StringIO("[1]")]),
            mock.patch.object(report.time, "sleep") as sleep,
        ):
            self.assertEqual(report.fetch("http://x", {}), [1])
        sleep.assert_called_once()

    def test_splits_ranges_over_the_search_limit(self):
        begin = datetime(2026, 10, 1, tzinfo=UTC)
        created = [begin + timedelta(minutes=i) for i in range(2500)]

        def get(path, **query):
            low, high = (datetime.fromisoformat(t) for t in query["created"].split(".."))
            hits = [i for i, t in enumerate(created) if low <= t <= high]
            page = query["page"]
            return {"total_count": len(hits), "workflow_runs": [{"id": i} for i in hits[(page - 1) * 100 : page * 100]]}

        runs = report.list_runs(get, QUARK, begin, begin + timedelta(days=2))
        self.assertEqual(sorted({run["id"] for run in runs}), list(range(2500)))

    def test_skips_runs_that_ended_before_the_window(self):
        start, end = day("2026-10-31")
        old = "2026-10-30T10:00:00Z"
        runs = [
            {"id": 1, "status": "completed", "updated_at": old},
            {"id": 2, "status": "in_progress", "updated_at": old},
            {"id": 3, "status": "completed", "updated_at": "2026-10-31T10:00:00Z"},
        ]
        asked = []

        def get(path, **query):
            if path.endswith("/runs"):
                return {"total_count": 3, "workflow_runs": runs}
            asked.append(path)
            self.assertEqual(query["filter"], "all")
            return {"total_count": 0, "jobs": []}

        report.fetch_jobs(get, QUARK, start, end)
        self.assertEqual(sorted(p.split("/")[-2] for p in asked), ["2", "3"])


class Output(unittest.TestCase):
    def render(self, metric):
        jobs = finished(QUARK, "2026-10-31")
        for job in jobs:
            job["labels"] = ["errand-x64" if label == "x64-quark-frontend" else label for label in job["labels"]]
        return report.render({QUARK: jobs}, metric, *day("2026-10-31"))

    def test_percentile_is_nearest_rank(self):
        self.assertEqual(report.percentile([10, 20, 30, 40], 50), 20)
        self.assertEqual(report.percentile([10, 20, 30, 40], 95), 40)
        self.assertEqual(report.percentile([7], 99), 7)

    def test_report(self):
        text = self.render({("autobutler-org", "quark", "errand-x64"): 6.0})
        # Queue times 475, 1842 and 2909 s; the cancelled job never got a runner.
        self.assertIn("| errand-x64 | 3 | 1842 | 2909 | 2909 | 2909 | 0.0% | 0.0% | missed |", text)
        self.assertIn("| macos-26 | 1 | 2 | 2 | 2 | 2 | 100.0% | 100.0% | met |", text)
        self.assertIn("| errand-x64 | 4 | 2 | 0 | 0.0% | 1 |", text)
        # 111 + 93 + 124 s of run time.
        self.assertIn("| autobutler-org | quark | errand-x64 | 4 | 5.5 | 6.0 | -0.5 |", text)
        # Hosted runners have no ARC metric.
        self.assertIn("| autobutler-org | quark | macos-26 | 1 | 7.6 | - | - |", text)

    def test_metric_without_jobs_and_jobs_without_metric(self):
        text = self.render({("autobutler-org", "quark", "errand-arm"): 3.0})
        self.assertIn("| autobutler-org | quark | errand-arm | 0 | 0.0 | 3.0 | -3.0 |", text)
        self.assertIn("| autobutler-org | quark | errand-x64 | 4 | 5.5 | 0.0 | +5.5 |", text)

    def test_no_metric_is_said_out_loud(self):
        text = self.render(None)
        self.assertIn("not compared", text)
        self.assertIn("| autobutler-org | quark | errand-x64 | 4 | 5.5 | - | - |", text)

    def test_no_job_or_step_names(self):
        text = self.render(None)
        for job in RECORDED[QUARK]:
            for name in [job["name"], *(step["name"] for step in job["steps"])]:
                self.assertNotIn(f"{name} ", text)

    def test_errors_do_not_print_secrets(self):
        # The first cannot connect; urllib rejects the second and quotes it in the error.
        for url in ("http://127.0.0.1:1/SECRET", "http://user:SECRET@localhost"):
            env = {"GH_TOKEN": "SECRET", "PROMETHEUS_URL": url, "PROMETHEUS_AUTHORIZATION": "SECRET"}
            out, err = io.StringIO(), io.StringIO()
            with (
                self.subTest(url),
                mock.patch.dict("os.environ", env),
                mock.patch.object(report, "fetch_jobs", return_value=RECORDED[QUARK]),
                mock.patch.object(report.time, "sleep"),
                contextlib.redirect_stdout(out),
                contextlib.redirect_stderr(err),
            ):
                self.assertEqual(report.main([QUARK, "--day", "2026-10-31"]), 1)
                self.assertIn("not compared", out.getvalue())
                self.assertIn("PROMETHEUS_URL", err.getvalue())
                self.assertNotIn("SECRET", out.getvalue() + err.getvalue())


class Metric(unittest.TestCase):
    def test_keeps_the_reported_repositories(self):
        def series(repo, value):
            return {"metric": {"organization": "autobutler-org", "repository": repo, "scale_set": "errand-x64"}, "value": [0, value]}

        body = {"status": "success", "data": {"result": [series("quark", "12.5"), series("other", "1")]}}
        with mock.patch.object(report, "fetch", return_value=body) as fetch:
            got = report.metric_minutes("http://prom/", None, [QUARK], *day("2026-10-31"))
        self.assertEqual(got, {("autobutler-org", "quark", "errand-x64"): 12.5})
        self.assertIn("86400s", fetch.call_args.args[0])


if __name__ == "__main__":
    unittest.main()
