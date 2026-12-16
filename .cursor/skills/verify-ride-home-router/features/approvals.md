# Approved accounts

Allow or remove an email and inspect the administrator list.

## Sub-features

- `approvals` Approve, cancel removal and revoke.
- `access-change` Check a change by switching accounts.
- `identity`, `denied` Permission boundaries.

## How to get to it (user POV)

Open Settings → Access as admin. The identity chooser lets you check access with another account.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `approvals` Read the admin list, reject an admin email, approve proof@example.test and reload. Cancel removal, confirm it and reload. The original member remains.
- `access-change` Approve denied@example.test, switch to it and enter Planner. Switch back, revoke access and require the denied destination and 403.
- `identity`, `denied` Check the member cannot manage accounts and the denied identity cannot enter the app.

## Gotchas

Use only synthetic addresses. The dev chooser issues a fresh session. This does not test an external invitation or mail delivery.
