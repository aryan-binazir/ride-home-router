# Google Maps key

Replace or remove the shared provider credential.

## Sub-features

- `keys` Key storage, removal and recovery.
- `identity` Member restrictions.

## How to get to it (user POV)

Admin opens Settings → Preferences. Members cannot read the key panel.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `keys` Reject the masked placeholder. Replace with a synthetic value. Cancel deletion, then confirm and check Not configured. Calculate with fresh coordinates. Restore the synthetic value with Save key and reload for the masked status.
- `identity` Request the key panel as a member and require 403.

## Gotchas

Only use synthetic values. A masked status proves configuration, not validity at Google. Do not capture field values or request bodies.
