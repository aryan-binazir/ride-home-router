# Sign in and switch accounts

Use the automatic member login or choose a synthetic identity.

## Sub-features

- `automatic-login` Anonymous redirects and automatic member login.
- `identity` Account switching, both sign-out controls and permissions.
- `denied` Denied page and API access.

## How to get to it (user POV)

The private link opens Planner. Switch identity opens the chooser. Sign out is in desktop navigation and phone Settings. Anonymous visits to protected pages go to sign-in.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `automatic-login` Clear the browser cookies and open /. Follow the printed link without the chooser. Expect Planner and member Settings.
- `identity` Switch identity, sign out from each layout and choose the same role again. Check member 403s for approvals, admins, keys and activity.
- `denied` Choose Denied user. Open every primary page and request the participant list. Expect the denied sign-in destination, no planner and HTTP 403 for the list.

## Gotchas

The dev proxy replaces the Clerk sign-in screen with a local refusal or chooser. Production sign-in, retry and renewal are outside this proof. Sign out opens the chooser. It does not prove session revocation.
