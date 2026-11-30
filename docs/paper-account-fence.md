# Paper Account Fence

Migration `030_paper_account_fence.sql` moves validation-local account fencing
into PostgreSQL. It complements, rather than replaces, application authorization,
Kill Switch, market freshness and execution-cost checks. It does not place orders
or make a research candidate profitable/approved.

## Revision And Atomic Boundaries

`paper_validation_records.ledger_revision` is a positive, monotonic bigint. The
account reader loads it inside the same read-only REPEATABLE READ transaction as
validation, inventory, closes and equity. `AccountSnapshot.Revision` identifies
that account observation; it is not an exposure amount or a global wallet version.

Row triggers lock the validation using FOR NO KEY UPDATE before journal writes.
Successful inserts/changes/deletes in tickets, fills, positions, closes, equity
events and legacy simulation trades advance its revision in the same transaction.
Skipped inserts and unchanged updates do not. Rollback also rolls back revision.
Relevant validation metadata/status/balance changes advance it; a decrease fails.
Trigger functions bind their table resolution to their installation schema.

Freezing a new run acquires the same row lock, requires a RUNNING validation,
matching account revision, and flat inventory without legacy simulation records
or unfinished accounting. Thus a writer between observation and freeze invalidates
the attempted freeze instead of silently using an old account.

A validation becomes **managed** when it has a persisted `paper_signal_runs` row.
For those validations, every new ticket, including writes through older commands
or raw INSERT, must resolve to its own unfinished run and approved risk linkage.
Market scope and frozen account/risk-account linkage must agree; current revision
must equal the frozen revision. Ticket identity, quantities, protective prices,
leverage and audit fields must match an approved PAPER risk decision. Run/signal
identity has an indexed database projection without changing input JSON hashes.
The reviewed grant must remain unrevoked under a
row lock. Another admitted ticket or ledger change invalidates that proof.
New legacy/manual tickets without that run linkage and new offline simulation
trades are refused. Multiple prepared runs are possible, but two decisions using
the same account revision cannot both create tickets, even without advisory locks.

Managed entry fills require a completed `TICKET_RECORDED` receipt, matching ticket
identity/scope/quantity, RUNNING validation, unrevoked grant and revision exactly
one above the frozen account (the ticket insert itself). A changed account or
unfinished run cannot be filled by the separate execution command. The existing
entry guard still checks current policy, freshness, actual cost/stop budget and
Kill Switch; the database fence is not a substitute for those checks.

Position tracking, close recording and equity accounting remain available for
recovery/exits after revocation. They advance revision but do not require a fresh
entry account. Exact persisted retries preserve their original records/revision.
Signal-backed fill SQL takes the same validation lock level before insertion,
avoiding concurrent SHARE-to-write lock upgrades.

## Deployment And Historical Inputs

Pause writers, apply migrations through 031, and update all operator binaries
before resuming managed admission. No production database is migrated by tests.
Old code without revision sourcing fails closed when trying to freeze new runs.

Zero revision is omitted from account JSON solely to preserve pre-fencing input
checksums. Historical completed receipts remain readable. A pre-fencing unfinished
run cannot be automatically resumed into new exposure, and a legacy managed ticket
without revision proof cannot be newly filled. Keep it stopped for explicit
operator reconciliation; do not edit its snapshot/revision, remove audit rows,
or change IDs to bypass this refusal. Existing positions can still be closed.

An unfinished run may recover its own unique pending ticket only when inventory
and revision differ by exactly that single insertion. Additional ledger changes
deny automatic resume; completed receipts remain historical evidence, not permits.

## Verification And Limits

Database-backed tests cover concurrent stale approved decisions without advisory
locks; freeze versus legacy admission in both serial orders and concurrently;
revision mismatch, legacy bypass, scope mismatch, revocation and absent revisions;
rollback, no-op/idempotent writes, revision-decrease refusal and changed search_path;
unfinished/changed-account fills and concurrent identical fill retries. A managed
costed fill/open/close/equity lifecycle verifies revocation does not block exits,
exact retries do not duplicate accounting, and all five journal stages advance
revision once. Migration tests preserve a pre-030 completed receipt/hash.
The costed lifecycle now uses the normal fine lot step and the versioned
[entry cost reserve](paper-entry-cost-sizing.md), without a coarse-lot workaround.
Actual fill guards still reject any remaining cost/price budget violation.

Unmanaged validations retain legacy behavior. This fence is validation-local, not
a global/correlated portfolio reservation or a marked open-account calculation.
Migration 031 adds [immutable ticket cancellation](paper-ticket-cancellation.md)
under the same revision lock; only unfilled cancelled tickets release pending
inventory. It does not admit further positions against an open account,
establish exact research/code/config provenance, coordinate an
autonomous worker, or atomically fence every Kill Switch transition. Application
checks remain required. Privileged trigger disabling/TRUNCATE/manual coherent
audit rewriting is outside the application trust boundary and is not supported.
