# Reviewer notes

Explain changes before saving an edited plan.

## Sub-features

- `preferences` Configure reviewer.
- `save` Ordinary session restrictions.
- `reviewer` Submit and store a reviewer note.

## How to get to it (user POV)

Admin configures Reviewer email and Collect reviewer notes in Settings. A trusted matching reviewer sees Give feedback after editing.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `preferences` Set admin@example.test and enable notes. Reload to verify both.
- `save` Ordinary member and admin sessions must have no feedback button. Check 403 for the live session.
- `reviewer` As a trusted matching reviewer, swap drivers, choose Not now, reopen, submit a note, reopen to read it, then save the event. Require exactly one matching feedback row.

## Gotchas

Blocked on make dev. The runner does not enable trusted Cloudflare Access identity. Admin status alone cannot satisfy the reviewer check. Never manufacture a trusted header or enable production access.
