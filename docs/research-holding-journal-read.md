# Reading Archived Holding Diagnostics

`cmd/research-walk-forward-report` recovers the original report by diagnostic ID,
without starting a new evaluation or accessing market/hypothesis/run repositories.
It is the recovery path after a committed journal write followed by a failed file
or stdout operation. Apply migration 032 and provide an existing diagnostic ID.

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -report-path reports/recovered-001.json
```

The ID is a placeholder, not a seeded report. The optional output directory must
already exist and be trusted. Without `-report-path`, only stdout JSON and a stderr
identity receipt are emitted. Existing files are never replaced. Configuration
uses the normal `DATABASE_DSN` expansion; the command does not apply migrations.
`-help` works without configuration/database access. Evaluation flags such as
`-run-id`, `-train-bars`, `-holdings` and `-quantity` are rejected.

## Integrity And Exact Bytes

The application depends on a read-only journal port, not the writer/evaluator.
It validates the requested ID before I/O, checks the returned ID, byte bounds,
supported envelope versions, explicit no-trading fields and exact-byte SHA256,
and returns an owned byte slice. Missing/corrupt/unsupported evidence fails before
any file publication or stdout report. There is no fallback to recalculation.

Add `-expected-sha256` with the 64-character lowercase hash from an independently
retained original receipt to pin the requested evidence. Invalid syntax, including
an explicitly empty flag, fails before configuration/database access. A valid but
different pin returns `ErrHoldingDiagnosticHashMismatch` with no exported report.
Without a pin, the stored hash is still checked against the bytes, but a database
owner able to replace both could evade that integrity check. Neither mode is an
authenticated signature or proof of trading edge.

Output is the original BYTEA payload, not JSON decoded into current application
models and re-encoded. Whitespace, line endings, Unicode bytes and trailing newline
are preserved. Optional file and successful stdout therefore retain the original
hash. The original source-run ID and first recorded timestamp are reported on
stderr as **loaded**, not newly recorded or freshly validated market evidence.
No new snapshot is claimed; changes to current source data do not alter the archive.

## Least Privilege And Failure Behavior

The runtime database role only needs CONNECT, schema USAGE and SELECT on
`research_holding_diagnostics`. It needs no source-table access, INSERT, UPDATE,
DELETE or approval permissions. The PostgreSQL integration test uses a dedicated
role with those grants and `default_transaction_read_only=on`, verifies source-table
access is denied, and runs the actual command. That integration test requires a
disposable test database with CREATEROLE privileges and removes its test role.

File publication reuses the [atomic no-replace publisher](research-report-publication.md).
Loading and optional publication happen before stdout. A later stdout/receipt
failure or cancellation never deletes a published file or changes the journal.
Receipts distinguish a validated load from successful file publication. A failed
or partial stdout stream must be discarded; recover again by ID to a new path.

Cancellation is checked before/after loading and between writes of at most 32 KiB.
Short writes, even without an accompanying error, are failures. The cooperative
timeout cannot interrupt an arbitrary already-blocked writer. The 128 MiB payload
bound does not bound total process memory; PostgreSQL scanning, validation and
the owned copy still use memory.

Envelope/hash checks are not a semantic importer: metrics, trades, sensitivity
and gate claims are not independently replayed here. This command cannot write a
research decision, grant PAPER/LIVE approval or place orders. Full provenance,
semantic revalidation, stability acceptance and admission integration remain open.
It does not complete phase 5 or the read-only HTTP API, reclassify the historical
72/128 audit, or change the frozen rejected trend result.

Optional [archived review consistency](research-holding-review-consistency.md)
with `-verify-review` now rebuilds selection, gates and `Validation` from captured
summaries/metrics before export. It also reconciles captured test rows,
their hashes, exact money/counts, chronology and regime/outlier claims. It
rebuilds complete test summaries with a [frozen calculation version](research-fixed-summary-statistics.md);
`-require-test-statistics` requires that version instead of accepting legacy
unrecomputed statistics. Version v4 also verifies
[captured train ledgers](research-holding-train-ledgers.md) for all candidates;
`-require-train-ledgers` rejects missing legacy capture before output. Version v5
also supports [modeled execution checks](research-holding-modeled-execution.md)
with `-require-modeled-execution`, rebuilding fills over captured references and
frozen settings rather than attesting real exchange executions. Version v6 also
supports [archived source-candle checks](research-holding-candle-archive.md) with
`-require-source-candles`, without access to the current source tables. It does
not replay market data or reconstruct absent legacy rows, and must not be confused
with full semantic validation or trading approval.
