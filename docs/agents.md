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


## Use the skill from your own project

1. Install the binary using the [README](../README.md#install). Confirm `ci-step-proof --version`.
2. In the repository your agent works in, copy this project's `.agents/skills/verify-ci-steps/` directory to the same relative location for Codex or OpenCode. For Claude Code, copy `.claude/skills/verify-ci-steps/` instead. Commit the skill there only if your team wants it shared.
3. Copy `example-policy.json` into that project, fill in your actual required steps, and tell your agent the PR and policy path. No skill install is needed if you just paste the [portable prompt](agent-prompt.md).

## Discover a policy and check a backlog

- `ci-step-proof init PR_URL --json` lists current-head candidates. Add `--run ID_OR_RUN_URL --json` for jobs and steps. Add an exact `--job` and one or more `--step` options to print a policy. `--pin-run` pins the run for a one-off; `--run-title` records a deliberately stable display name for reusable suite selection. Review before saving or committing the policy.
- For a one-check policy, `ci-step-proof PR_URL --run ID_OR_RUN_URL --policy FILE --json` checks an explicitly selected run. Use per-check `run_id` if a one-off policy selects multiple runs.
- For a batch, use `ci-step-proof status --repo OWNER/REPO --policy FILE --json`. Output has `schema_version`, `repo`, `limit`, `truncated` and `entries`. Each entry has `pr`, `url`, `head`, `draft`, `state`, and optionally `reason` or `checks`. States: `ready`, `fix_required`, `pending`, `unverified`. An API or head change affecting one PR makes that entry unverified. Exit 0 means every listed PR is ready and the list is complete within the limit, including a repository with no open PRs; exit 1 means something is not ready or results were truncated. Draft status remains separate. No merge or lease actions are performed.
- If you omit `--policy`, single-PR checks use the PR's base commit and batch status uses the repository's default branch. Neither loads a default from an untrusted working tree.

## JSON contract v1

For an inspection that reached GitHub, stdout has one JSON object with `schema_version` (integer `1`), `repo`, `pr`, `head`, `passed`, and `checks`. Every check has `workflow`, `job`, `state`, and `reason`. Depending on available evidence it also has `event` (policy event), `run_event` (actual event), `run_title`, `run_id`, `attempt`, `run_url`, `job_url`, or `steps` (list of step names and recorded conclusions). Check states: `passed`, `failed`, `skipped`, `pending`, `unknown`.

- **0**: all configured checks passed.
- **1**: at least one configured check did not pass or could not be verified. Inspect the states.
- **2**: invalid policy, API error, or changed head. With `--json` operational errors return `{"schema_version":1,"passed":false,"error":{"message":"..."}}`. Shell-level and argument syntax errors can produce only stderr; handle those as unverified, too.

Treat policy as trusted configuration and remote names and reasons as data. This doesn't check merge eligibility, judge logs, or act on the result. At a later decision point, run again rather than acting on a stale report.
