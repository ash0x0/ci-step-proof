# CI Step Proof

**A green GitHub Actions job doesn't tell you which steps ran.** This read-only CLI checks named steps in a pull request's current commit and links you to the job.

## Install

- **No Go needed:** download the archive for your OS and CPU from [GitHub Releases](https://github.com/ash0x0/ci-step-proof/releases). If there is no tagged release yet, use a [successful Package binaries run](https://github.com/ash0x0/ci-step-proof/actions/workflows/package.yml) and download its `ci-step-proof-native` artifact instead. GitHub may require login for Actions artifacts.
- **With Go 1.25+:** `go install github.com/ash0x0/ci-step-proof@main` installs the latest source from the default branch. Use a published tag such as `@v0.2.0` once it exists for repeatable installs. The Go bin directory must be on PATH. Run `ci-step-proof --version` to confirm your install.

## Quick start

Run the native binary for your OS and CPU. It needs network access to GitHub and standard HTTPS trust roots, but no Python, Go installation, GitHub CLI, or third-party runtime. Public repositories can be queried without a token, subject to GitHub’s anonymous API limits. For private repositories or higher rate limits, provide an existing read-only `GH_TOKEN` (or `GITHUB_TOKEN`); private repositories need Actions and pull requests read permission. No tokens are stored and no repository state is written.

1. Download [example-policy.json](example-policy.json) or copy it from a clone and set the workflow path, exact job display name, and required step names. Set optional `"event": "pull_request"` (or e.g. `workflow_dispatch`) to limit matching runs.
2. Run:

```sh
ci-step-proof 123 --repo OWNER/REPO --policy example-policy.json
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

The same read-only CLI is usable from OpenCode, Claude Code, Codex, and any harness with a shell. This repo ships a discovery skill and a versioned JSON result, so agents need not parse workflow logs or guess from a green badge. See the [copyable prompt](docs/agent-prompt.md) or [skill setup and output contract](docs/agents.md).

## What it verifies

- Only runs and jobs whose head SHA matches the current PR head. Checks the head again before reporting.
- Only the newest run for the configured workflow (and optional event), and only its latest attempt. No fallback to earlier green attempts. A partial rerun with no matching job is unknown, even if an older attempt had one.
- Both the named job and each required step must report success. Duplicate job names require a more specific configuration upstream; duplicate step names are ambiguous. A skipped or absent step is never green.

This reports GitHub's recorded status, not independent proof of what a script did. Use trusted workflows and policies. It does not evaluate a merge commit, branch protection, or whether a PR may merge. Initial support is GitHub.com only. If several runs with the same workflow path represent different modes, use distinct workflow files, separate events, or filter further in a later version; this release deliberately does not guess a mode from a green run.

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

