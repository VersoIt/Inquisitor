# Multi-market holding screen

Use this mode to ask how **one** imported hypothesis behaves across **all** the
symbols declared in its persisted run. This is offline research on PostgreSQL
data. It neither contacts an exchange nor generates PAPER or LIVE orders.

## Run

For example, given an existing 720-hour run with a declared hourly interval
(`60`), a matching DRAFT hypothesis and populated market history:

```sh
go run ./cmd/research-walk-forward -config configs/config.example.yaml -run-id EXISTING_SOURCE_RUN -screen-interval 60 -workers 2 -train-bars 360 -test-bars 120 -holdings 1,2,4,8 -min-train-trades 30 -quantity 0.001 -timeout 15m -report-path screen.json
```

This example has three complete adjacent tests after the first training period.
Adjust lengths to the actual aligned source window; never trim a final partial
test silently. Provide history for feature warmup, regimes and complete closed
execution candles for each symbol. Use a new destination in a trusted directory.
The JSON also goes to stdout; the file receipt goes to stderr. Without
`-screen-interval`, the [single-market contract](research-holding-walk-forward.md)
still applies. Do not combine `-workers` with that mode or `-diagnostic-id`
with screening. A screen is not a full replay archive.

## Bounds and consistency

- The market list comes from the original run, not a post-hoc list of winners.
  An undeclared interval, mismatched hypothesis or missing execution candle
  fails the invocation. Incomplete regime coverage is diagnostic evidence:
  it blocks train eligibility or prevents a passing test.
- At most 256 symbols, 1-8 workers (default 1), one read connection per worker.
  A configured pool smaller than the requested group is rejected. Start with
  one worker and measure CPU, memory, disk and database load before increasing.
  The limits are safety bounds, not a throughput guarantee.
- The [walk-forward limits](research-holding-walk-forward.md) apply per symbol.
  Additionally, at most 2,000,000 planned bar evaluations across all markets:
  `symbols * windows * (train_bars * holding_count + test_bars)`. The example
  budgets 4,680 per symbol. This is not a bound on SQL rows or model latency.
- The first read-only REPEATABLE READ transaction exports its snapshot for
  the other workers to import before reading. Sessions must use the same
  PostgreSQL database and support snapshot export/import. No fallback to
  independent views. The export token is ephemeral and not part of the output.
- One worker processes one symbol at a time. It reuses up to 1,024 immutable
  rule input snapshots for identical observation requests within that job.
  Raw feature histories, candidate ledgers and candle archives are not
  accumulated across markets. All workers join before transactions close.
  A worker error cancels outstanding work; failed evaluation or transaction
  completion produces no report. A later stdout failure does not delete a
  [successfully published file](research-report-publication.md).

## Interpret the report

`multi-market-holding-screen-v1` lists markets alphabetically, never by test
profit. The settings digest binds the run, interval, version and evaluation
request, not worker count or wall-clock snapshot metadata. Each market reports
its execution candle hash, review and stability status, window counts, number
of evaluated test trades and sum of net test PnL. The window records include
train coverage gaps, selected horizon and, when selected, the test ledger hash,
net and buy-and-hold PnL, close-marked drawdown, incomplete features and gate
results. A skipped window has no test object. A disabled gate is not a pass.
`AppliedTestGates` records the actual per-window policy. No predeclared
[stability policy](research-holding-walk-forward.md) means no stability pass.

A fixed quantity of different assets does not imply equal capital or risk.
Windows start flat. Do not sum market results into a portfolio return. Looking
at many results increases selection bias: there is no multiple-testing
correction or automatic promotion. Any hypothesis chosen after looking at
these results needs evaluation on untouched data.
