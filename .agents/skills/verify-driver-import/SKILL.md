---
name: verify-driver-import
description: Check driver roster membership and vehicle capacity after a durable import. Use when changing final page selection, import row decoding or eligibility, driver batch upserts, duplicate identity, or capacity defaults.
---

# Driver import capacity

Only eligible, finally selected rows may add a driver or set their capacity. An unchecked duplicate that replaces a one-seat capacity with 50 can make the planner assign riders who will not fit.

## Run from the repository root

Use a local synthetic Postgres database in TEST_DATABASE_URL. The fixture migrates and drops a private schema. Reference tools are Go 1.27.5 from go.mod and Postgres 18.

```sh
: "${TEST_DATABASE_URL:?set a local test database URL first}" && go test -count=1 -v ./internal/importer -run '^TestDriverImportCapacityBound$'
```

Require PASS and "checked 3456 driver reviews". A skip or no matching test gives no evidence. The standard database race suite picks this up automatically.

## Scope

`internal/importer/driver_capacity_bound_test.go` exhaustively enumerates the finite input space against real Go and SQL. The queue model stops before roster membership. Single-driver capacity examples miss interactions between final deltas, identity collisions and batch order.

- Row zero is Alex at 1 Main. Row one is the same normalized identity in different case and spacing, Alex at 2 Main, or Sam at 1 Main. Seed any subset of those two identities with capacities 2 and 3. For the duplicate layout the second seed is Alex at 2 Main.
- Cross those three layouts and four seeds with four valid masks, four stored selection masks, nine patches (omit, clear or set independently), and two file-wide capacity mappings. Invalid rows have errors and no coordinates. Valid rows have coordinates and no errors.
- A patch overrides the stored choice only where supplied. In source order, count each approved valid occurrence as an insert or update. Mapped capacities are 1 then 50, so the last approved occurrence wins. Unmapped inserts default to 4 and updates preserve capacity. Compare counts, roster cardinality and the entire normalized identity-to-capacity map after commit.

Starts at synthetic completed preview rows. Assumes contiguous indices, unique active seed identities, one live workflow and no concurrent writers. Excludes parsing, HTTP, worker transitions, full-selection commits, rollback, soft deletes, other fields, arbitrary strings, larger batches and planner behavior.

## Review changes

Sync commit `ff3ea36f8eb18adbe303b8a5082a303656af425e`. Inspect changes since then and follow moved functions or new writers.

```sh
git diff ff3ea36f8eb18adbe303b8a5082a303656af425e -- internal/importer internal/postgres internal/models migrations
```

- `internal/importer/selection_patch.go` CommitRowsPatch and applySelectionPatch, `persistent.go` commitPersistent and decodeImportRows, and `internal/postgres/import_jobs.go` importRows determine final choices in index order.
- `internal/importer/store.go` createBatch and vehicleCapacityForUpsert filter and project rows. Check fixture assumptions against validateCapacity in validate.go and the worker in persistent.go.
- `internal/postgres/workflows.go` Transact and `workflow_writes.go` UpsertDrivers carry the transaction. `roster_writes.go` rosterKeys and upsertBatchTx resolve identities using models.RosterKey and remember inserts. `drivers.go` writes and List implement capacity storage and readback.

On mismatch, bit zero is the first row. Apply the printed patch to stored bits, intersect with valid bits and replay against seed capacities. Check whether the preview is reachable and inspect stored rows before attributing a product defect. Preserve a reachable counterexample. Correct impossible fixtures with evidence. For an intended contract change, review the oracle, case count and bounds together. Advance the sync commit only after confirming the mapping at that commit and rerunning the check.

For sensitivity, in a temporary Go compiler overlay of store.go let a mapped duplicate through createBatch even when unchecked, keeping the validity filters. Require a driver capacity mismatch, then drop the overlay and rerun clean. A build error does not count. Use /maintain-formal-verification-skill for accumulated drift.
