# Route messages and Maps

Copy instructions for drivers or parents without contacting anyone.

## Sub-features

- `handoff` Per-car, all-car and audience-specific messages.
- `long-handoff` Numbered navigation legs.
- `overload` Copy restrictions.

## How to get to it (user POV)

On a route use Copy for driver, Copy for parents or Preview. Above the list use Copy all routes. Preview offers both audiences, Copy message, Close and Google Maps.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `handoff` Read back each copy. Switch audiences, compare the preview with the clipboard, close and reopen, and click Google Maps. Require an intercepted Google host.
- `long-handoff` Choose twelve different households and the minibus. Inspect a measured driver preview for numbered legs one through four.
- `overload` Check the copy action is disabled until capacity is restored.

## Gotchas

The first three riders share one address. Use distinct households for multiple legs. No link may reach Google. An intercepted attempt does not prove external navigation.
