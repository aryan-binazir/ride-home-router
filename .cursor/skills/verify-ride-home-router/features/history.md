# Event history

Review saved rides and remove an event.

## Sub-features

- `history` Page, expand, collapse and remove.
- `legacy-history` Event without details.
- `save`, `event-http` Saved itineraries.
- `empty-links` Empty history.

## How to get to it (user POV)

Use History, /history, /m/history or the phone results menu. Empty History links back to Planner.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `history` Load the first 20 events, then Load More. Expand and collapse the last event, cancel then confirm deletion. Reload and require one fewer event. The member starts with 24, the admin with 23.
- `legacy-history` Open a synthetic event with no saved details. Require its warning, delete it and check absence on reload.
- `save`, `event-http` Inspect a newly saved itinerary and read an event through /api/v1/events/{id}.
- `empty-links` Follow Event Planning from an empty history.

## Gotchas

Seeded history predates this run's edits. A missing-detail warning differs from a populated legacy assignment. Legacy-only assignment rendering is unverified.
