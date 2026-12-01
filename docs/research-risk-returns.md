# Captured Initial Risk And R Returns

This follows the [unit-safe expectancy gate](research-expectancy-gate.md).
New trend-experiment replays now capture initial risk at modeled entry and derive
R statistics automatically. The generic fixed-horizon engine still has no original
stop-risk source and remains INCONCLUSIVE under configured R gates. No strategy
parameters, preregistered verdict gates or historical results are changed here.

## Explicit Risk Basis

`executed-entry-stop-risk-v1` records trade ID, direction, UTC entry time, executed
entry price, original stop, quantity and the resulting quote-currency amount:

```text
initial_price_risk = abs(executed_entry_price - original_stop) * quantity
trade_R           = cost_inclusive_net_PnL / initial_price_risk
expectancy_R      = equally weighted mean(trade_R)
```

LONG stops must be below entry; SHORT stops must be above it. Prices, quantity
and risk must be positive. The basis is price risk, NOT the account risk budget,
notional, average risk, guaranteed maximum cash loss or an exit-derived stop.
Fees and exit impact are in net PnL, not added to this version's denominator.
Gap/stop execution can lose more than 1R; the calculation does not clamp losses.

The trend producer constructs the snapshot before evaluating the exit bar, stores
it on the simulated position and carries the same value into its closed trade.
IDs bind plan, cost scenario, replay window and entry time. Future exits cannot
change this snapshot. This is modeled research evidence, not proof of a real-time
database commit or an authenticated exchange fill. A consistently rewritten JSON
artifact is outside its trust boundary; source hashes are integrity/provenance
links, not cryptographic authorship or independent approval attestations.

## Arithmetic And Integrity

`risk-returns-floor32-v1` floors each signed R ratio to 32 decimal places, sums
those conservative values, then floors their mean to 32 places. It uses explicit
`QuoRem`, not mutable global decimal division precision. Negative repeating values
round downward too. Consequently an exact result just below a configured threshold
cannot become a passing result through upward rounding. The mean is a lower bound
with less than `2 * 10^-32` absolute rounding loss. This can conservatively refuse
an extremely close passing boundary; it never promises infinite-precision output.

`SumR` is the sum of those floored individual values, not an exact rational sum.
`RoundedTrades` records nonzero individual-trade division remainders; the mean
may be rounded separately even when that count is zero. An empty sample has no defined
mean: it does not manufacture `0R` or gate eligibility. Different trade sizes do
not weight the mean, and positive total currency PnL can coexist with negative R.

The calculator validates observation identity/version, entry linkage, direction,
timestamps, full quantities, declared execution impact, notionals, leg fees,
gross PnL and net PnL. It refuses duplicate IDs, missing/zero risk, incompatible
fills and altered summaries. It does not certify every unrelated statistic in a
round-trip object or establish risk-policy/research approval on its own.

The ledger hash is a version-prefixed, streaming SHA256 of validated samples in
ledger order. Reordering leaves numeric statistics unchanged but changes the
fingerprint. Source numerics have bounded exponents/coefficient sizes, aggregation
has a 100,000-trade limit and larger bounded sum headroom, and cancellation returns
no usable partial result. Streaming avoids buffering the entire ledger JSON.

`MetricsWithRiskReturns` computes the evidence rather than accepting a supplied
average. It requires the complete trade count and matching monetary net-PnL total,
preserves other supplied metrics, and refuses conflicting existing R evidence.
The returned R fields can feed the existing unit-aware research gate. This is not
a replacement for full result validation, dataset/cohort selection, chronological
purging, per-regime performance, trained walk-forward or code/config provenance.

## Reports And Compatibility

New `TrendExperimentTrade.InitialRisk` and `TrendExperimentPeriod.RiskReturns`
fields are optional for old artifact decoding/serialization. New reports include
them for development, validation, stress and chronological blocks. The CLI shows
validation R, coverage and rounding version, or explicitly says the mean is
undefined for an empty sample. Its source fingerprint includes the new producer
and calculator files. Monetary results and existing preregistered decisions stay
unchanged; additional metrics grant no PAPER/LIVE permission.

Development diagnostics validate all supplied risk metadata against the ledger.
Partial or mismatching enrichment is an error. Legacy artifacts with neither
field remain readable and are not enriched from a stop inferred after the fact.
The frozen rejected real-history report is not rerun or overwritten by this slice.

CLI output can fail after a new immutable report has been written. The command
returns that failure without deleting or overwriting its artifact. Inspect the
identified report; reusing the same output path refuses overwrite.

## Verification And Remaining Scope

Table-driven tests cover LONG/SHORT, fees and impact, quantity-scale invariance,
unequal risk versus pooled PnL, positive currency/negative R, gaps beyond 1R,
zero/negative/repeating returns, exact/near thresholds, independent rational
cross-checks, invalid capture/ledger data, numeric/row limits, duplicate IDs,
summary tampering, cancellation and independence from global division precision.
Application tests prove entry-risk invariance across different future exits,
automatic report round trips, rejected corrupt enrichment and no legacy backfill.
CLI tests retain offline execution, frozen-history diagnostics and immutable output.

Actual PAPER/LIVE initial-risk persistence, a risk-aware generic backtest producer,
approved result publication and the other research audit gaps remain separate work.
No entire partial roadmap row is closed: full metrics/approval requirements remain
unfinished, so this slice does not inflate the 72/128 closed-checklist baseline.
