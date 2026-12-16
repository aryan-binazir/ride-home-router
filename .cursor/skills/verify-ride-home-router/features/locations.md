# Activity locations

Manage the places where rides start or end.

## Sub-features

- `activity-locations` Place creation, address edits and recovery.
- `activity-locations-http` Location API lifecycle.
- `catalog` Plan location lookup.

## How to get to it (user POV)

Roster → Activity Locations, /activity-locations, /m/places, the phone sheet or the planner's empty location link.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `activity-locations` Cancel creation. Reject missing values, add a named place, reopen, rename and re-geocode. Cancel deletion, confirm removal and restore via Deleted. Reload Active.
- `activity-locations-http` Create, change and read the place. Require 404 after removal, a deleted entry and successful restore under /api/v1/activity-locations.
- `catalog` Page, search and choose a saved location in Planner. Verify the selected place.

## Gotchas

The standalone Add location dialog is on the page. Edit loads a separate dialog. A removed place cannot be selected until restored.
