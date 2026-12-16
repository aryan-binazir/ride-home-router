# Preferences

Set shared distance units and reviewer options.

## Sub-features

- `preferences` Shared units and reviewer preferences.
- `identity` Member permissions and sign-out.

## How to get to it (user POV)

Open Settings from navigation, the results menu or /settings. Preferences is the initial admin tab. Members see the shared controls.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `preferences` Toggle miles and save. Reload and require the opposite setting. As admin reject malformed reviewer email, save the synthetic reviewer with notes enabled and reload. As member verify reviewer fields are absent.
- `identity` Check admin-only resources reject members. Use Sign out on phone.

## Gotchas

Changes affect both roles. The next role reads the previous stored value. Reviewer configuration does not grant reviewer identity.
