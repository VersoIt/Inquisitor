# Paper Ticket Cancellation

Migration `031_paper_ticket_cancellations.sql` and `cmd/paper-cancel` provide one
explicit operator action: permanently cancel an existing **unfilled PAPER ticket**.
There are no exchange calls, automatic expiry, fill reversal or LIVE cancellations.

## Audit And Concurrency Contract

`TicketCancellationService` is a separate application use case over ticket and
cancellation repository ports. It does not depend on research authorization,
trading-enabled config or the Kill Switch: withdrawing entry permission must not
prevent cancellation. The requested validation must own the stored ticket.

The immutable event stores ticket/validation IDs, operator label, reason and the
first UTC microsecond cancellation time. It does not change or delete the ticket,
risk evaluation, signal, frozen input or historical receipt. There is no uncancel.
The operator label is audit metadata, **not authentication**. Database credentials,
access controls and host authorization remain the operator's responsibility.

Both cancellation and fill triggers lock the same validation row. A cancellation
cannot follow a fill, and a fill cannot follow a cancellation, including raw SQL
inserts. The fill guard also rejects foreign ticket ownership. Update/delete of
the cancellation event are rejected. Each actual cancellation advances the account
revision once; rejected, rolled-back and duplicate writes do not advance it.
Trigger functions resolve their installation schema, not a caller's search_path.

Same ticket, validation, operator and reason constitute an exact retry. The server
keeps the original timestamp. Changed intent conflicts; it cannot overwrite the
first record. Application recovery accepts a lost write acknowledgement only
after authoritative scoped read-back. Errors, timeouts and output failures can
follow a committed cancellation: inspect or retry the **same request**.

## Operator Commands

Pause writers, apply migrations through 031, then update all operator binaries.
With `DATABASE_DSN` set:

```powershell
go run ./cmd/paper-cancel -ticket-id STORED_TICKET -validation-id EXISTING_VALIDATION
go run ./cmd/paper-cancel -action cancel -ticket-id STORED_TICKET -validation-id EXISTING_VALIDATION -cancelled-by operator -reason "Withdraw stale decision" -execute=true
```

Default `show` is read-only and rejects mutation flags. `cancel` requires explicit
arming, a bounded trimmed operator label and reason. `-dsn-env CUSTOM_ENV` selects
another DSN variable; `-timeout` defaults to 10 seconds. No application trading
config, exchange keys, grant renewal or permission changes are required.
An absent cancellation in `show` means only "no recorded cancellation", not proof
that the ticket is unfilled, currently authorized or otherwise executable.

## Account And Recovery Effects

Pending selection excludes cancelled tickets **before** its scan limit. Historical
ticket queries include them by default. Flat-account reconciliation now requires:

```text
tickets = fills + cancelled tickets + pending tickets
```

Cancellation affects inventory/revision, not balance, PnL, fees or loss budgets.
The account reader rejects future cancellation timestamps, broken ownership and
cancelled/filled overlap. A RUNNING, otherwise reconciled account can become flat;
an inactive validation remains blocked and no research/Kill Switch gate is cleared.

A completed `TICKET_RECORDED` receipt remains historical evidence, not proof the
ticket is still active. An unfinished run whose ticket was cancelled cannot resume
automatically: its inventory/revision no longer match frozen evidence. Inspect and
reconcile it; do not rewrite its input or receipt. A **new, explicitly identified**
evaluation may use a freshly reconciled flat account only after all usual gates
pass. This is not permission to bypass uncertain writes by changing IDs.

Zero cancellation count is omitted from JSON to preserve older input checksums.
The migration does not rewrite existing inputs or receipts. Prepared runs with no
ticket do not yet have an explicit abandonment lifecycle. Global reservations,
marked open portfolios, autonomous scheduling and sustained paper acceptance remain
separate work. Privileged trigger disabling/TRUNCATE/coherent audit rewriting are
outside the application trust boundary.

## Verification

Table-driven domain, application, repository and CLI tests cover scope/chronology,
malformed reads/acks, exact and conflicting retries, lost acknowledgements, context
cancellation and output failure after commit. Disposable PostgreSQL tests cover
both serial fill/cancel orders and their concurrent race, concurrent same/changed
intent, rollback, immutable raw SQL, schema binding, future evidence, pending LIMIT,
account release, stopped/revoked validation and refused unfinished-run recovery.

Set `POSTGRES_TEST_DSN` only to a disposable database, then run:

```powershell
go test -count=1 ./cmd/paper-cancel ./cmd/paper-signal ./internal/app/paper ./internal/paper ./internal/storage/postgres
```
