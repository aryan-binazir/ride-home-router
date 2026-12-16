# Labels and bulk membership

Create groups, find them and change roster membership.

## Sub-features

- `labels` Create, rename and delete.
- `label-search` Filter and clear.
- `label-duplicate` Reject duplicate names.
- `labels-http` Label API lifecycle.
- `participants-browse`, `drivers-browse` Bulk membership.
- `pickers` Filter a plan by group.

## How to get to it (user POV)

Roster → Labels, /labels or the phone results menu. The person form has checkboxes. Both rosters have a Labels toolbar. The planner has group filters.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `labels` Cancel Add label, reject blank, create, rename and reopen. Cancel deletion, confirm it and check absence after reload.
- `label-search` Search for neighbors and clear. Synthetic youth group disappears then returns.
- `label-duplicate` Submit Synthetic neighbors against the existing roster. Expect an error and one matching row.
- `labels-http` Use /api/v1/labels for invalid and successful creation, update, detail and permanent deletion.
- `participants-browse`, `drivers-browse` Use Labels with a selection. Search the label chooser, add then remove the group and check the tag on reload.
- `pickers` Filter riders and drivers by group. Select every match, clear filters and retain selection.

## Gotchas

Deleting a label is permanent. Clearing a filter differs from clearing selected people.
