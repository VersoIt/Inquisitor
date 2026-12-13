# Archived Review Consistency

Optional `cmd/research-walk-forward-report -verify-review` checks a captured
walk-forward review before exporting any report bytes. Version
`holding-review-consistency-v8` verifies agreement with **recorded summaries,
metrics and captured trades**, not the correctness of their market-data
inputs or execution model.
It is a limited consistency check, not a trusted semantic importer or approval.

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -verify-review -report-path reports/checked-review-001.json
```

The ID/path are placeholders. The usual expected-hash pin can be supplied with
`-expected-sha256` using the hash retained from the original receipt. A matching
content hash alone cannot detect internally contradictory claims when someone
has replaced both the bytes and their hash; this additional check catches many
such contradictions, but does not authenticate the evidence's origin.

## Checked Relationships

- Archive hash/identity, source run, frozen settings fingerprint, derived plan,
  ordered complete windows and predeclared candidate grid must agree.
- Sample boundaries, coverage counts/percentage, skipped-count bounds, basic
  summary accounting/statistic bounds and summary-to-metrics projection agree.
- Nested regime/outlier accounting is checked by existing domain validators.
  Train selection is rebuilt from the stored train trade counts and net PnL.
- Captured test rows reproduce their versioned ledger hash, trade/outcome counts,
  exact net PnL, fees, gross winning/losing net outcomes and final equity.
  Executed-price gross PnL and entry/exit fee sums reconcile through domain rules.
- Test entries are candle-aligned, ordered and non-overlapping, inside their test
  window; exits match the selected holding horizon and may equal the test cutoff.
  Both fill quantities equal the frozen quantity. Entry regimes must be known;
  regime attribution and remove-best diagnostics are rebuilt from those rows.
- With the frozen [fixed summary algorithm](research-fixed-summary-statistics.md),
  every test-summary field, including expectancy, profit factor, win rate and
  realized-equity drawdown, is recomputed from captured test rows.
- With the frozen [train-ledger capture contract](research-holding-train-ledgers.md),
  every train candidate's rows, money/statistics and attribution are checked
  before rebuilding selection and train sensitivity, including unselected/empty
  candidates and windows with no winner.
- With the frozen [execution model](research-holding-modeled-execution.md), all
  captured train/test fills and returns are rebuilt from their captured reference
  prices and frozen costs, with the holding generator's TAKER/TAKER convention.
- With the frozen [execution-candle archive](research-holding-candle-archive.md),
  the complete source candle series and its digest are validated, and every
  captured train/test reference price is checked against its entry open/exit close.
- Present [closed-trade activity](research-trade-activity.md) is reconstructed
  from captured train/test rows, including holding/exposure time, realized drawdown
  duration, extrema and losing sequence. Missing legacy observations are not added.
- With the frozen [test benchmark](research-holding-benchmark.md), both strategy
  and passive paths, all close drawdowns and cost totals are recomputed. Skipped
  tests and archives without the frozen version cannot claim comparisons.
- Applied policies are derived from frozen settings. Test gate checks, reasons
  and eligibility are recomputed from captured metrics; no claimed pass is trusted.
- Skipped/checked/failed counters, aggregate test PnL and the legacy test-only
  boolean reconcile. A skipped train selection cannot have a test result.
- Train sensitivity and the scoped `Validation` object are independently rebuilt
  using the same versioned rules and compared to their archived counterparts.

The success receipt binds the diagnostic ID, original report SHA256/settings
identity, window/test-trade counts and original review status to this check's
version. It declares `scope=recorded_summaries_metrics_and_captured_ledgers` and records
`summary_version` plus `test_summaries` to distinguish full test-summary checks
from legacy limited verification. `train_ledger_version`, `train_trades` and
`train_summaries` distinguish checked train candidates from missing legacy rows.
`execution_version` and `execution_trades` identify modeled execution checks,
not authenticated historical fills or prices.
`candle_archive_version`, `candle_archive_sha256`, `source_candles` and
`candle_reference_trades` identify captured price inputs and their checked use.
`activity_samples` counts present activity objects actually reconstructed from
captured rows, not legacy train aggregates without rows or missing activity.
`benchmark_version` and `benchmark_windows` identify the comparison model and
the number of selected test windows actually reconstructed.
`CHECKS_FAILED` and
`INCONCLUSIVE` reviews can be internally consistent; successful verification
does not convert them into a passing strategy. Verification creates no new journal
row, timestamp, status, trading permission or modified report payload.

## What Remains Unverified

Legacy reports without the train-capture contract have no train trade rows.
Their train fingerprints are shape-checked only, not reconstructed.
`-require-train-ledgers` rejects that limited scope instead of inventing evidence.
Even with captured rows, verification cannot prove they came from the claimed
market dataset. In legacy reports without the
frozen algorithm, division-based summary statistics remain captured inputs after
bounds/projection checks, not independently reconstructed statistics. The old
producer's unversioned division precision is not invented or globally changed.
`-require-test-statistics` together with `-verify-review` rejects such legacy
reports before export; it does not upgrade them. Without a frozen execution model,
fill notional/return fields, fee rates, spread and slippage remain hash-bound only.
With that model they reconcile against captured reference prices and settings,
not independently authenticated market observations. `-require-modeled-execution`
rejects missing execution evidence before export. A consistently fabricated report,
reference-input ledger and matching modeled outcomes can still pass. New candle
archives let references reconcile with a persisted candle series; they do not
authenticate its provider or independently replay features. `-require-source-candles`
rejects missing legacy price inputs before export.

Market observations, feature causality, source archives, historical fillability,
actual exchange fee schedules, code/config
provenance, global portfolio performance and operational safety are not replayed
or certified. Neither this result nor a journal hash may authorize PAPER/LIVE.
Full semantic validation and approval integration remain separate unfinished work.

## Failure And Resource Behavior

Missing archived `Validation`, mismatches, unsupported fields, malformed JSON or
cancellation return no partial consistency result. In verification mode those
failures occur before file publication or stdout JSON. Ordinary export remains
available for legacy reports, without inventing/backfilling a review. The stored
bytes are never repaired, rewritten or upgraded by this check.

The opt-in decoder rejects duplicate keys (including ordinary case aliases),
unknown typed fields, excessive nesting/arrays/scalars and unsafe decimal scales
before arithmetic. Verification v8 caps depth at 32, scalar strings at 4096 bytes,
numeric tokens at 1024, object fields at 256, windows at 100, train candidates at
16, checks at 128, regime groups at 32 and combined captured train/test trades at 100000.
Source candles have a separate global 100000-row cap.
Other arrays are bounded at 100000. Decimal values must have scale within +/-128
and coefficient size at most 2048 bits; metric text is bounded fixed-point input.
These are stricter than plain archive export and may reject unusual otherwise
exportable artifacts. Payload scanning/copying still consumes memory; the archive's
128 MiB byte cap is not a total-memory or hard I/O-time guarantee.

The command still needs only journal SELECT access. PostgreSQL tests use a
read-only role without source-table privileges and verify unchanged source/status
journals. A later stdout/receipt error does not delete a published file or archive;
existing output-recovery rules still apply. New migrations are not required.
The frozen rejected experiment and historical audit remain unchanged.
