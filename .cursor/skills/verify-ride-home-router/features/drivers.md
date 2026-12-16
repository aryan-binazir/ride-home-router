# Drivers

Maintain driver addresses, labels and personal vehicle seats.

## Sub-features

- `drivers` Driver records, seats, deletion and recovery.
- `drivers-browse` Paging, search, addresses and group membership.
- `drivers-match` Resolve uncertain driver addresses.
- `drivers-http` Driver API lifecycle.

## How to get to it (user POV)

Roster → Drivers, /drivers, the results menu, empty Drivers, /m/people/drivers or /m/people?kind=drivers. Import also opens here.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `drivers` Cancel Add driver. Reject a blank record and zero seats. Save five seats, a location name and a label. Edit the name and address, cancel deletion, delete, reload and restore. Check the revised driver on Active.
- `drivers-browse` Page both ways, search for no match then Synthetic driver 01, inspect the address and select visible. Clear, select again, add and remove Synthetic neighbors and reload each time.
- `drivers-match` Fix one guessed address and confirm another. Require verified and confirmed markers after saving.
- `drivers-http` Reject an empty POST. Create and edit through /api/v1/drivers. Check detail, deletion, the deleted list and restoration.

## Gotchas

The seat count excludes the driver. Changing an event van leaves personal capacity alone. Rows 12 and 13 need synthetic guessed markers because the provider only returns verified matches.
