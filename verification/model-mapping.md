# Verification coverage and maintenance

Use this record when covered code changes. `verification/README.md` holds bounds and gate commands; `verification/code-mutations.json` names the executable guard controls.

## Code to model actions

| Model | Code | Action |
|---|---|---|
| Import queue | `ApplyMapping`, `geocodeGroups`, `workflowWrites.StageImport` | `Init` starts after rows, batched jobs and preview status commit together. The returned snapshot no longer reloads the session. |
| | `postgres/import_jobs.go:Claim` | `Claim`, reserving the worker round before provider work |
| | `RowsByIndices`, `importer/persistent.go:processJob` | `ReadRows`, `ProviderReturns`, `ProviderCrashes`, `Crash` |
| | `importJobRepository.Finish` | `Finish`, writing all result rows in one transaction. Success returns the worker directly to idle for immediate polling |
| | `importJobRepository.Release` | `Release`, on unsuccessful returns only, fenced by the claim token |
| | `claimed_until`, provider timeout/backoff | `LeaseExpires`; safety allows expiry in every phase |
| | `SelectRowsContext`, `SelectImportRows`, `PatchImportSelections` | `Select`, under the workflow lock |
| | `Store.commitPersistent` | `Commit`, rejecting pending rows under the same lock |
| | cancellation, deletion, idle or hard expiry | `Abandon`; the model keeps closed job data as an overapproximation, not a physical cascade |
| Route save | `routesession/persistent.go:update`, `workflowRepository.Load` | `EditLoads`, with computation outside the transaction |
| | `routesession/persistent.go:update`, `workflowRepository.CompareAndSwap` | `EditWrites`, gated on successful mutation, current revision, and a live session |
| | `Store.CommitEvent`, `commitEventSession`, `persistEvent`, `workflowWrites.CreateEvent`, `postgres/events.go:createEventTx` | `Save`, with event creation and consumption sharing the transaction |
| | transaction failure after callback | `SaveCommitFails`; the split-transaction control leaks an unconsumed Event |
| | event deletion and workflow disposal | `DeleteEvent`, `Discard` |
| Capacity | `workflowRepository.Create` advisory lock | `Begin`, scoped to schema and kind |
| | count and eviction SQL statements | `Count`, `Decide`; the advisory lock remains held |
| | insertion and transaction commit/abort | `Finish`; deletion stays private until commit |
| | deletion moved outside transaction | `DeleteOutsideTransaction`, negative control only |
| | consumption or expiry freeing an import slot | `Reuse` |

The capacity model's rows 7 and 8 are older inactive routes. `GuardEvictionSkipsInactive` controls whether they can be selected. The real replay fills the actual route limit with older expired/consumed rows present, then checks that replacement evicts the oldest live row and keeps the live count at 256. Background workflow cleanup is outside this guarantee.

## Expiry and batching

Migration `20261214030000_map_retention.up.sql` removes old workflows and sets a 24-hour deadline for new ones. `Load` and `Transact` cap renewals at that deadline (imports 30 minutes idle, routes 8 hours). `Abandon` and `Discard` abstract either expiry. `PurgeExpiredMapData` calls `purge_expired_map_data()`, which deletes expired workflows and cascades to staged rows and jobs. `RowsByIndices` can still succeed between expiry and purge. `Finish` must reject that session. The model allows either read result after abandonment and ignores claim housekeeping on closed jobs. It does not track purge timing or promise completion before expiry.

The SQL controls in `code-mutations.json` check both renewal caps, job-to-row grouping and stop-to-route IDs in the batched inserts. The queue starts with fixed row groups. The save model checks edit order and transaction sharing. It abstracts stop contents and the measurements stripped by `encodeState`. `SetReviewerNote` in `routesession/changes.go` uses the same CAS but note contents are outside the model.

## Outcome checks and guard pins

`CompletedJobsResolved`, `SessionMatchesAckedEdits`, `EventRequiresConsumedSession` and `CommittedCapacity` observe stored outcomes against independent expectations. Queue `FinishHasAuthority` and `NoWriteAfterClose` are guard-presence pins: they record whether a write had the specified token, lease and workflow authority. Do not count them as independent proof that removing each guard corrupts user-visible results. Real token, lease and expired-workflow replays bind these pins to SQL behavior.

Several guards back each other up:

- Finish's `NOT done` is redundant for at-most-once results while Claim rejects done jobs and Finish clears the token. The model's `done-jobs-reopen` control removes that group.
- A stale Finish's lease check can be redundant for final-result safety because token replacement fences it. The explicit expired-lease replay still requires it to reject an expired claim before another worker reclaims it.
- Event uniqueness is redundant while consumption rejects a second save. Conversely, uniqueness alone allows saving again after the first Event is deleted. Clearing the payload also protects the real handler because snapshot validation rejects missing routes; a permissive `CommitEvent` callback does not have that backstop.
- Release's token check affects progress: a stale release can repeatedly clear the current holder's claim.

## Adding or changing a control

1. Write the model action from the actual operation or transaction boundary. State any omitted failure behavior or scheduling assumption.
2. Set each product `Guard*` to `TRUE` in every positive config. Copy a relevant config into `mutations/`, disable the guard or guard group, and declare exactly one expected check:

   ```tla
   \* expect: invariant CommittedCapacity
   INVARIANT CommittedCapacity
   ```

   Temporal controls use `\* expect: property Name` and only `PROPERTY Name`, with no invariants or additional properties. Assumption-boundary controls retain product guards and name the changed assumption.
3. Show the broken model fails on that check. Add a real-code replay and compiler-overlay mutation when the guard has observable behavior. Removing a redundant guard alone need not break the user-visible outcome.
4. Review properties, guards, bounds and code mapping, then refresh `checks.json`. It locks both specs and configs. Filtered runs work during development; full gates require a clean commit.
5. Run the complete gate on the committed head. Move the sync commit only after verifying fidelity at that code revision.

The move rollback control writes the decoded state even when the batch returns an error. The bounded move test compares persisted snapshots before and after a rejected batch to catch this write. The move replay uses the persistent store with a test workflow repository. PostgreSQL replays cover actual conflicts and rollback.

`BalancedRouter.CalculateRoutes` delegates to the seed, household, order, score and driver-swap phases in `internal/routing/balanced_*.go` and `assignment_search.go`. The rider mutation targets `buildResult` after those phases. The seeded replay compares one and four Go processors. Neither checks global optimality.

`Access.identity` reads the session and user concurrently. Accepted identities expire 30 seconds after the user read, terminal denials 30 seconds after insertion. Virtual-clock controls check both anchors and `Protect` checks JWT expiry even on cache hits. The shared cooldown replay exercises two instances of `postgres/provider_throttle.go`.

The standalone plan-draft workflow was removed. Existing draft rows still expire through the shared workflow cleanup. The route, import, and capacity models cover the same live operations.
