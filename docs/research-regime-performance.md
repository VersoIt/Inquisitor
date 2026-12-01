# Entry Regime Performance

New fixed-horizon research uses `entry-regime-net-v1` to distinguish actual
trade-outcome attribution from historical regime-data coverage. Dry-run/rule-only
preflights no longer claim performance analysis merely because coverage is full.

## Attribution And Accounting

The generator binds each completed modeled round trip to the persisted regime
state used when choosing its entry. It does not infer a label from the exit state,
the holding period's dominant regime or later price behavior. A regime change
while a position is open does not move its result to a different group.

`Metrics.regime_performance` stores the contract version and canonical groups:
regime, trade count, wins, losses, breakeven, net PnL, total fees, gross profit and
gross loss. Only observed entry regimes appear; absent groups are not invented as
zero-performance evidence. Unknown/noncanonical labels are rejected. Attribution
can describe any known regime; it is not permission to trade in that regime.

As in `backtest.Summary`, gross profit/loss sum positive/negative **net-after-cost**
trade outcomes, not raw pre-cost price moves. Net PnL already subtracts fees;
the separate fee total is audit information, not another deduction. Outcome counts
must balance within every group. Group PnL, fees, gross profit/loss and counts must
reconcile exactly with the complete ledger, without float comparisons.

`RegimeResult.Statistics()` validates a group and derives quote-currency expectancy,
win rate and profit factor. Division explicitly rounds to 32 decimal places,
independent of the global decimal precision setting. No-loss profit factor is
undefined, not a fabricated finite/infinite success. Markdown reports display these
derived values, including the quote-unit label; JSON preserves the underlying
versioned accounting needed to reproduce them. No R expectancy is invented.

The producer checks known/nonbackward timestamps, round-trip accounting and bounded
numeric inputs before arithmetic/string expansion. At most 100,000 trades are
supported, with entry/exit numeric exponent bounds of +/-128 and coefficient bounds
of 2048 bits. Persisted monetary text is fixed-point and at most 1024 characters.
Cancellation or invalid input discards partial evidence. Additive group totals are
independent of input ordering; summaries do not mutate source trades.

## Temporal Windows And Admission

The complete-ledger breakdown includes every original outcome, including trades
purged by [temporal partitioning](research-temporal-partitions.md). It is not labeled
as an OOS-only result. When gates are enabled, fixed-fold evaluation independently
groups only that fold's eligible entries, using the published half-open boundaries
and close-by-end rule. Its regime gate remains enabled. Purged outcomes cannot make
an otherwise empty fold pass. Per-fold evidence is returned in the application
backtest result; persisted metrics/research reports retain the full-ledger breakdown
and aggregate fold verdicts, not an entire per-fold regime matrix.

The current `RequireRegimeAnalysis` gate requires nonempty, fully reconciled,
current-version evidence as well as the analysis flag. Complete data coverage alone
is insufficient; a zero-trade ledger cannot pass by setting the flag. Coverage and
performance remain separate: an explicitly allowed partial-coverage run reports
both the missing observations and its actual evaluated outcomes.

Legacy results without the optional object retain their historical JSON shape and
remain readable. They do not gain current PAPER grant/entry authority from the old
boolean. Unknown versions, duplicate/unsorted groups, missing outcomes or corrupted
monetary totals fail validation and direct gate evaluation, including when gates
are disabled. Admission never backfills old metrics. No database migration or
historical artifact rewrite is required. Revocation remains independent of research
validity; PostgreSQL tests verify grant/resolve refusals, legacy reads, unchanged
source JSON and successful revocation after corrupt evidence.

## Remaining Work

The version declares producer semantics, not cryptographic code/data provenance.
Totals alone cannot prove that an external producer supplied honest entry labels.
Use the source-backed generator rather than constructing evidence to suppress gates.

This slice establishes reconciled descriptive monetary metrics, not regime-specific
profitable edge, minimum per-regime sample sufficiency, regime-conditioned approval,
per-regime R/drawdown, trained walk-forward, parameter stability or automatic strategy
ranking. A single observed regime is a valid breakdown, not evidence about the
unobserved regimes. General regime-detector causality is not certified here.

Configured fixed-horizon runs still lack initial-stop-risk observations and remain
INCONCLUSIVE under R gates. The frozen v1 trend experiment remains REJECTED and is
not rerun or retuned. The historical 72/128 specification audit is unchanged; the
complete phase-5 regime-analysis acceptance still requires further work.
