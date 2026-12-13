import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent


class AgentContractTests(unittest.TestCase):
    def test_error_contract(self):
        with tempfile.TemporaryDirectory() as d:
            policy = Path(d) / "bad.json"
            policy.write_text('{"checks":[]}')
            p = subprocess.run(
                [sys.executable, str(ROOT / "ci_step_proof.py"), "1", "--repo", "example/repo",
                 "--policy", str(policy), "--json"], capture_output=True, text=True,
            )
        self.assertEqual(p.returncode, 2)
        self.assertEqual(p.stderr, "")
        result = json.loads(p.stdout)
        self.assertEqual(result["schema_version"], 1)
        self.assertFalse(result["passed"])
        self.assertIn("checks", result["error"]["message"])

    def test_skill_copies_match(self):
        canonical = ROOT / ".agents/skills/verify-ci-steps/SKILL.md"
        claude = ROOT / ".claude/skills/verify-ci-steps/SKILL.md"
        self.assertEqual(canonical.read_bytes(), claude.read_bytes())

    def test_version(self):
        p = subprocess.run([sys.executable, str(ROOT / "ci_step_proof.py"), "--version"],
                           capture_output=True, text=True, check=True)
        self.assertEqual(p.stdout.strip(), "ci-step-proof 0.1.0")
