import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from ci_step_proof import inspect, ProofError, report_rule

HEAD = "a" * 40
OLD = "b" * 40
RULE = {"workflow": ".github/workflows/ci.yml", "job": "Web checks", "steps": ["Run visual tests"]}
ROOT = Path(__file__).resolve().parent.parent


def run(rid=42, number=1, **overrides):
    return dict(id=rid, run_number=number, path=RULE["workflow"], head_sha=HEAD,
                status="completed", run_attempt=1, html_url="https://github.com/example/demo/actions/runs/42") | overrides


def job(step="success", **overrides):
    return dict(name=RULE["job"], head_sha=HEAD, status="completed", conclusion="success",
                html_url="https://github.com/example/demo/actions/runs/42/job/51",
                steps=[] if step is None else [dict(name=RULE["steps"][0], status="completed", conclusion=step)]) | overrides


class RuleTests(unittest.TestCase):
    def verdict(self, runs, jobs):
        return report_rule(RULE, runs, lambda r: jobs[r["id"]], HEAD)["state"]

    def test_pass(self):
        self.assertEqual(self.verdict([run()], {42: [job()]}), "passed")

    def test_green_job_with_skipped_required_step(self):
        self.assertEqual(self.verdict([run()], {42: [job("skipped")]}), "skipped")

    def test_green_job_with_absent_required_step(self):
        self.assertEqual(self.verdict([run()], {42: [job(None)]}), "unknown")

    def test_selected_step_failure_in_green_job(self):
        self.assertEqual(self.verdict([run()], {42: [job("failure")]}), "failed")

    def test_old_head_is_not_evidence(self):
        self.assertEqual(self.verdict([run(head_sha=OLD)], {}), "unknown")

    def test_old_job_head_is_not_evidence(self):
        self.assertEqual(self.verdict([run()], {42: [job(head_sha=OLD)]}), "unknown")

    def test_latest_run_does_not_fall_back(self):
        self.assertEqual(self.verdict([run(), run(43, 2, status="queued")], {42: [job()]}), "pending")

    def test_duplicate_job_is_ambiguous(self):
        self.assertEqual(self.verdict([run()], {42: [job(), job()]}), "unknown")

    def test_duplicate_step_is_ambiguous(self):
        steps = job()["steps"] * 2
        self.assertEqual(self.verdict([run()], {42: [job(steps=steps)]}), "unknown")

    def test_wrong_event_ignored(self):
        result = report_rule(RULE | {"event": "pull_request"}, [run(event="push")],
                             lambda _: self.fail("should not read jobs"), HEAD)
        self.assertEqual(result["state"], "unknown")

    def test_head_change_fails_closed(self):
        heads = iter([HEAD, OLD])
        def api(endpoint, collection=None):
            if "/pulls/" in endpoint:
                return {"head": {"sha": next(heads)}}
            if collection == "workflow_runs":
                return []
            self.fail(endpoint)
        with self.assertRaisesRegex(ProofError, "head changed"):
            inspect("example/demo", 123, [RULE], api)

    def test_partial_retry_does_not_inherit_previous_attempt(self):
        def api(endpoint, collection=None):
            if "/pulls/" in endpoint:
                return {"head": {"sha": HEAD}}
            if collection == "workflow_runs":
                return [run(run_attempt=2)]
            self.assertIn("/attempts/2/jobs", endpoint)
            return []
        self.assertFalse(inspect("example/demo", 123, [RULE], api)["passed"])


class CommandTests(unittest.TestCase):
    def invoke(self, conclusion):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            shim = base / "gh"
            shim.write_text(f"#!{sys.executable}\n" + """
import json, os, sys
from pathlib import Path
assert sys.argv[1:6] == ['api', '--hostname', 'github.com', '--method', 'GET']
endpoint = sys.argv[-1]
payload = json.loads(Path(os.environ["CI_PROOF_TEST_DATA"]).read_text())
if "head_sha=" in endpoint:
    assert sys.argv[6:7] == ["--paginate"]
    assert endpoint.endswith("head_sha=" + payload["head"] + "&per_page=100")
    result = [{"workflow_runs": [dict(payload["run"], head_sha="b" * 40)]},
              {"workflow_runs": [payload["run"]]}]
elif "/attempts/2/jobs" in endpoint:
    assert sys.argv[6:7] == ["--paginate"]
    result = [{"jobs": []}, {"jobs": [payload["job"]]}]
elif endpoint.endswith("/pulls/123"):
    result = {"head": {"sha": payload["head"]}}
else:
    raise RuntimeError(endpoint)
if isinstance(result, list):
    for page in result:
        print(json.dumps(page))
else:
    print(json.dumps(result))
""")
            shim.chmod(0o755)
            fixture = base / "fixture.json"
            fixture.write_text(json.dumps(dict(head=HEAD, run=run(run_attempt=2), job=job(conclusion))))
            env = dict(os.environ, PATH=f"{tmp}{os.pathsep}{os.environ.get('PATH', '')}",
                       CI_PROOF_TEST_DATA=str(fixture))
            return subprocess.run([sys.executable, str(ROOT / "ci_step_proof.py"), "123", "--repo",
                                   "example/demo", "--policy", str(ROOT / "example-policy.json"),
                                   "--json"], env=env, capture_output=True, text=True)

    def test_cli_pass(self):
        result = self.invoke("success")
        self.assertEqual(result.returncode, 0, result.stderr)
        check = json.loads(result.stdout)["checks"][0]
        self.assertEqual(check["attempt"], 2)
        self.assertEqual(check["state"], "passed")

    def test_cli_skip_returns_one(self):
        result = self.invoke("skipped")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(json.loads(result.stdout)["checks"][0]["state"], "skipped")

