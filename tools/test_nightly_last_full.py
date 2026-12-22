#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Tests of tools/nightly_last_full.py: which commit the last nightly FULL measured."""
import io
import os
import sys
import unittest
from unittest import mock

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import nightly_last_full as n  # noqa: E402


def run(i, sha, status="completed"):
    return {"id": i, "head_sha": sha, "status": status}


class LastFull(unittest.TestCase):
    def jobs(self, table):
        return lambda i: [{"name": name, "conclusion": c} for name, c in table.get(i, [])]

    def test_the_newest_run_whose_p1_ran_decides(self):
        runs = [run(5, "e"), run(4, "d"), run(3, "c")]
        jobs = self.jobs({5: [("changed", "success"), ("p1 / scope", "skipped")],      # no development: p1 skipped
                          4: [("changed", "success"), ("p1 / quality", "failure")],     # a failed FULL counts: its incident is open
                          3: [("p1 / quality", "success")]})
        self.assertEqual(n.last_full(runs, jobs, current=99), "d")

    def test_the_current_run_a_running_one_and_a_cancelled_p1_do_not_count(self):
        runs = [run(9, "x"), run(8, "y", status="in_progress"), run(7, "z"), run(6, "w")]
        jobs = self.jobs({9: [("p1 / quality", "success")], 8: [("p1 / quality", "success")],
                          7: [("p1 / quality", "cancelled")], 6: [("p1 / quality", "success")]})
        self.assertEqual(n.last_full(runs, jobs, current=9), "w")

    def test_no_full_at_all_is_none(self):
        self.assertIsNone(n.last_full([run(1, "a")], self.jobs({1: [("changed", "success")]}), current=2))
        self.assertIsNone(n.last_full([], self.jobs({}), current=2))

    def test_one_green_job_of_p1_is_not_a_measurement(self):
        # the review of #108: `scope` is green seconds in; a run cancelled after it, or whose runner was shut down, measured nothing
        runs = [run(3, "c"), run(2, "b"), run(1, "a")]
        jobs = self.jobs({3: [("p1 / scope", "success"), ("p1 / go", "success"), ("p1 / quality", "cancelled")],
                          2: [("p1 / scope", "success"), ("p1 / fast-mutation-rust (3)", "failure"), ("p1 / quality", "skipped")],
                          1: [("p1 / scope", "success"), ("p1 / quality", "success")]})
        self.assertEqual(n.last_full(runs, jobs, current=99), "a")
        self.assertIsNone(n.last_full(runs[:2], jobs, current=99))

    def test_a_failed_quality_job_is_a_verdict_and_not_repeated(self):
        self.assertEqual(n.last_full([run(1, "a")], self.jobs({1: [("p1 / quality", "failure")]}), current=2), "a")


class Pages:
    """A fake `gh api` for the jobs of runs: serves `jobs[run]` in pages of PER_PAGE and records the paths it was asked for."""

    def __init__(self, jobs):
        self.jobs, self.paths = jobs, []

    def __call__(self, path):
        self.paths.append(path)
        run_id = int(path.split("/runs/")[1].split("/")[0])
        page = int(path.split("page=")[-1])
        every = self.jobs[run_id]
        start = (page - 1) * n.PER_PAGE
        return {"total_count": len(every), "jobs": every[start:start + n.PER_PAGE]}


def named(count, last=None):
    jobs = [{"name": "p1 / job (%d)" % i, "conclusion": "success"} for i in range(count)]
    if last:
        jobs.append({"name": last, "conclusion": "success"})
    return jobs


class JobsOfRun(unittest.TestCase):
    def test_the_quality_job_on_the_second_page_is_found(self):
        # the nightly of 2026-12-21: 123 jobs, `p1 / quality` the 123rd; the first page alone never had it
        get = Pages({7: named(122, last=n.FULL_JOB)})
        jobs = n.jobs_of_run("o/r", 7, get=get)
        self.assertEqual(len(jobs), 123)
        self.assertEqual(len(get.paths), 2)
        self.assertTrue(all("per_page=100" in p for p in get.paths))
        self.assertEqual(n.last_full([run(7, "a")], lambda i: n.jobs_of_run("o/r", i, get=get), current=8), "a")

    def test_one_page_is_one_call(self):
        for count in (0, 1, 99):
            get = Pages({1: named(count)})
            self.assertEqual(len(n.jobs_of_run("o/r", 1, get=get)), count)
            self.assertEqual(len(get.paths), 1, count)

    def test_exactly_one_full_page_stops_at_total_count(self):
        get = Pages({1: named(100)})
        self.assertEqual(len(n.jobs_of_run("o/r", 1, get=get)), 100)
        self.assertEqual(len(get.paths), 1)

    def test_an_endless_listing_is_doubt_not_a_loop(self):
        endless = lambda path: {"total_count": 10 ** 9, "jobs": named(n.PER_PAGE)}
        with self.assertRaises(n.GhError):
            n.jobs_of_run("o/r", 1, get=endless)


class FailedCall(unittest.TestCase):
    def test_the_error_carries_what_gh_said(self):
        failed = mock.Mock(returncode=1, stdout="", stderr="HTTP 403: Resource not accessible by integration\n")
        with mock.patch.object(n.subprocess, "run", return_value=failed):
            with self.assertRaises(n.GhError) as e:
                n.gh("repos/o/r/actions/runs/1/jobs")
        self.assertIn("HTTP 403", str(e.exception))
        self.assertIn("repos/o/r/actions/runs/1/jobs", str(e.exception))

    def test_main_answers_run_true_and_says_why(self):
        def broken(path):
            raise n.GhError("gh api %s: exit 1: HTTP 502" % path)
        out, err = io.StringIO(), io.StringIO()
        argv = ["nightly_last_full.py", "--repo", "o/r", "--head", "a", "--current", "2"]
        with mock.patch.object(n, "gh", broken), mock.patch.object(sys, "argv", argv), \
                mock.patch.object(sys, "stdout", out), mock.patch.object(sys, "stderr", err):
            self.assertEqual(n.main(), 0)
        self.assertEqual(out.getvalue(), "run=true\n")
        self.assertIn("HTTP 502", err.getvalue())


class Main(unittest.TestCase):
    def decide(self, head):
        def fake(path):
            if path.endswith("/runs?branch=main&per_page=30"):
                return {"workflow_runs": [run(2, "x", status="in_progress"), run(1, "a")]}
            return Pages({1: named(122, last=n.FULL_JOB)})(path)
        out = io.StringIO()
        argv = ["nightly_last_full.py", "--repo", "o/r", "--head", head, "--current", "2"]
        with mock.patch.object(n, "gh", fake), mock.patch.object(sys, "argv", argv), \
                mock.patch.object(sys, "stdout", out), mock.patch.object(sys, "stderr", io.StringIO()):
            n.main()
        return out.getvalue()

    def test_an_unchanged_head_is_not_measured_again(self):
        self.assertEqual(self.decide("a"), "run=false\n")

    def test_a_new_head_is_measured(self):
        self.assertEqual(self.decide("b"), "run=true\n")


if __name__ == "__main__":
    unittest.main()
