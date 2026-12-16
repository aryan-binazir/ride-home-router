# Ride details and selection

Choose a place, direction, time, riders and drivers for one ride.

## Sub-features

- `catalog` Location search and input validation.
- `pickers` People filters, selection and draft restore.
- `pickup` Clock changes and recalculation.

## How to get to it (user POV)

Open Planner at / or /m. Use the location button, Dropoff or Pickup, the clock and both Choose buttons. Return from results through Edit plan.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `catalog` Page the place chooser, search for no matches, close and reopen. Search community and choose the center. Clear the clock. Check invalid time, missing selections and invalid mode rejection.
- `pickers` In both dialogs page forward and back, search for no result, clear, filter by Synthetic youth group and select all matches. Close and reload. Expect 36 riders and 28 drivers. Clear all returns both counts to zero.
- `pickup` Use Done to accept individual selections. After calculating, use Back to routes unchanged, then change the clock and Discard changes. Recalculate with another arrival time.

## Gotchas

The phone hides the ticket summary. Read the location button there. Filters and selections survive independently.
