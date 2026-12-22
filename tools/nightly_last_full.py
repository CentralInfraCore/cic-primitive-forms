#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Does main need a FULL tonight? (#94)

    nightly_last_full.py --repo OWNER/REPO --head SHA --current RUN_ID    prints run=true or run=false (for $GITHUB_OUTPUT)

The nightly FULL measures the head of main. It is needed when the last nightly whose `p1` reached its verdict (the job `quality`, which joins every
measurement, succeeded or failed: a failed FULL of a commit is not repeated, its incident is open) measured another commit. One job of `p1` that
succeeded does not make a measurement: `scope` is green seconds after the start, and a run cancelled after it, or whose runner was shut down, measured nothing. A 48-hour window ran the FULL on two nights for one commit;
a comparison with the measured commit does not, and it does not depend on when a scheduled run starts. Any doubt - no such run, an
API error - answers `run=true`: a FULL too many costs time, one too few hides a failure.

The jobs of a run come in pages of at most 100, and the nightly has more than 100 jobs (123 on 2026-12-21). `p1 / quality` is on the
second page, so reading only the first one never found it: every night answered "no earlier nightly ran the FULL" and ran the FULL
again on the same commit (3656153 measured ten nights in a row). Every page is read now, and a failed `gh` call says why (its stderr).
"""
import argparse
import json
import subprocess
import sys

FULL_JOB = "p1 / quality"   # the job of the called p1 workflow that joins every measurement, as the nightly run names it
PER_PAGE = 100              # the most the API returns in one page
MAX_PAGES = 50              # 5000 jobs; beyond that something is wrong, and doubt runs the FULL


class GhError(Exception):
    """A `gh api` call that failed; the message carries the path, the exit status and what gh wrote to stderr."""


def last_full(runs, jobs_of, current):
    """The head commit of the newest completed nightly run (other than `current`) in which the quality job of p1 succeeded or failed, or None."""
    for r in runs:
        if r["id"] == current or r.get("status") != "completed":
            continue
        if any(j["name"] == FULL_JOB and j.get("conclusion") in ("success", "failure") for j in jobs_of(r["id"])):
            return r["head_sha"]
    return None


def gh(path):
    """Call `gh api PATH` and return the decoded JSON; raises GhError on a failed call."""
    r = subprocess.run(["gh", "api", path], capture_output=True, text=True, check=False)
    if r.returncode != 0:
        raise GhError("gh api %s: exit %d: %s" % (path, r.returncode, r.stderr.strip() or "(no stderr)"))
    return json.loads(r.stdout)


def jobs_of_run(repo, run_id, get=None):
    """Every job of one run, all pages. A page shorter than PER_PAGE, or reaching total_count, is the last one."""
    get = get or gh   # looked up at the call, not at the definition, so that a test's fake reaches it
    jobs = []
    for page in range(1, MAX_PAGES + 1):
        data = get("repos/%s/actions/runs/%d/jobs?per_page=%d&page=%d" % (repo, run_id, PER_PAGE, page))
        batch = data["jobs"]
        jobs.extend(batch)
        if len(batch) < PER_PAGE or len(jobs) >= data.get("total_count", 0):
            return jobs
    raise GhError("run %d has more than %d pages of jobs" % (run_id, MAX_PAGES))


def main():
    """Print `run=false` only when the last nightly FULL measured the head of main, else `run=true`.

    An API error answers `run=true`; the reasoning goes to stderr. The exit status is always 0.
    """
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--repo", required=True)
    ap.add_argument("--head", required=True)
    ap.add_argument("--current", required=True, type=int)
    a = ap.parse_args()
    try:
        runs = gh("repos/%s/actions/workflows/nightly.yml/runs?branch=main&per_page=30" % a.repo)["workflow_runs"]
        last = last_full(runs, lambda i: jobs_of_run(a.repo, i), a.current)
    except (GhError, OSError, ValueError, KeyError) as e:
        print("the last FULL could not be read (%s): the FULL runs" % e, file=sys.stderr)
        print("run=true")
        return 0
    if last is None:
        print("no earlier nightly ran the FULL: it runs", file=sys.stderr)
    elif last == a.head:
        print("the last FULL measured %s, the head of main: nothing to do" % last, file=sys.stderr)
    else:
        print("the last FULL measured %s, main is at %s: the FULL runs" % (last, a.head), file=sys.stderr)
    print("run=%s" % ("false" if last == a.head else "true"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
