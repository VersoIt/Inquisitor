# Unit-Safe Research Expectancy Gate

Follow-up: [captured initial risk and automatic R returns](research-risk-returns.md)
now supplies a producer for new trend-experiment reports. The initial gate slice
and its generic-engine limitations below are not claims of complete research approval.

This slice fixes the currency/R threshold mismatch found in the
[specification audit](spec-audit-2026-11-30.md). It does NOT complete the broader
research validation, initial-risk producer or strategy approval lifecycle.

## Units And Evidence

Currency expectancy remains the existing mean net PnL per trade. It is not an
R-multiple. The intended R statistic is the equally weighted mean of each trade's
cost-inclusive net PnL divided by that trade's documented entry-time initial risk:

```text
expectancy_quote = sum(net_pnl_i) / N
expectancy_R     = sum(net_pnl_i / initial_risk_i) / N
```

Initial risk must be positive, recorded from the original entry/stop/quantity
model, and known before the outcome. Notional, leverage, account balance, average
risk across trades or a stop inferred after exit are not interchangeable with it.
The risk basis and execution costs must be explicit in the future producer.

`research.Metrics` now separates `expectancy` from optional `expectancy_r`, with
`risk_normalized_trades` recording how many trades contribute to the R statistic.
R evidence is usable by the gate only when it covers every evaluated trade and
the sample is nonempty. Partial statistics may be stored/reported but do not pass
the full-coverage gate. Missing is not treated as zero or substituted from currency.
An R value must be a trimmed fixed-point decimal string, at most 256 bytes;
nonfinite values, scientific exponents, unbounded payloads and invalid counts fail
validation. R policy exponents are bounded to avoid unbounded decimal rescaling.

Coverage counts are validated metadata, NOT independent proof of trade provenance
or correct risk-denominator calculation. Durable per-trade risk observations and
their verified aggregation remain follow-up work. No R observations are invented
by this change, and no existing research dataset is silently enriched.

## Policy And Decisions

`ResultGatePolicy.ExpectancyUnit` selects `R` or `QUOTE`. The absent unit preserves
legacy quote-policy serialization/diagnostic semantics only. Current reviewed
PAPER authorization requires an explicitly R-denominated conservative policy;
legacy or explicit quote policies cannot be used to weaken this requirement.

Both `cmd/research-backtest` and `Config.PaperApprovalPolicy` now use the same
`Config.ResearchResultGatePolicy` mapper. `research.min_expectancy_r` becomes an R
threshold, never a currency threshold. Nonfinite numeric configuration is rejected
before decimal conversion can panic. R thresholds use exact decimal comparison;
the existing inclusive `>=` boundary remains unchanged.

The gate emits separate `expectancy_r` and `expectancy_r_coverage` checks. Missing
or partial coverage produces `validation_incomplete:expectancy_r` and no candidate;
complete but below-threshold evidence is a failed gate. Final decision construction
also recomputes/checks the supplied evaluation, so a stale currency-based pass or
modified checks cannot authorize an R decision. Other required gates still apply.

The generic fixed-horizon engine currently lacks an entry-time stop-risk source.
Its currency metrics remain available, but configured R-gated runs now finish
`INCONCLUSIVE`, not `CANDIDATE`, until a real R producer is wired. The standalone
trend experiment and frozen REJECTED result are not rerun or rewritten here.

## Storage, Reports And Existing Grants

Existing `research_results.metrics_json` stores the optional fields without a new
migration. Reads validate the new metadata; malformed raw JSON evidence fails
closed. Absent fields and an absent legacy unit are omitted during serialization,
preserving old metrics/policy shapes instead of backfilling fake observations.

Old results/grants remain stored and readable. Their historical `CANDIDATE` label
does not prove current eligibility. New grants and resolution of existing grants
recheck the current R policy; insufficient evidence denies new entry authority.
It does not automatically revoke or mutate the grant/result. Revocation and
unfilled-ticket cancellation remain independent of successful research gates.

JSON/Markdown reports keep currency expectancy and R expectancy separate, show
R coverage when supplied, and flag missing/incomplete R evidence in safety gaps.
This is not a research provenance attestation, LIVE permit or profitability claim.

The explicit unit changes the sourced runner's policy fingerprint. An old-policy
run must not be resumed by editing its frozen inputs/checksum or changing IDs to
hide an uncertain operation. Inspect historical journals; do not relabel currency
as R or manually manufacture initial-risk coverage to regain permission.

## Verification And Roadmap Effect

The first regression reproduced the original bug before the fix. Table-driven
tests cover high-currency/low-R rejection, tiny-currency/exact-R acceptance,
negative/zero R, missing/partial/overcounted samples, exact decimal boundaries,
malformed/unbounded values, unknown units, nonfinite config, stale/forged gate
evaluations, legacy JSON and separate report fields. The application test confirms
that fixed-horizon results do not fabricate R. Disposable PostgreSQL tests verify
precision-preserving round trips, old/current grant behavior, refusal without
history rewriting, malformed raw metadata and independent revocation.

No complete roadmap row is newly closed by this narrower fix: audit rows 2238,
2255 and 2258 still have other missing conditions. The baseline remains **72/128
complete**, not an inflated progress increment. Next research work must provide
actual entry-time risk evidence and aggregation, then address split purging,
regime performance, trained walk-forward/stability, outliers and exact provenance.
