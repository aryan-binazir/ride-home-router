# Saved vans

Maintain shared vehicles separately from drivers' cars.

## Sub-features

- `vans` Fleet records and seat limits.
- `org-vehicles-http` Vehicle API lifecycle.
- `no-vans` Empty fleet recovery.

## How to get to it (user POV)

Roster → Vans, /vans, /m/places/vans, the phone sheet or the empty shortage link.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `vans` Cancel Add van, reject missing fields and zero capacity. Save five seats. Edit to seven, rename and reload. Cancel then confirm permanent deletion.
- `org-vehicles-http` Use /api/v1/org-vehicles for creation, edit, detail, validation and a 404 after deletion.
- `no-vans` Calculate with a one-seat driver and three riders. Follow the shortage link and require the empty Vans message.

## Gotchas

There is no Deleted tab. Run the no-vans fixture after all vehicle assignments.
