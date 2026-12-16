# Ride Home Router verification map

Use [the skill](../SKILL.md) to run every row. Each ID is one journey per listed role. Both means approved member and admin in separate browser contexts. Denied users stop at the access boundary. A journey can have several actions and several feature links. Count it once per role. The driver compares this table with its registered cases before starting Chromium.

## Inventory

Reconcile [the mux](../../../../internal/server/server.go), [access routes](../../../../internal/access/http.go), [screens and partials](../../../../web/templates), [browser actions](../../../../web/static/js), [usage](../../../../README.md), [terms](../../../../CONTEXT.md) and [the runbook](../../../../docs/runbooks/local-development.md) when changing this map.

| Entry | Actions and feature ownership |
| --- | --- |
| /sign-in, /auth/config, local chooser | [Access](access.md), [approvals](approvals.md). Local login and renewal are dev infrastructure. |
| /, /m and /m/* | [Navigation](navigation.md), [selection](selection.md), [capacity](capacity.md). Planner includes location-editor, participants, drivers, vehicle-assignments and vehicle-editor under /api/v1/planner. |
| /participants, /drivers | [Participants](participants.md), [drivers](drivers.md), [imports](imports.md). Both use list, new, detail, edit, address/confirm, deleted, restore, labels/add and labels/remove. Imports use upload, sheet, mapping, session, progress, selection, cancel and commit. |
| /labels, /activity-locations, /vans | [Labels](labels.md), [places](locations.md), [vans](vans.md). Include planner/label-editor, label creation and edits, place recovery and org-vehicles. |
| /api/v1/routes | [Timings](timings.md), [editing](editing.md), [messages](handoff.md), [reviewer](reviewer.md), [event save](events.md). Includes calculate, calculate-with-org-vehicles, editor, choose, move-participant, swap-drivers, add-driver, reset, session, session/timings and feedback. |
| /history and /api/v1/events | [Event save](events.md), [history](history.md). Include list, detail and delete. |
| /settings | [Preferences](settings.md), [key](keys.md), [access and admins](approvals.md), [activity](activity.md). |
| /healthz and /api/v1 | [HTTP clients](api.md). Static assets load through the pages. |
| make dev, dev-status, dev-stop, dev-reset | [Local lifecycle](../SKILL.md). The app has no rider-facing CLI. Server, migrations, postgres-*, evaluation, build, checks and release are operator commands. Reset destroys edits and relaunches. Use a fresh root for each verification run. |

## Proof

Run the full command once per checkout revision. Match each ID below to the recorded role, steps, observed state and request statuses in results.json and the role-ID screenshots. For a mutation require a second read, clipboard comparison or stored effect. Treat an absent ID as unverified. Keep proof outside scratch. Report missing setup separately from reproduced product errors.

## Journeys

| ID | Role | Feature recipes |
| --- | --- | --- |
| `access-change` | admin | [Approved accounts](./approvals.md) |
| `activity` | admin | [Calculation activity](./activity.md) |
| `activity-locations` | both | [Activity locations](./locations.md) |
| `activity-locations-http` | both | [Activity locations](./locations.md), [HTTP clients](./api.md) |
| `additional-driver` | both | [Route changes](./editing.md) |
| `api` | both | [Route changes](./editing.md), [HTTP clients](./api.md) |
| `approvals` | admin | [Approved accounts](./approvals.md) |
| `automatic-login` | member | [Sign in and switch accounts](./access.md) |
| `catalog` | both | [Activity locations](./locations.md), [Ride details and selection](./selection.md) |
| `denied` | denied | [Sign in and switch accounts](./access.md), [Approved accounts](./approvals.md), [HTTP clients](./api.md) |
| `drivers` | both | [Drivers](./drivers.md) |
| `drivers-browse` | both | [Drivers](./drivers.md), [Labels and bulk membership](./labels.md) |
| `drivers-csv` | both | [Spreadsheet imports](./imports.md) |
| `drivers-http` | both | [Drivers](./drivers.md), [HTTP clients](./api.md) |
| `drivers-match` | both | [Drivers](./drivers.md) |
| `drivers-pages` | both | [Spreadsheet imports](./imports.md) |
| `drivers-xlsx` | both | [Spreadsheet imports](./imports.md) |
| `editing` | both | [Route changes](./editing.md) |
| `editor-page` | both | [Route changes](./editing.md) |
| `empty-activity` | admin | [Calculation activity](./activity.md) |
| `empty-links` | both | [Pages and mobile bookmarks](./navigation.md), [Event history](./history.md) |
| `event-http` | both | [Route changes](./editing.md), [Save an event](./events.md), [Event history](./history.md), [HTTP clients](./api.md) |
| `expiry` | both | [Save an event](./events.md) |
| `handoff` | both | [Route messages and Maps](./handoff.md) |
| `history` | both | [Event history](./history.md) |
| `households` | both | [Van assignment and capacity](./capacity.md) |
| `identity` | both | [Sign in and switch accounts](./access.md), [Preferences](./settings.md), [Approved accounts](./approvals.md), [Google Maps key](./keys.md), [Calculation activity](./activity.md), [HTTP clients](./api.md) |
| `import-http` | both | [Spreadsheet imports](./imports.md), [HTTP clients](./api.md) |
| `keys` | admin | [Calculation and travel times](./timings.md), [Google Maps key](./keys.md) |
| `label-duplicate` | both | [Labels and bulk membership](./labels.md) |
| `label-search` | both | [Labels and bulk membership](./labels.md) |
| `labels` | both | [Labels and bulk membership](./labels.md) |
| `labels-http` | both | [Labels and bulk membership](./labels.md), [HTTP clients](./api.md) |
| `legacy-history` | both | [Event history](./history.md) |
| `long-handoff` | both | [Route messages and Maps](./handoff.md) |
| `mobile-menu` | both | [Pages and mobile bookmarks](./navigation.md) |
| `navigation` | both | [Pages and mobile bookmarks](./navigation.md) |
| `no-vans` | both | [Pages and mobile bookmarks](./navigation.md), [Saved vans](./vans.md), [Van assignment and capacity](./capacity.md) |
| `older-activity` | admin | [Calculation activity](./activity.md) |
| `org-vehicles-http` | both | [Saved vans](./vans.md), [HTTP clients](./api.md) |
| `overload` | both | [Route changes](./editing.md), [Route messages and Maps](./handoff.md) |
| `oversized` | both | [Van assignment and capacity](./capacity.md) |
| `participants` | both | [Participants](./participants.md) |
| `participants-browse` | both | [Participants](./participants.md), [Labels and bulk membership](./labels.md) |
| `participants-csv` | both | [Spreadsheet imports](./imports.md) |
| `participants-http` | both | [Participants](./participants.md), [HTTP clients](./api.md) |
| `participants-match` | both | [Participants](./participants.md) |
| `participants-pages` | both | [Spreadsheet imports](./imports.md) |
| `participants-xlsx` | both | [Spreadsheet imports](./imports.md) |
| `pickers` | both | [Labels and bulk membership](./labels.md), [Ride details and selection](./selection.md) |
| `pickup` | both | [Ride details and selection](./selection.md), [Calculation and travel times](./timings.md) |
| `preferences` | both | [Reviewer notes](./reviewer.md), [Preferences](./settings.md) |
| `quota` | both | [Calculation and travel times](./timings.md) |
| `reviewer` | admin | [Reviewer notes](./reviewer.md) |
| `save` | both | [Save an event](./events.md), [Reviewer notes](./reviewer.md), [Event history](./history.md), [HTTP clients](./api.md) |
| `shortage` | both | [Van assignment and capacity](./capacity.md), [Calculation and travel times](./timings.md) |
| `vans` | both | [Saved vans](./vans.md) |
| `vans-picker` | both | [Van assignment and capacity](./capacity.md) |
