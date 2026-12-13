# Holding Walk-Forward Test Benchmark

New `cmd/research-walk-forward` reports freeze `Settings.BenchmarkVersion`
(`fixed-quantity-close-liquidation-v1`) in the settings hash. Each evaluated
test window has one `TestBenchmark` object. No selection means no comparison.
A selected test with zero trades has a flat strategy path; its existing coverage
and gate status still apply. The comparison never participates in training,
selection, gates or PAPER/LIVE approval.

## Interpretation

Both paths start each test with the same initial equity and fixed quantity.
`BuyAndHold` is one long trade from the first test open to the last test close.
`Strategy` uses only the selected test ledger. Both use the same frozen taker
execution costs. This is a fixed-size comparison, not investing the full balance,
a margin feasibility check or a compounded portfolio. For a derivatives market,
the passive path is synthetic long exposure, not a spot purchase. Funding,
liquidation rules and intrabar extremes are not modeled.

- `MidPnL` is directional PnL at reference prices. For each actual fill,
  `TotalSpread` accumulates reference notional times half-spread in bps / 10000;
  `TotalSlippage` uses slippage bps times its conservative factor / 10000.
  `TotalFees` uses executed notional. All amounts are in quote currency.
  Each path reconciles `NetPnL = MidPnL - TotalSpread - TotalSlippage - TotalFees`.
- `NetReturnPct` is 100 times net PnL divided by starting equity, not by entry
  notional. `ExcessReturnPP` subtracts passive return from strategy return.
- `MaxDrawdownPct` tracks the largest percentage decline from the running peak
  of modeled equity. Start at initial equity. At every candle close include
  realized net PnL plus the open position's net PnL **if closed now**, including
  both fees and adverse execution impact. Flat bars preserve the existing balance.
  Hypothetical exits never accumulate costs or update realized PnL.
- `DrawdownDifferencePP` is strategy minus passive maximum drawdown. A positive
  value means a deeper strategy drawdown. Each percentage uses explicit 32-place
  nearest rounding with ties away from zero. Gaps subtract the reported percentages.
  These close marks are separate from existing realized-only summary drawdowns.

Example: with quantity 1, initial equity 100 and no costs, an open of 100 then
closes of 120, 90, 110 give the passive path +10% return and 25% maximum
drawdown. A strategy staying flat has zero return, -10 percentage points excess
return and -25 percentage points drawdown difference.

## Evidence

The comparison uses the [execution candle archive](research-holding-candle-archive.md)
and [fixed execution model](research-holding-modeled-execution.md). It adds no
market-data reads. Test windows do not overlap; total bars scanned are bounded by
the archive. Invalid periods, mismatched fills or cancellation fail the evaluation.
Archived `-verify-review` v8 reconstructs both paths and their cost attribution
before publication. The receipt exposes `benchmark_version` and `benchmark_windows`.
Legacy archives without a frozen version remain readable and cannot claim
benchmark results. Plain export preserves original bytes without revalidation.

This contract does not modify ordinary backtests, legacy experiment results,
or the rejected trend experiment's separate cash-sized benchmark.
