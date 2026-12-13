# CI Step Proof

**A green GitHub Actions job doesn't tell you which steps ran.** This read-only CLI checks named steps in a pull request's current commit and links you to the job.

## Quick start

Requires Python 3.9+ and an authenticated [GitHub CLI](https://cli.github.com/). No Python packages, service, bot, token storage, GitHub writes, or merge automation. For a private repository your existing credential needs Actions and pull request read access.

1. Copy `example-policy.json` and set the workflow path, exact job display name, and required step names. Set optional `"event": "pull_request"` (or e.g. `workflow_dispatch`) to limit matching runs.
2. Run:

```sh
python3 ci_step_proof.py 123 --repo OWNER/REPO --policy example-policy.json
```

Add `--json` for machine-readable output. Exit codes: **0** verified, **1** not verified (failed, skipped, pending, or unknown), **2** invalid input, API error, or changed PR head.

Example (fictional):

```text
example/demo #123  0123456789abcdef0123456789abcdef01234567
SKIPPED .github/workflows/ci.yml / Web checks: Job or required step was skipped.
        https://github.com/example/demo/actions/runs/42/job/51
        skipped    Run visual tests
```

## For coding agents

The same read-only CLI is usable from OpenCode, Claude Code, Codex, and any harness with a shell. This repo ships a discovery skill and a versioned JSON result, so agents need not parse workflow logs or guess from a green badge. See [agent setup, invocation, and the output contract](docs/agents.md).

## What it verifies

- Only runs and jobs whose head SHA matches the current PR head. Checks the head again before reporting.
- Only the newest run for the configured workflow (and optional event), and only its latest attempt. No fallback to earlier green attempts. A partial rerun with no matching job is unknown, even if an older attempt had one.
- Both the named job and each required step must report success. Duplicate job names require a more specific configuration upstream; duplicate step names are ambiguous. A skipped or absent step is never green.

This reports GitHub's recorded status, not independent proof of what a script did. Use trusted workflows and policies. It does not evaluate a merge commit, branch protection, or whether a PR may merge. Initial support is GitHub.com only. If several runs with the same workflow path represent different modes, use distinct workflow files, separate events, or filter further in a later version; this release deliberately does not guess a mode from a green run.

## Test

```sh
python3 -m unittest discover -s tests -v
```

The CLI tests use a synthetic GitHub API fixture; no real repository or account is required. This repository is a standalone starter and contains no private CI logs or data.

License: MIT.

