# Calculation and travel times

Plan dropoff from the activity or pickup ending there and inspect measured travel.

## Sub-features

- `pickup` Pickup, trip detail and timing refresh.
- `shortage` Dropoff after a shortage.
- `quota` Monthly limit.
- `keys` Missing key.

## How to get to it (user POV)

Choose Calculate routes, or Recalculate after a shortage. Expand More and each car's timing summary. Reload the plan for Show timings.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `pickup` Set Pickup and 18:45. Inspect totals and trip legs. Reload and request timings. Discard a clock edit and require 6:45 PM. Recalculate at 20:00 for 8:00 PM.
- `shortage` Recalculate Dropoff after increasing capacity and verify a van route.
- `quota` Start with a spent monthly routes budget. Calculate and require the exhausted message, riders and enabled Copy all routes. Restore the ceiling.
- `keys` After admin deletes the synthetic key, a fresh-coordinate plan has unavailable timings. Restore the key.

## Gotchas

These are deterministic estimates. The seed cannot produce a transient Compute Routes failure. Failed timing retry remains unverified. The spent budget case tests a different state.
