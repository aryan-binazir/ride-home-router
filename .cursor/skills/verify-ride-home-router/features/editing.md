# Route changes

Move riders, exchange drivers or bring in a selected spare.

## Sub-features

- `editing` Rider movement, swap, undo and reset.
- `additional-driver` Search and add an unused driver.
- `editor-page` Standalone editor and paging.
- `overload` Overfilled cars and recovery.
- `api`, `event-http` JSON edits and validation.

## How to get to it (user POV)

Use each car's Move and Swap buttons, Add unused driver or the standalone /api/v1/routes/editor page for a live session.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `editing` Calculate nine riders with drivers 03 and 04. Collapse and reopen a car on phone. Move a rider, check removal, undo and check return. Swap drivers, cancel reset, then reset and require the original driver.
- `additional-driver` Select three drivers for one rider. Search for a missing spare and close. Add an unused driver. Check the second car after reload.
- `editor-page` Calculate one rider and 35 drivers. Open the full Add editor, page forward and back, choose a driver and submit. Read the session again.
- `overload` Fill two cars with twelve riders. Move a household, require disabled copying and saving, then reset and verify balance.
- `api`, `event-http` Use the JSON move, batch, reset, swap and add actions. Reject stale source, unselected or duplicate driver and invalid timing index.

## Gotchas

A stale source is a validation error. It does not prove a simultaneous revision conflict. The standalone form posts to /routes/choose under /api/v1.
