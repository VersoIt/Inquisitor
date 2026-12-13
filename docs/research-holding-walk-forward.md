# Train-Only Holding Walk-Forward

`cmd/research-walk-forward` runs the first bounded rolling train/select/test path,
versioned `train-net-holding-walk-forward-v1`. It is separate from the existing
fixed chronological fold summary and does not reinterpret old fold flags as
evidence of train-only parameter selection.

This page describes the default single-market report. For the compact
multi-symbol mode see [holding screen](research-holding-screen.md).

## Selection Contract

The source is one persisted research run with one symbol and interval and a matching
DRAFT hypothesis, as required by the existing rule generator. A frozen
request declares train/test widths in bars, an ascending unique list of 2-16
holding horizons, minimum train trades, fixed quantity/equity, costs, feature
lookback/limits and test gates. Train/test bounds must align to the source interval.
There must be at least two complete test windows; a partial trailing window is
rejected rather than silently discarded. Train rolls forward by the test width,
with adjacent non-overlapping tests. Later train windows may include earlier test
history: this is rolling validation, not a permanent holdout.

For each window, every candidate is generated independently inside train. Eligible
candidates have at least the declared minimum trades and strictly positive net PnL
after modeled costs. The largest train net PnL wins; exact ties choose the smaller
holding horizon. Monetary comparisons are exact decimals. If no candidate qualifies,
the test is skipped, not searched for a better-looking alternative.

Only after selection is the winner generated independently on the next test window.
Unselected candidates are not tested there. A poor test does not trigger reselection.
Every replay starts flat with the same initial equity and fixed quantity. The sum
of test PnL is descriptive, not compounded portfolio or marked-equity performance.

## Bounded Source Reads

The new path always uses `closed-window-generation-v1`. Its execution-candle query
ends at that window's cutoff, with no holding-period extension into the next window.
Entries whose full planned holding horizon would cross the cutoff are skipped
before feature evaluation. An exit exactly at the cutoff is allowed; entries at
the cutoff belong to the next window. Crossing positions are not force-closed.

Regime observations must be unique, aligned, in the requested half-open window,
and belong to the exact market. Execution candles must be closed, contiguous,
complete and correctly scoped. Duplicate/missing/future/mixed-market inputs fail
before signal evaluation. Feature warmup may read earlier known history, but the
requested feature end/observation time remains the current entry decision time.
This bounds requested observations/outcomes; it does not certify external feature
or stored-regime provenance or execution latency.

The legacy generator remains unchanged unless bounded mode is explicitly selected.
Its ordinary fold purging and the new independent window generation are different
contracts. Source row slices are copied before sorting, not mutated in place.

The command now supplies every source and feature reader through one
[read-only repeatable-read snapshot](research-read-snapshot.md), pinned before the
source run is loaded. Direct application calls without that adapter do not assert
the same database consistency.

## Output And Safety

JSON stdout contains the source identity, frozen settings and their SHA256, window
bounds, all train summaries, selected horizons, test trades/metrics, per-ledger
SHA256 values, test checks, skipped/failed/unchecked counts and explicit limitations.
Command output also records optional server-confirmed `SourceSnapshot` metadata
after successful transaction completion; it is not a permanent dataset identifier.

Optional [diagnostic journaling](research-holding-journal.md) records those exact
report bytes in a separate append-only table only when `-diagnostic-id` is supplied.
It commits after the read snapshot, before optional file/stdout output, and never
updates research outcomes or permissions. Default evaluation remains read-only.

The separate [archived-report reader](research-holding-journal-read.md) recovers
committed bytes by ID without recalculation, with optional expected-hash pinning.
Ledger hashes stream versioned entry-regime trade rows; the settings hash is not
a hash of all source market data. Hashes are audit fingerprints, not signatures.

New reports also include [train-only holding-grid sensitivity](research-holding-stability.md):
neighbor counts/PnL, explicit grid distances, conservative retention ratios,
isolated positive peaks and adjacent-window selection changes. This reuses train
scores without additional reads or test searches. It is not a stability pass and
does not change `AllTestGatesPassed` or any trading permission.

A separate [predeclared holding-stability review](research-holding-review.md) now
combines train-only unit-neighbor/selection-change checks with per-test decisions.
It requires an explicit policy to pass and preserves the legacy test-only boolean.

The test policy disables only the outer OOS/walk-forward requirements because a
single test window cannot itself contain the outer validation process. Numeric,
R, regime and outlier requirements remain intact. Missing R observations still
fail configured R checks. Disabled policies produce unchecked windows, never an
aggregate pass. `AllTestGatesPassed` requires every planned test to pass; a missing
train selection or missing test coverage prevents it.

The application returns no partial report on read/cancellation failure, including
failure after earlier windows have completed. It never writes research results,
changes the source run, grants/revokes approval, starts paper validation or creates
orders. Both permission fields remain false even if all diagnostic test gates pass.
The command constructs no execution adapter or result recorder. Default output is
JSON stdout only. Optional [report publication](research-report-publication.md)
saves the same JSON to a new file after snapshot commit, without replacement,
and records its byte count/SHA256 on stderr. Saved artifacts cannot grant approval.

Example for an existing hourly source run covering 90 train days plus an exact
multiple of 30 test days, with at least two test windows:

```powershell
go run ./cmd/research-walk-forward -config configs/config.example.yaml -run-id EXISTING_SOURCE_RUN -train-bars 2160 -test-bars 720 -holdings 1,2,4,8 -min-train-trades 100 -timeout 2m
```

The ID is a placeholder, not a seeded or approved run. Apply migrations/provide
`DATABASE_DSN` and existing market/hypothesis/regime data first. Use a read-only DB
role for operational isolation. `-help` works without config/DB access. Default
timeout is two minutes, maximum thirty. Work is capped at 100,000 source bars,
100 windows, 16 candidates and 1,000,000 train-candidate-plus-test bar evaluations.

## Remaining Work

Command reads now share one consistent transaction, but the source dataset is not
archived for future replays. A later invocation can see newer committed data;
snapshot metadata cannot replace complete code/data/config provenance. No
trusted trained-validation verdict journal, strict report import/revalidation,
approval integration, broader strategy/stop grids and stability acceptance,
embargo, portfolio reservations or production-equivalent risk/exit replay is added.
Initial-stop-risk observations are still absent in the fixed-horizon engine.
Runtime websocket/book health flags are assumed, not reconstructed historical data.

The frozen rejected trend v1 experiment is neither rerun nor tuned. No historical
metrics or decisions are rewritten, and full phase-5 acceptance remains partial.
The historical 72/128 specification audit is not reclassified by this slice.
