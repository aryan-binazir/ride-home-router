# HTTP clients

Use the local service under the same signed identity as the browser.

## Sub-features

- `api` Health, lists and session changes.
- `participants-http`, `drivers-http`, `labels-http`, `activity-locations-http`, `org-vehicles-http` Catalog and roster resources.
- `import-http`, `event-http` Import and event resources.
- `save`, `identity`, `denied` Access and replay errors.

## How to get to it (user POV)

The local origin serves /healthz and /api/v1. Use the context request client with its own Origin. Do not export authentication material.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `api` Read health, ready, settings, each roster and events. Reject malformed input, calculate, reload the session, time a car, swap, reset, move, reject a stale move and reverse by batch. Expect 204 for a missing session.
- `participants-http`, `drivers-http`, `labels-http`, `activity-locations-http`, `org-vehicles-http` Exercise collection and item writes. Read the new value and confirm deletion or restore.
- `import-http`, `event-http` Check import cancellation and replay, event creation, detail and deletion.
- `save`, `identity`, `denied` Check consumed sessions, protected resources and role restrictions.

## Gotchas

Client calls use local cookie authentication. External bearer credentials and production auth are outside scope. Form-only endpoints stay with the browser features. Do not count every wire format as a tested page.
