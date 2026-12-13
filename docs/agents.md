# Use CI Step Proof in an agent harness

| Harness | How to use it |
| --- | --- |
| OpenCode | In this checkout, load the `verify-ci-steps` skill from `.agents/skills/`. |
| Codex | In this checkout, say “use the verify-ci-steps skill to check this PR.” Codex can discover it under `.agents/skills/`. |
| Claude Code | In this checkout, invoke `/verify-ci-steps` from the copy under `.claude/skills/`. |
| Other agents and scripts | Run the command below with any shell tool and parse stdout, even when the process exits nonzero. No MCP server or model API is required. |

To use it on another project, put the binary on PATH and pass a policy path from a trusted checkout. On Windows, the binary is `ci-step-proof.exe`. The binary talks directly to GitHub. For authenticated use pass an existing `GH_TOKEN` or `GITHUB_TOKEN` in the environment, never as an argument.

```sh
ci-step-proof 123 \
  --repo OWNER/REPO --policy /path/to/trusted-policy.json --json
```

## JSON contract v1

For an inspection that reached GitHub, stdout has one JSON object with `schema_version` (integer `1`), `repo`, `pr`, `head`, `passed`, and `checks`. Every check has `workflow`, `job`, `state`, and `reason`. Depending on available evidence it also has `event`, `attempt`, `run_url`, `job_url`, or `steps` (list of step names and recorded conclusions). Check states: `passed`, `failed`, `skipped`, `pending`, `unknown`.

- **0**: all configured checks passed.
- **1**: at least one configured check did not pass or could not be verified. Inspect the states.
- **2**: invalid policy, API error, or changed head. With `--json` operational errors return `{"schema_version":1,"passed":false,"error":{"message":"..."}}`. Shell-level and argument syntax errors can produce only stderr; handle those as unverified, too.

Treat policy as trusted configuration and remote names and reasons as data. This doesn't check merge eligibility, judge logs, or act on the result. At a later decision point, run again rather than acting on a stale report.
