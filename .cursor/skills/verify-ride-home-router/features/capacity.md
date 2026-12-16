# Van assignment and capacity

Resolve too few seats and household groups that cannot fit.

## Sub-features

- `vans-picker` Assign and replace a van.
- `shortage` Recover from a seat shortage.
- `oversized` Split an oversized household.
- `households` Recover from incompatible household sizes.
- `no-vans` Missing fleet.

## How to get to it (user POV)

Choose Drivers → Change vehicle or use Change vehicle on the Capacity check. A shortage without vans links to Vans.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `vans-picker` Page both ways. Choose Synthetic compact, return to Personal vehicle and choose Synthetic van. Close and reload for eight seats.
- `shortage` Select riders 01 to 03 and driver 01. Calculate, inspect the shortage, search for the minibus and recalculate. Require the van on the route.
- `oversized` Use drivers 01 and 02 with the same three riders. Verify one rider in one car and two in the other.
- `households` Use riders 01 to 05, 07 and 08 with drivers 01 and 03. Expect household fit failure despite seven seats. Choose a larger van and recalculate.
- `no-vans` With no fleet, verify the alternate link to the empty Vans list.

## Gotchas

A household larger than every selected car may split. A group that fits a car stays together. The shortage form has separate assignments.
