# Pages and mobile bookmarks

Reach every main page from desktop, phone and an active ride.

## Sub-features

- `navigation` Desktop and phone page links and bookmarks.
- `mobile-menu` Navigation from live results.
- `empty-links` Planner and History empty states.
- `no-vans` Fleet setup from a shortage.

## How to get to it (user POV)

Planner and the brand open /. Roster lists Participants, Drivers, Labels, Activity Locations and Vans. History and Settings sit alongside it. On phone results use Open navigation.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `navigation` At 1280 and 390 px follow every primary link. Check the destination, overflow and screenshot. Click the desktop brand. Follow /m and /m/ to Planner, /m/people to Participants, /m/people/drivers and /m/people?kind=drivers to Drivers, /m/places to locations, /m/places/vans to Vans and /m/history to History.
- `mobile-menu` Calculate on a phone, close the sheet, reopen it and follow each link. Return to Planner and require the live route each time.
- `empty-links` From empty History use Event Planning. Follow the missing location link and both empty people dialogs to their lists. Open Deleted to find the old records.
- `no-vans` Follow Vans from a shortage with no saved vans and verify the empty list.

## Gotchas

The brand hides on phones. Empty-state links require the last fixtures in the run. A viewport check does not establish native iOS behavior.
