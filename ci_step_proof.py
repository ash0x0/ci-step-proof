#!/usr/bin/env python3
"""Read-only GitHub Actions step evidence for the current PR head."""
import argparse
import json
import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import urlencode

SCHEMA_VERSION = 1
VERSION = "0.1.0"

ACTIVE = {"queued", "requested", "waiting", "pending", "in_progress"}
FAILED = {"failure", "timed_out", "action_required", "startup_failure", "stale"}
REPO = re.compile(r"[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*")
SHA = re.compile(r"[0-9a-f]{40}")


class ProofError(Exception):
    pass


def gh(endpoint, collection=None):
    command = ["gh", "api", "--hostname", "github.com", "--method", "GET"]
    if collection:
        command += ["--paginate"]
    try:
        result = subprocess.run(command + [endpoint], capture_output=True, text=True, timeout=60)
    except FileNotFoundError:
        raise ProofError("Install GitHub CLI (gh) and run gh auth login.") from None
    except subprocess.TimeoutExpired:
        raise ProofError("GitHub API request timed out.") from None
    if result.returncode:
        raise ProofError(result.stderr.strip() or "GitHub API request failed.")
    if not collection:
        return json.loads(result.stdout)
    # gh --paginate emits one JSON document per page. Decode the stream
    # without requiring --slurp, which is absent in some packaged gh versions.
    pages, decoder = [], json.JSONDecoder()
    data = result.stdout.lstrip()
    while data:
        page, end = decoder.raw_decode(data)
        pages.append(page)
        data = data[end:].lstrip()
    if not pages or any(
        not isinstance(page, dict) or not isinstance(page.get(collection), list) for page in pages
    ):
        raise ProofError(f"Unexpected GitHub API response for {collection}.")
    return [entry for page in pages for entry in page[collection]]


def workflow_path(run):
    # Reusable/workflow references may include @refs/heads/... suffixes.
    return run.get("path", "").split("@", 1)[0]


def report_rule(rule, runs, jobs_for, head):
    out = dict(workflow=rule["workflow"], job=rule["job"])
    if rule.get("event"):
        out["event"] = rule["event"]

    def finish(state, reason):
        return dict(out, state=state, reason=reason)

    matches = [
        run for run in runs
        if run.get("head_sha") == head and workflow_path(run) == rule["workflow"]
        and (not rule.get("event") or run.get("event") == rule["event"])
    ]
    if not matches:
        return finish("unknown", "No matching run for this commit.")
    # Run numbers are monotonic within one workflow. Do not fall back to an older run.
    run = max(matches, key=lambda x: (x["run_number"], x["id"]))
    out.update(run_url=run["html_url"], attempt=run["run_attempt"])
    if run.get("status") in ACTIVE:
        return finish("pending", "Latest matching run is still active.")
    if run.get("status") != "completed":
        return finish("unknown", "Latest matching run has an unrecognized status.")
    jobs = [j for j in jobs_for(run) if j.get("name") == rule["job"]]
    if len(jobs) != 1:
        return finish("unknown", "Expected exactly one named job in the latest attempt.")
    job = jobs[0]
    if job.get("head_sha") != head:
        return finish("unknown", "Job commit does not match the PR head.")
    out["job_url"] = job["html_url"]
    if job.get("status") in ACTIVE:
        return finish("pending", "Job is still active.")
    if job.get("status") != "completed":
        return finish("unknown", "Job has an unrecognized status.")
    verdicts = []
    for name in rule["steps"]:
        matches = [s for s in (job.get("steps") or []) if s.get("name") == name]
        if len(matches) == 1:
            step = matches[0]
            verdict = (step.get("conclusion") or "unknown") if step.get("status") == "completed" else "unknown"
        else:
            verdict = "missing" if not matches else "ambiguous"
        verdicts.append({"name": name, "conclusion": verdict})
    out["steps"] = verdicts
    conclusion = job.get("conclusion")
    if conclusion in FAILED or any(s["conclusion"] in FAILED for s in verdicts):
        return finish("failed", "Job or required step failed.")
    if conclusion == "skipped" or any(s["conclusion"] == "skipped" for s in verdicts):
        return finish("skipped", "Job or required step was skipped.")
    if conclusion != "success" or any(s["conclusion"] != "success" for s in verdicts):
        return finish("unknown", "Success could not be verified for every required step.")
    return finish("passed", "Job and every required step succeeded.")


def policy(path):
    value = json.loads(Path(path).read_text(encoding="utf-8"))
    if not isinstance(value, dict) or set(value) != {"checks"}:
        raise ProofError("Policy must be a JSON object with a checks array.")
    rules = value["checks"]
    if not isinstance(rules, list) or not rules:
        raise ProofError("Policy requires a nonempty checks array.")
    def nonempty(x):
        return isinstance(x, str) and bool(x.strip())
    for r in rules:
        if not isinstance(r, dict) or set(r) - {"workflow", "job", "steps", "event"}:
            raise ProofError("Each check needs workflow, job and steps, with optional event.")
        workflow = r.get("workflow", "")
        steps = r.get("steps")
        if (not isinstance(workflow, str)
                or not re.fullmatch(r"\.github/workflows/[A-Za-z0-9_.-]+\.ya?ml", workflow)
                or not nonempty(r.get("job"))
                or not isinstance(steps, list) or not steps
                or not all(map(nonempty, steps)) or len(steps) != len(set(steps))
                or ("event" in r and not nonempty(r["event"]))):
            raise ProofError("Check needs a workflow path, exact job name, and unique nonempty step names.")
    return rules


def inspect(repo, pr, rules, api=gh):
    base = f"repos/{repo}"
    pr_endpoint = f"{base}/pulls/{pr}"
    def read_head():
        head = api(pr_endpoint)["head"]["sha"]
        if not SHA.fullmatch(head):
            raise ProofError("GitHub returned an invalid PR head SHA.")
        return head

    head = read_head()
    runs = api(f"{base}/actions/runs?" + urlencode({"head_sha": head, "per_page": 100}), "workflow_runs")
    cache = {}
    def jobs_for(run):
        key = (int(run["id"]), int(run["run_attempt"]))
        if key not in cache:
            rid, attempt = key
            cache[key] = api(f"{base}/actions/runs/{rid}/attempts/{attempt}/jobs?per_page=100", "jobs")
        return cache[key]

    checks = [report_rule(rule, runs, jobs_for, head) for rule in rules]
    if read_head() != head:
        raise ProofError("The PR head changed while checking. Run the command again.")
    return {"schema_version": SCHEMA_VERSION, "repo": repo, "pr": pr, "head": head, "checks": checks,
            "passed": all(c["state"] == "passed" for c in checks)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", action="version", version=f"ci-step-proof {VERSION}")
    parser.add_argument("pr", type=int, help="Pull request number (positive integer)")
    parser.add_argument("--repo", required=True, help="GitHub.com repository as OWNER/REPO")
    parser.add_argument("--policy", required=True, help="Path to a local JSON policy")
    parser.add_argument("--json", action="store_true", help="Print JSON instead of a human-readable report")
    args = parser.parse_args()
    if args.pr < 1 or not REPO.fullmatch(args.repo):
        parser.error("Expected a positive PR number and GitHub.com OWNER/REPO.")
    try:
        report = inspect(args.repo, args.pr, policy(args.policy))
    except (ProofError, ValueError, TypeError, AttributeError, KeyError, OSError) as error:
        if args.json:
            print(json.dumps({"schema_version": SCHEMA_VERSION, "passed": False,
                              "error": {"message": str(error)}}))
        else:
            print(f"ci-step-proof: {error}", file=sys.stderr)
        return 2
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print(f"{args.repo} #{args.pr}  {report['head']}")
        for check in report["checks"]:
            print(f"{check['state'].upper():7} {check['workflow']} / {check['job']}: {check['reason']}")
            if check.get("job_url") or check.get("run_url"):
                print("        " + (check.get("job_url") or check["run_url"]))
            for step in check.get("steps", []):
                print(f"        {step['conclusion']:10} {step['name']}")
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())

