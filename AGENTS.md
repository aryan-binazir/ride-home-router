# Architecture

Before changing application code, use the [architecture map](docs/architecture.md) to find the owner, request flow, and focused checks. Use [CONTEXT.md](CONTEXT.md) for domain terms.

# Verification before merging

This repository uses local verification only. Keep GitHub Actions disabled and do not add CI workflows.

Run `make check` on every PR head. Add `make eval` for planner changes, [workflow checks](.agents/skills/verify-workflow-tla/SKILL.md) for models or covered code, and `make test` for database or browser changes. Exercise container changes with `make dev`. Record results in the PR and fix failures before merging.

Railway deploys `main` automatically. Before merging or pushing to `main`, run `make check-release` on a clean commit matching the deployment tree. For both `make test` and `make check-release`, set `TEST_DATABASE_URL` to a local test Postgres database and `BROWSER_TEST_BINARY` to Chrome or Chromium.

- Release: after every PR merges to `main`, run `make release` (patch by default; `make release LEVEL=minor|major` only if Ar says so or the PR has that label).

# Local agent environment

Use `make dev` for a populated isolated local environment. Requires Linux, Go and Podman; `DEV_RUNTIME=docker` explicitly selects a compatible runtime. Open the printed capability-bearing URL for automatic member login. The printed chooser offers admin, approved member and denied identities; use separate browser contexts for simultaneous accounts.

`make dev-status` prints URLs and logs. `make dev-stop` preserves data. `make dev-reset` recreates only this worktree's owned data. Stop/start after source changes to rebuild. Never share local state, keys or login URLs, and never use broad runtime cleanup commands. Provider responses and travel estimates are synthetic.

See [the local development runbook](docs/runbooks/local-development.md) for state, prerequisites, isolation, auth boundaries and verification. Production auth must remain enabled; local identity/browser tooling belongs only under `tools/dev` and must stay out of production artifacts.
