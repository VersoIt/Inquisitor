# Train-Only Holding-Grid Sensitivity

New holding walk-forward reports include optional `ParameterStability` evidence,
versioned `train-holding-grid-sensitivity-v1`. This is a descriptive report for
the existing predeclared holding-horizon grid, not a stability acceptance gate,
statistical significance test, broader strategy search or permission to trade.

## Evidence Contract

The domain builder accepts only the plan and all windows' train scores. It has no
test-outcome input or repository dependency. It validates complete ordered window
coverage and complete unique candidate coverage, then reuses the existing exact
train selection rule. Invalid scores, invalid plans, missing windows and context
cancellation return no partial report, including after earlier windows completed.

The application reuses the train scores already computed for selection. It adds
no source reads, candidate replays or evaluation of unselected candidates on test.
Train winners, test ledgers, policies and settings fingerprints are unchanged.
Later train windows may legitimately contain earlier test history, as declared by
the rolling plan; changing a future test cannot alter an earlier train diagnostic.

Each window reports the selected horizon, its trade count/net PnL, the counts of
sample-sufficient and eligible positive candidates, and the immediate lower/upper
neighbors in the declared grid. Neighbors are not necessarily numerical +/-1
horizons: each includes `distance_candles` and `unit_step`. For example, a winner
of 10 in `[1, 10, 100]` has distances 9 and 90, not a tested unit-step neighborhood.
Only the existing minimum train-trade count determines sample sufficiency; this
does not establish statistical power or independent observations.

Sample-sufficient neighbors include `retained_net_pnl_pct`:

```text
100 * neighbor_train_net_pnl / selected_train_net_pnl
```

The selected denominator is strictly positive. Signed percentages are floored to
32 decimal places, independently of global decimal division settings. Inexact
ratios set `retained_net_pnl_pct_rounded`. Exact raw PnL determines
`positive_net_pnl` and the assessment: an extremely small positive ratio may round
to zero without being mislabeled as a loss. Insufficient neighbor samples omit
the ratio, rather than inventing a zero/loss; their raw count/PnL remain visible.

## Assessments And Counts

- `NO_TRAIN_SELECTION`: no candidate meets the existing sample/positive-PnL rule.
- `ONE_SIDED_DECLARED_GRID`: the winner is a grid endpoint; a missing side is not
  inferred, even if the existing neighbor also lacks samples.
- `INSUFFICIENT_NEIGHBOR_SAMPLES`: both sides exist, but at least one lacks samples.
- `ISOLATED_POSITIVE_PEAK_ON_DECLARED_GRID`: both sides have samples and neither
  neighbor has strictly positive net PnL.
- `HAS_POSITIVE_DECLARED_GRID_NEIGHBOR`: both sides have samples and at least one
  neighbor has positive net PnL. This is not a stable/pass verdict.

The aggregate preserves canonical grid-order selection usage, selected/skipped
window counts, two-sided sampled windows, unit-step sampled windows and isolated
peaks. Selection changes are counted only between adjacent windows that both
selected a candidate. Transitions touching a skipped window are unassessed; they
are neither switches nor evidence of unchanged selection. The two transition
counts reconcile to `window_count - 1`. Overlapping train PnL is never summed into
a fictitious aggregate return.

## Compatibility And Safety

Legacy JSON without `ParameterStability` remains readable with no evidence
invented. New successful runs include evidence even when all windows skip test.
The diagnostic has its own version and does not change the selection/model version
or old report files. It does not write research results or update source journals.
`AllTestGatesPassed` still describes only the existing test gates, not this report;
both trading-permission fields remain false even with passing tests and positive
neighbors. One-sided, sparse or undersampled grids cannot establish full stability.

Optional [predeclared unit-neighbor checks](research-holding-review.md) now consume
these raw train scores under explicit operator thresholds and contribute to a
separate `Validation` review. This descriptive report itself still declares no pass.
Broader strategy/stop grids, full provenance, trusted trained-validation evidence
and approval integration remain open. The rejected frozen trend experiment and
historical 72/128 audit remain unchanged; phase 5 is not complete.
