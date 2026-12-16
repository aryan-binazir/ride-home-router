# Participants

Maintain rider names, pickup points, home addresses and group membership.

## Sub-features

- `participants` Create, edit, delete and restore riders.
- `participants-browse` Search, paging, address status and bulk labels.
- `participants-match` Fix and confirm uncertain addresses.
- `participants-http` Participant API lifecycle.

## How to get to it (user POV)

Roster → Participants, /participants, the results menu, the empty Riders dialog or /m/people. Use Active, Deleted, Labels or Import.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `participants` Cancel Add participant. Submit blank, then save a named stop, address and label. Reopen, edit the address and name, cancel deletion, delete, reload and restore from Deleted. Require the revised rider on Active.
- `participants-browse` Page forward and back. Search for no matches and Synthetic rider 01. Inspect the address, select visible, clear, use the header checkbox and add then remove Synthetic neighbors. Reload after each change.
- `participants-match` Use Fix address on one guessed row and Looks right on another. Expect verified and confirmed markers respectively.
- `participants-http` Reject an empty POST. Create, update, read, delete and restore through /api/v1/participants. Check the deleted list and the active detail.

## Gotchas

The geocoder returns rooftop matches. Rows 12 and 13 start this case with synthetic guessed markers. Reusing the same address preserves its prior match. Use different corrections per role.
