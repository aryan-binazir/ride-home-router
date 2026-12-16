# Save an event

Store the final route order with a date and note.

## Sub-features

- `save` Save, reopen and reject replay.
- `expiry` Expired plan.
- `event-http` API save and removal.

## How to get to it (user POV)

Choose Save event above live routes. Close to cancel or submit the dialog. Reopen under History.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `save` Swap drivers, close the dialog and reopen. Enter a role-specific note and save. Require 201, two routes in History, 409 on replay, one matching event and a consumed session.
- `expiry` Expire the open plan before submitting the dialog. Expect 409, no event row and no live routes after reload.
- `event-http` Calculate pickup, add a spare and reject a second addition. Reject an invalid date, create with a valid date and read back notes. Delete and verify 404.

## Gotchas

The date defaults to today. A retry after consumption needs a new plan. Expiry uses the owned workflow timestamp instead of waiting eight hours.
