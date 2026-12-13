# Closed-Trade Activity Metrics

New ordinary fixed-horizon backtests and every holding walk-forward train/test
sample include optional `metrics.trade_activity`, version `closed-trade-activity-v1`.
It describes a single ordered, non-overlapping tape of closed trades. It is not
portfolio performance, marked-equity risk, a new acceptance gate or approval.

## Calculation Contract

- Exact sums: net PnL, executed-price gross PnL and fees. Gross profit/loss are
  positive sums of winning/losing **net** outcomes, consistent with existing summaries.
- Net return is net PnL / initial equity * 100. Average win and average loss use
  net outcomes; average loss is a positive magnitude. Best/worst are signed net PnL.
- Exposure is the sum of holding durations divided by the explicit observation
  period. Duration fields use integer nanoseconds; the mean duration is decimal
  nanoseconds. Percentages and means use explicit 32-place half-away rounding,
  independent of process-global division precision.
- A win or breakeven resets the consecutive-loss streak. Classification includes
  fees; breakeven means zero net PnL, not an unchanged reference price.
- Realized drawdown duration runs from the last recorded equity peak to recovery,
  or to the period end when unrecovered. Initial equity is observed at period start;
  later equity is observed only at closes. Equal equity recovers the peak. Gaps
  between observations are included. This is not intratrade or mark-to-market drawdown.
- `gross_vs_net_difference` equals fees only. Spread/slippage are already reflected
  in executed prices; this field must not be presented as total execution friction.
- Without trades, best/worst and mean duration are omitted. Average win/loss is
  omitted when its class has no observations. Undefined averages are not invented.

The calculator rejects non-positive initial equity, invalid/out-of-period trades,
overlaps, reordered rows, non-positive holding durations and inconsistent money.
It never sorts or repairs the tape. Limits are 100000 trades, decimal scale within
+/-128, coefficient at most 2048 bits and a positive nanosecond-representable period.
Cancellation or validation failure returns no partial activity result.

Ordinary legacy backtests can close an already selected holding after the source
run cutoff. Their activity period explicitly extends to the last close so exposure
is not clipped or divided by an artificially short period. Bounded backtests and
walk-forward samples retain their exact declared windows. Existing ordinary OOS
and fixed-fold submetrics are not expanded by this slice.

## Storage, Reporting And Verification

Research results validate the optional object against their count and monetary
metrics, and clone nested decimal pointers. Finalization, persistence and report
construction bind its period to the source run, allowing the explicit legacy end
extension. Existing JSONB storage retains it without a migration; malformed stored
activity fails result loading. Historical results without activity remain readable.

JSON reports expose the object; Markdown adds a Trade Activity section with the
contract and units. Public renderers reject invalid activity before formatting.
No additional source query or replay is needed to compute these observations.

Archived `-verify-review` consistency v7 reconstructs present activity from captured
test rows and, when available, every captured train candidate's rows. This detects
coherent aggregate forgeries of duration, exposure, extrema or losing sequence.
The receipt's `activity_samples` counts only samples actually reconstructed from
rows, including empty captured samples. Legacy missing activity is neither added
nor counted; train aggregates without captured rows are not claimed as reconstructed.
Original archived bytes remain unchanged and no new strict-presence flag is added.

Sharpe, Sortino, Calmar, marked/intratrade risk, R expectancy, total slippage
attribution, buy-and-hold benchmarking and portfolio acceptance remain separate
work. This slice changes no trading policy, gate threshold or PAPER/LIVE authority.
The frozen rejected experiment and historical 72/128 specification audit are unchanged.
