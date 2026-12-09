# Fixed Summary Statistics

New `cmd/research-walk-forward` invocations freeze
`Settings.SummaryVersion = "fixed-32-half-away-summary-v1"` before calculating
the settings fingerprint. Train and selected-test summaries use that algorithm.
The selection rule is unchanged: selection still uses exact train net PnL, not
rounded expectancy or test outcomes. This summary version alone does not change
cost/fill generation. New CLI reports now also freeze a separate
[execution model](research-holding-modeled-execution.md).

## Calculation Contract

`backtest.SummarizeRoundTripsFixed` shares the legacy summary's exact monetary
accumulation and outcome classification, but explicitly uses `DivRound(..., 32)`:

- Expectancy is net PnL divided by trade count, or zero for an empty sample.
- Win rate is winning trades divided by trade count, or zero when empty.
- Profit factor is winning net outcomes divided by absolute losing net outcomes.
  Without losses it is undefined, represented by false plus numeric zero.
- Maximum drawdown is the largest decline from a running realized-equity peak,
  checked after each supplied completed trade. It is not intratrade/mark-to-market
  drawdown. It may exceed one if realized equity becomes negative.
- Each quotient is rounded to 32 decimal places, nearest with ties away from
  zero. Monetary sums are not rounded; tiny nonzero PnL may have zero rounded
  expectancy. Peak/equity are exact and drawdown starts from initial equity.

The function never reads/writes `decimal.DivisionPrecision`. It bounds input
trade count at 100000, arithmetic operands at scale +/-128 and 2048 coefficient
bits before validation/arithmetic, and checks cancellation throughout. Failure
returns no partial summary. It validates existing round-trip accounting; it does
not itself rebuild fills, classify regimes or authenticate the input trades.

The legacy `SummarizeRoundTrips` API deliberately retains its global-precision
behavior. Application callers select the new algorithm explicitly with the
request's `SummaryVersion`; absence retains legacy behavior and omission from
the settings JSON/hash. Unknown nonempty versions fail before market-data reads.
There is no CLI switch that silently regenerates an old archive with new rules.

## Archive Verification

Consistency verification retains the earlier ledger/hash/money checks. For the
known summary version, it additionally reconstructs the complete selected-test
`Summary` from captured test trades and compares every field. The metrics
projection and gate/review derivations are then checked as before. With the new
[train-capture contract](research-holding-train-ledgers.md), train summaries are
also reconstructed; legacy reports without train rows remain limited. A hash/known
version is not proof of provenance.
New CLI reports also [archive the execution candle series](research-holding-candle-archive.md)
for reference-price checks; this does not replay all feature inputs.

Receipts now expose `summary_version` and `test_summaries` (number of selected
test summaries actually recomputed, including valid empty test samples). Legacy
reports return an empty version and zero recomputed summaries, not a fabricated
statistics pass. A report with no selected candidates has zero test summaries;
verification does not invent observations or convert its INCONCLUSIVE status.

To reject archives lacking the frozen algorithm, before any file/stdout report:

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -verify-review -require-test-statistics -report-path reports/checked-statistics-001.json
```

The ID/path are placeholders. `-require-test-statistics` requires `-verify-review`;
invalid flag combinations fail before config/database access. A legacy report
can still be exported verbatim or checked under the limited consistency scope
without the strict flag. Expected-SHA pinning and no-replace publication remain
available. Successful verification, including after a later output error, binds
to the original bytes; neither mode repairs or upgrades stored evidence.

The command still needs journal SELECT only. No schema migration, source update,
research outcome, approval or exchange operation is added. Reconciliation is not
market replay: the separate execution contract reconstructs modeled fills/returns
from captured references/settings, not historical fillability or actual exchange
fee schedules. Missing legacy ledgers, source causality and full provenance remain
outside its scope. Neither a passing
consistency check nor a statistically reconstructed summary authorizes PAPER/LIVE.
The rejected frozen experiment and historical 72/128 audit are unchanged.
