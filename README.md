# CI Step Proof

**A green GitHub Actions job doesn't tell you which steps ran.** This read-only CLI checks named steps in a pull request's current commit and links you to the job.

## Install

- **No Go needed:** download the archive for your OS and CPU from [GitHub Releases](https://github.com/ash0x0/ci-step-proof/releases). If there is no tagged release yet, use a [successful Package binaries run](https://github.com/ash0x0/ci-step-proof/actions/workflows/package.yml) and download its `ci-step-proof-native` artifact instead. GitHub may require login for Actions artifacts.
- **With Go 1.25+:** `go install github.com/ash0x0/ci-step-proof@main` installs the latest source from the default branch. Use a published tag such as `@v0.2.0` for repeatable installs. The Go bin directory must be on PATH. Run `ci-step-proof --version` to confirm your install.

## Quick start

These examples use the version from `main`. For a released binary, follow the README at its version tag.

Run the native binary for your OS and CPU. It needs network access to GitHub and standard HTTPS trust roots, but no Python, Go installation, GitHub CLI, or third-party runtime. Public repositories can be queried without a token, subject to GitHub’s anonymous API limits. For private repositories or higher rate limits, provide an existing read-only `GH_TOKEN` (or `GITHUB_TOKEN`); private repositories need Actions and pull requests read permission. No tokens are stored and no repository state is written.

1. Discover the workflow runs, then the exact job and step names. Replace the example URL and run ID:

```sh
ci-step-proof init https://github.com/OWNER/REPO/pull/123
ci-step-proof init https://github.com/OWNER/REPO/pull/123 --run 456
```

2. Copy [example-policy.json](example-policy.json), or pass `--job NAME --step NAME` to the second command to print a starter policy. Fill in the checks you actually require before using it. If the target repository keeps a reviewed `.ci-step-proof.json` on its base branch, skip the local file: the checker reads that policy at the PR's base commit, never from unreviewed PR contents.
3. Run:

```sh
ci-step-proof https://github.com/OWNER/REPO/pull/123 --policy example-policy.json
```

Add `--json` for machine-readable output. Exit codes: **0** verified, **1** not verified (failed, skipped, pending, or unknown), **2** invalid input, API error, or changed PR head.

Example (fictional):

```text
example/demo #123  0123456789abcdef0123456789abcdef01234567
SKIPPED .github/workflows/ci.yml / Web checks: Job or required step was skipped.
        https://github.com/example/demo/actions/runs/42/job/51
        skipped    Run visual tests
```

## When one workflow runs more than one suite

For a one-check policy, add `--run 456` or paste the full Actions run URL to choose the intended run on the current PR head. A stale, wrong-workflow, or wrong-event run never passes. Use `run_id` in each check when a policy needs multiple explicit runs. Job and older-attempt URLs are not accepted: CI Step Proof always checks the chosen run’s latest attempt.

For reusable policies, use different workflow files or set distinct, stable [workflow run names](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#run-name) such as `Extended / smoke` and `Extended / visual`. Set each check's optional `run_title` to that exact display name and, where appropriate, set `event`. When a newer run for that suite is pending or fails, the checker does not fall back to an older green run. An ordinary PR title shared across suites is not a suite identifier.

## Open PR status

```sh
ci-step-proof status --repo OWNER/REPO --policy example-policy.json --limit 10
```

This uses a reusable policy (no fixed `run_id` values) and shows recent open PRs as ready, fix required, pending, or unverified, with job links. Without `--policy`, it loads `.ci-step-proof.json` once from the repository's default branch. Ready means configured CI evidence, not approval to merge. Add `--json` for agents.

## For coding agents

The same read-only CLI is usable from OpenCode, Claude Code, Codex, and any harness with a shell. This repo ships a discovery skill and a versioned JSON result, so agents need not parse workflow logs or guess from a green badge. See the [copyable prompt](docs/agent-prompt.md) or [skill setup and output contract](docs/agents.md).

## What it verifies

- Only runs and jobs whose head SHA matches the current PR head. Checks the head again before reporting.
- Only the selected run, or the newest run matching the configured workflow, event and optional run title, and only its latest attempt. No fallback to earlier green attempts. A partial rerun with no matching job is unknown, even if an older attempt had one.
- Both the named job and each required step must report success. Duplicate job names require a more specific configuration upstream; duplicate step names are ambiguous. A skipped or absent step is never green.

This reports GitHub's recorded status, not independent proof of what a script did. Use trusted workflows and policies. It does not evaluate a merge commit, branch protection, or whether a PR may merge. Initial support is GitHub.com only. GitHub's run metadata doesn't prove what the workflow checked out or what each step did; for example, a matching `pull_request_target` run is not by itself evidence that PR code was tested.

## Build from source

Go 1.25 or newer is needed to build, not to run. There are no Go module dependencies.

```sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ci-step-proof .
```

That command is for POSIX shells. Use `go build -trimpath -ldflags="-s -w" -o ci-step-proof.exe .` on Windows; the project does not use cgo. For cross-builds, see [distribution](docs/distribution.md).

## Test

```sh
go test ./...
```

The tests use a local GitHub API fixture; no real repository or account is required. This repository contains no private CI logs or data.

License: MIT.

