# Ride Home Router

Self-hosted event pickup and dropoff planning. Go server, browser UI, Postgres, Clerk authentication. Shared rosters, settings and history; no offline client.

## Screenshots

The local demo uses fictional riders, drivers and addresses, with simulated travel times.

![Desktop ride planner showing nine riders and nine seats across three drivers](docs/screenshots/ride-planner.png)

<details>
<summary>Mobile planning and routes in light and dark mode</summary>

<p>
  <a href="docs/screenshots/mobile-planner.png"><img src="docs/screenshots/mobile-planner.png" width="32%" alt="Mobile ride planner with all nine seats filled"></a>
  <a href="docs/screenshots/mobile-routes.png"><img src="docs/screenshots/mobile-routes.png" width="32%" alt="Dropoff route with arrival times and separate copy buttons for drivers and parents"></a>
  <a href="docs/screenshots/mobile-routes-dark.png"><img src="docs/screenshots/mobile-routes-dark.png" width="32%" alt="Dark mode showing the second driver's route expanded with two riders"></a>
</p>

</details>

## Run locally

```sh
make dev
```

Open the printed login URL to use the seeded app. See the [local development runbook](docs/runbooks/local-development.md) for prerequisites, identities, and lifecycle commands.

### Use real providers locally

1. Configure a development Clerk instance; export the four `CLERK_*` values and `ADMIN_EMAILS` below.
2. Generate a key once with `openssl rand -base64 32`; export it as `CREDENTIAL_ENCRYPTION_KEY`. Keep it in a secret manager and reuse it across restarts.
3. Run:

```sh
make postgres-up
make serve
```

Open <http://127.0.0.1:8080>, sign in as an admin, and add the Google Maps key in Settings.

`make serve` migrates before starting. The local Postgres container listens on port 5434 by default and holds the development and test databases. `make postgres-down` removes the container. A subsequent `make postgres-up` creates fresh databases.

## Configuration

For `make serve` and deployments, the first six values are required. Missing or malformed authentication/encryption configuration prevents startup. `make dev` supplies its own local configuration.

| Value | Purpose |
| --- | --- |
| `CLERK_SECRET_KEY` | Clerk Backend API secret. |
| `CLERK_PUBLISHABLE_KEY` | Publishable key from the same instance. |
| `CLERK_JWT_KEY` | That instance's RSA PEM public key; multiline or literal `\n`. |
| `CLERK_AUTHORIZED_PARTIES` | Comma-separated exact browser origins; no trailing slash. Local example: `http://127.0.0.1:8080`. HTTP requires loopback. |
| `ADMIN_EMAILS` | Comma-separated verified admin emails. No empty entries or trailing commas. |
| `CREDENTIAL_ENCRYPTION_KEY` | Base64-encoded 32-byte key, identical on every replica and stored outside Postgres. |
| `CREDENTIAL_ENCRYPTION_PREVIOUS_KEY` | Optional. The key being retired, set only during a rotation. |
| `DATA_ENCRYPTION_KEY` | Optional for now. Base64-encoded 32-byte key, different from `CREDENTIAL_ENCRYPTION_KEY`, identical on every replica. See [roster data encryption](#roster-data-encryption). |
| `DATA_ENCRYPTION_PREVIOUS_KEY` | Optional. The data key being retired, set only during a rotation. |
| `DATABASE_URL` | Postgres URL; Make supplies local defaults. |
| `PORT` | Default loopback port: `8080`. |
| `--addr` | Override listen address. |
| `--allowed-hosts` | Accepted hosts; required for non-loopback listeners. Omit schemes, ports and paths. |
| `ALLOWED_HOSTS` | Docker value for `--allowed-hosts`. |
| `GOOGLE_USAGE_SEED` | Existing monthly usage, e.g. `routes=2026-09:7000,geocoding=2026-09:120`. Other months are ignored. |
| `ROUTING_ENGINE` | Only `estimate` or unset is accepted. |
| `TRUST_CF_ACCESS_HEADER` | Default off. Enable only behind trusted Cloudflare Access for feedback attribution. |

With the header trusted, admins set a **Reviewer email** in Settings. That reviewer's saved route edits are recorded for offline analysis, and while **Collect reviewer notes** is on they also get a **Give feedback** button next to Save event to explain their edits; the note is stored with the same record.

## Access and credentials

Enable Clerk public signup, Google sign-in and bot protection; configure production Google OAuth credentials. Signup at `/sign-in` creates an identity, not app access. Admins approve exact verified emails in Settings. Email matching ignores case/whitespace, but preserves dots and `+` aliases. All admitted users share data and settings; access and Google-key management require an admin. Change `ADMIN_EMAILS` and restart every replica to change admins.

The server verifies token signature, times, issuer and origin, then Clerk session/user status. Clerk identity checks cache for up to 30 seconds; database approvals are checked on every request. Removal blocks subsequent requests unless another verified email grants access. In-flight requests can finish. Clerk/database lookup failures deny access; Clerk outages return 503 once cached identity checks expire. Historical `verified_admin_emails` never grant access.

Only GET/HEAD requests to `/sign-in`, `/auth/config`, `/static/*`, `/healthz`, `/api/v1/health` and `/api/v1/ready` are public. Protected responses use `no-store`. Cookie writes require a configured matching Origin; API clients can use `Authorization: Bearer <Clerk session token>`. Host checks also apply.

To change Clerk instances, preserve Postgres and approved/admin emails, stop old replicas, switch all three Clerk keys together, and verify authorized origins. Users sign in again; access follows verified email, not Clerk IDs. Rotate signing keys consistently across replicas.

The Google key must allow Routes API and Geocoding API. Only admins can save, replace or delete it. Postgres stores it encrypted with AES-256-GCM; the UI never returns it. `GOOGLE_MAPS_API_KEY` is ignored. Replicas read changes without restart. Deleting the key prevents new provider lookups; planning can continue without timings while all selected coordinates are fresh.

To rotate the encryption key:

1. Generate a new key. Set it as `CREDENTIAL_ENCRYPTION_KEY` and move the old one to `CREDENTIAL_ENCRYPTION_PREVIOUS_KEY` on every replica. Do not change the Google key until every old replica has stopped; replicas without the new key cannot read a credential saved under it.
2. Replace the Google key in settings and confirm the save succeeds.
3. Remove `CREDENTIAL_ENCRYPTION_PREVIOUS_KEY` and redeploy. Confirm address suggestions still work; while both keys are loaded a search proves nothing, because the old ciphertext still opens.

Back up the encryption key separately. Losing it requires restoring it or setting a new key on every replica and re-entering the Google credential. Before migrating an old plaintext credential table, explicitly remove its key through the old app and stop old replicas; migration refuses populated credentials. Rollback also requires deleting the credential first and stopping writes.

### Roster data encryption

With `DATA_ENCRYPTION_KEY` set, every write that changes a participant's or driver's home location (create, edit, import, coordinate refresh) also stores the address, address label and coordinates sealed with AES-256-GCM in `private_enc`. The plaintext columns are still written and still read, so this stage alone does not protect the data; it prepares the cutover that stops writing plaintext.

To enable it: generate a key with `openssl rand -base64 32`, back it up outside Railway, set it on every replica and deploy. Once only replicas with the key are running, seal the existing rows:

```sh
DATABASE_URL=... DATA_ENCRYPTION_KEY=... migrate encrypt-roster
```

The command is safe to rerun and safe to run while the app is in use. It also re-seals rows edited by a replica that had no key. To rotate the data key, set the new key, move the old one to `DATA_ENCRYPTION_PREVIOUS_KEY`, deploy, rerun the command with both set, then remove the previous key. `make dev` uses its local credential key as the data key.

## Use

Add a place and add or import riders and drivers. Assign vans, choose a mode and time, calculate and adjust routes, then copy handoffs and save the event. Pickup ends at the activity. Dropoff starts there. Follow numbered Maps legs in order.

## How it runs

The default planner estimates routes locally and respects vehicle capacity. Google measures occupied cars afterward, including a direct driver baseline for detour. Long routes split into requests with at most ten intermediate waypoints. Edits measure changed cars, and reopened live sessions offer per-car timings. When only the measurement fails, the itinerary remains available without timings. See the [architecture map](docs/architecture.md) for the planning and import flows.

Admins can open **Settings → Activity** to see when routes were calculated, grouped by Eastern date. Each successful calculation records one timestamp, even if the plan is never saved. A failed activity write logs a warning and leaves the plan usable. Activity starts with the migration and has no automatic expiry.

Saved events retain handoff text after roster edits. History shows the saved itineraries without requesting new timings. See [event save and History](internal/handlers/events.go).

Postgres reserves Compute Routes and Geocoding attempts before dispatch, with a default ceiling of 8,000 units per SKU per Pacific-calendar month. Seed prior usage when deploying mid-month. This ledger does not cover other applications.

### Google Maps retention

The shared roster reuses geocodes for 27 days from lookup. [Planning](internal/handlers/route_calculation.go) refreshes missing or expired points within a five-second budget. If a lookup or write fails, retry planning. Successful refreshes survive the retry. Editing a name or opening a session never renews the original lookup.

Google distances, durations and calculated stop times stay in the live view. Shared handoffs use the entered time and street addresses. Address review confirms the entered text. See the [routing decision](docs/adr/0006-routing-cost-and-google-terms.md).

Postgres persists route sessions and imports across restarts and replicas. Route sessions expire after eight idle hours and imports after 30 idle minutes. Both have a hard limit of 24 hours from creation. Limits are 256 active route sessions and four active imports. At capacity, a new route session can evict the earliest-expiring unlocked active session. See [workflow capacity and expiry](internal/postgres/workflows.go).

CSV/XLSX imports geocode on the server. Parsed workflow payloads are capped at 24 MiB; valid rows can be saved despite invalid rows. Workers continue without a browser, recover after restart and allow up to nine Google attempts per unique address, with shared cooldowns. Exhausted addresses require a new import or reapplied mapping.

Deleted people/places are purged after 30 days by a daily sweep; event snapshots survive. No app analytics or tracking.

## Deploy

The [Dockerfile](Dockerfile) packages server and `migrate` binaries for amd64/arm64 and runs as non-root. Configure the required values, shared `DATABASE_URL` and `ALLOWED_HOSTS`. Keep Postgres private and backed up.

Run exactly `migrate` as the pre-deploy command; failure must block deployment. Direct server startup does not migrate. `/healthz` aliases `/api/v1/ready` and requires the exact embedded migration version; `/api/v1/health` checks database connectivity. Old images become unready after newer schema migrations. Keep image/schema versions compatible during deployment and rollback.

[railway.toml](railway.toml) configures Docker, migrations, `/healthz` and 30-second draining. Railway supplies `PORT`; include the public hostname and `healthcheck.railway.app` in `ALLOWED_HOSTS`. Keep the default start command; no app volume.

### Retention rollout and recovery

Stop old replicas before [migration 20261214030000](migrations/20261214030000_map_retention.up.sql). It discards in-progress routes and imports, drops the legacy matrix cache and formatted address columns, clears encrypted shadow copies, and removes historical metrics, stop ETAs and navigation links. Saved itineraries and entered addresses survive. A downgrade cannot recover purged values. Re-run `migrate encrypt-roster` when using roster encryption. Expiry clears the affected shadow copy until the next seal.

The server runs `SELECT purge_expired_map_data();` at startup and every five minutes, including archived roster rows and expired workflows. Monitor cleanup errors. Schedule the same SQL independently while the app is offline and run it before reopening a restored database. Review backup, WAL, replica, export and log retention separately. A backup of a 27-day-old point has very little time left. Exclude or scrub restricted values in retained copies. Legacy confirmed or autocompleted text in ordinary address fields has no reliable provenance and needs operator review.

## Migrations

```sh
make migrate
make migrate-version
make migrate-create name=add_route_notes
make migrate-down CONFIRM=yes
```

Generated down files remain disabled until implemented. Migration commands need no Clerk configuration. The runner serializes migrations and refuses dirty state or missing, disabled, or comment-only rollbacks. `make migrate-down` is restricted to the local database. The direct `migrate down --confirm` command targets `DATABASE_URL`. Use a verified backup and a compatible application rollback.

For dirty state, inspect `schema_migrations`, the failed SQL and actual schema. Failed up/down operations may record their target before SQL completes. Repair the version to match the proven schema. If uncertain, restore a verified backup. See the [migration decision](docs/adr/0002-explicit-database-migrations.md) for the rules on applied SQL and rollback.

## Verify

Follow the [local gate in AGENTS.md](AGENTS.md#verification-before-merging). Checks also need Python 3, Node 24, `jq`, and network access for the Go vulnerability database. The [Makefile](Makefile) runs the pinned Go linter. Fix reachable vulnerabilities by upgrading. List an ID in [.govulncheck-ignore](.govulncheck-ignore) only with a written reason.

## License and disclaimer

[MIT](LICENSE). Provided as is, without warranty. Verify drivers, addresses and routes. You are responsible for safety, authentication, personal data, database security, backups and third-party usage.
