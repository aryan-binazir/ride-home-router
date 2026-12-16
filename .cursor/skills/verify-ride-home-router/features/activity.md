# Calculation activity

Inspect route calculation times grouped by Eastern day.

## Sub-features

- `empty-activity` Initial empty view.
- `activity` Daily calculation times.
- `older-activity` Prior dates and paging.
- `identity` Member restrictions.

## How to get to it (user POV)

Admin opens Settings → Activity. Expand each day and use Show older days.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `empty-activity` Before the first solve require No route calculations yet.
- `activity` After multiple calculations collapse and reopen today's group. Check individual timestamps.
- `older-activity` Start with 16 prior dates. Request older days and require additional groups.
- `identity` Verify member requests receive 403.

## Gotchas

History tracks saved events. Activity tracks calculations even without a save. Prior dates are fixture rows, not evidence of old calculations.
