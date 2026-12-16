---
name: verify-ride-home-router
description: Drive Ride Home Router in local Chromium and through its HTTP API to verify access, rosters, imports, planning, handoffs, history and settings before handoff or after changes.
---

Read [the feature index](features/README.md) and the [local runbook](../../../docs/runbooks/local-development.md). Use synthetic people only. Never point these journeys at a shared instance, production, Clerk, Google or a delivery service.

## Launch

From the repository root on Linux, with Go matching go.mod, rootless Podman, Node 22+, npm, jq, Python 3, curl, Git and Chromium:

```sh
skill=.cursor/skills/verify-ride-home-router
BROWSER_TEST_BINARY=/usr/bin/chromium "$skill/verify"
```

This runs launch through cleanup in one command. Set DEV_RUNTIME=docker for Docker. The first run needs the Postgres 19 image, Go modules and npm access. The launcher gives each run a new private XDG_STATE_HOME under /tmp, installs its Node dependencies there and runs `make -s dev`. Go builds the checkout, migrates Postgres and seeds 72 participants, 56 drivers, 26 places, 26 vans and 24 events. The proxy and provider choose loopback ports. Two runs can coexist with distinct state roots. Never reuse someone else's dev state.

Wait for the doctor and a real login. A usable member sees the synthetic banner and Calculate routes. A listener alone proves nothing. The first command prints the proof directory and temporary state path. Keep state, login links, logs, cookies and provider configuration private. Use a fresh run after edits. The launcher rejects uncommitted changes to app inputs, so commit the build you intend to prove.

## Doctor

While the command runs, use the printed state path in a second shell:

```sh
read -r -p 'Verification XDG_STATE_HOME: ' XDG_STATE_HOME
export XDG_STATE_HOME
.cursor/skills/verify-ride-home-router/verify doctor
```

This read-only check requires Running from `make dev-status`, matching checkout and Go revision, the owned runner executable and listening socket, migration readiness at /healthz, the local identity chooser and an approved member row. It creates no browser session. Each drive then signs in afresh. If a session expires after one hour, repeat the run. Never copy a token between profiles.

## Drive

The wrapper invokes `NODE_PATH=$work/node_modules "$here/drive.cjs" "$dir" "$proof"` with the run's private dev directory and a separate evidence directory. Use the wrapper for every feature. The driver runs all journeys in order because some need earlier settings or calculations. It uses Playwright Core over Chromium's browser protocol, as in the repository's Chromium tests, and builds real spreadsheets in memory. Each role and journey gets a clean browser context.

Follow the feature's named steps. For example, use `#participants-dialog`, select Synthetic rider 01, choose Done and verify the selected count. Use visible controls for mutations. Check the second view after reload or read the corresponding resource. SQL supplies otherwise missing starting conditions and checks stored effects. Never count SQL setup as a user action. The final empty-state tests remove only this disposable seed.

## Evidence

By default proof lives in `$HOME/.local/share/rhr-proof/run.*`. Set PROOF to another private durable parent before launching. Read the printed run only:

```sh
read -r -p 'Evidence directory: ' proof
jq -r '.[] | [.role,.id,.status,.reason] | @tsv' "$proof/results.json"
jq 'group_by(.status) | map({status:.[0].status,count:length})' "$proof/results.json"
(cd "$proof" && sha256sum -c manifest && cat cleanup.txt)
```

Pair each role and ID with its steps, requests, observed text and matching PNGs. Require the action, visible outcome and independent effect, such as a restored row, changed clipboard or consumed session. A permission denial requires the expected denial and absence of protected content. A failed assertion or timeout needs investigation. A missing prerequisite is blocked. A partial file after a crash proves only the recorded steps. Report every missing ID. Keep defects separate from setup errors.

The dev runner substitutes signed identities and deterministic geocoding and timing responses. Chromium aborts every request outside the exact local origin and records the hostname. Maps proof ends at the intercepted navigation. Clipboard proof ends at reading back the synthetic message. No real navigation, provider accuracy or delivery is covered. Do not save traces, browser storage, raw requests, login URLs or database dumps.

## Cleanup

The EXIT trap runs `make dev-stop` with the same state root, checks the stopped container's ownership label, removes that container and anonymous volume, checks the listeners, deletes scratch and verifies the proof hashes. Require cleanup.txt and a successful manifest check even for failed runs. Never use global pruning, process-name kills or `make dev-reset` for teardown. Reset launches another stack.

If interrupted before the trap, retain the printed state path. Check ownership with the doctor, run `make dev-stop` under that XDG_STATE_HOME and follow the exact label, mount and port checks in [verify](verify) before removing anything. Keep the evidence directory.

## Helpers

[verify](verify) owns the lifecycle. [drive.cjs](drive.cjs) owns the browser steps, API assertions and evidence. Both run through the launch command. The suite exits nonzero on failures. Read blocked counts separately. Use `/maintain-verification-skill` when routes, roles, controls or fixtures change.
