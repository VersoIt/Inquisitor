# Predeclared Holding-Stability Checks

New walk-forward reports include `Validation`, version `holding-grid-review-v1`,
combining existing per-test gate decisions with an optional predeclared train-only
holding-neighborhood policy. This is a scoped diagnostic review, not a CANDIDATE
decision, general parameter-stability certification or permission to trade.

## Explicit Policy

`cmd/research-walk-forward -stability-policy PATH` reads a strict UTF-8 JSON file
before configuration/database access and before evaluating any train/test window.
All fields are mandatory, including a zero selection-change allowance. Unknown,
duplicate, null, wrong-case or wrongly typed fields and trailing JSON fail. The
file is capped at 8192 bytes. No implicit threshold defaults are provided.

Illustrative syntax only, **not recommended or validated trading thresholds**:

```json
{
  "version": "unit-holding-stability-policy-v1",
  "min_windows": 4,
  "min_neighbor_retention_pct": "50",
  "max_selection_change_bps": 2500
}
```

`min_windows` must be 2-100. Retention is a fixed-point decimal string in `(0,100]`,
up to 256 characters/128 fractional places, without exponent notation. Change
allowance is an integer 0-10000: 2500 means at most 25% of consecutive window pairs
change the selected holding. Choose and freeze thresholds for an experiment before
seeing its test results; changing them after failures is a new experiment, not
evidence that the original plan passed.

Example for a compatible persisted source and an operator-provided policy file:

```powershell
go run ./cmd/research-walk-forward -config configs/config.example.yaml -run-id EXISTING_SOURCE_RUN -train-bars 2160 -test-bars 720 -holdings 1,2,3,4,5 -min-train-trades 100 -stability-policy HOLDING_POLICY.json
```

The source ID/path are placeholders. The parsed policy content, including its
version, is copied into frozen `Settings` and included in `SettingsSHA256`. Later
file or caller-pointer changes cannot change the returned/stored evidence. The
path/formatting of the policy file is not a full configuration-provenance archive.

## Train Checks

`unit-holding-stability-evaluation-v1` rebuilds sensitivity from complete raw train
scores, not externally supplied summary verdicts. For every planned window:

- The existing train rule must select an eligible positive-net candidate.
- Both numerical neighbors, holding minus/plus one candle, must be present in the
  predeclared grid. Endpoints and sparse grids are incomplete, not inferred passes.
- Both neighbors need at least the existing plan's minimum train-trade count.
- Each neighbor independently needs `neighbor_net * 100 >= selected_net * minimum`.
  Exact raw decimal products determine this, not rounded display percentages.

Sample count is not a statistical-power guarantee. Retention compares aggregate
train net PnL under the existing fixed quantity/cost model, not R expectancy or a
compounded return. A positive neighbor alone no longer suffices to pass this policy.
Missing selection, neighbors or samples produce incomplete window checks; the
report does not invent local evidence or run additional candidates to fill gaps.

The total planned-window count must meet the declared minimum. Selection changes
are checked only when every consecutive pair is assessed, using exact integer
products: `changes * 10000 <= allowance_bps * pairs`. Skipped windows prevent a
complete change-rate check; gaps are never bridged into fictitious comparisons.
Train PnL from overlapping windows is never summed into an aggregate profit.

## Status And Compatibility

`CHECKS_PASSED` requires all declared checks and every planned test to pass.
`CHECKS_FAILED` means a completed criterion has a counterexample. A known failure
dominates missing evidence elsewhere; individual checks still expose incompleteness.
Otherwise missing required evidence is `INCONCLUSIVE`, never a pass. Without a
policy, the stability check is explicitly incomplete. Disabled/skipped tests also
remain incomplete. Test decisions reuse the existing gate decision engine, so
missing required R/regime evidence remains incomplete rather than a numeric failure.

Train-stability computation has no test-outcome input. Thresholds never alter the
train selection rule, test ledgers or test-gate policies and add no database reads
or replays. `AllTestGatesPassed` retains its old **test-only** meaning and can be true
while `Validation` is failed/inconclusive; it is not overall acceptance.

The selection/model version is unchanged. With no policy, the new optional
settings field is omitted and the legacy settings fingerprint is preserved. Old
JSON without `Validation` remains readable without fabricated review evidence.
New reports can be stored in the existing diagnostic journal/file and recovered
byte-for-byte; no new migration is needed. Integrity checks on archive read do not
semantically reconstruct or endorse the new verdicts.

An optional [consistency check](research-holding-review-consistency.md) can now
rebuild this review from recorded summaries/metrics before export. It
also reconciles the captured test ledger's hash, money/counts and attribution.
It can also recompute complete test summaries under a
[frozen algorithm](research-fixed-summary-statistics.md), with an opt-in strict
export requirement. It validates internal relationships, not market provenance,
missing legacy trades or approval. Verification reconciles
[captured train ledgers](research-holding-train-ledgers.md) before deriving train
scores, selection and this review; absence in old reports remains explicit.
Version v5 also supports a [separate modeled-execution contract](research-holding-modeled-execution.md),
checking arithmetic over captured reference prices, not authenticating the market.

Both trading-permission fields remain false, including when every scoped check
passes. No research outcome, approval or source status is updated. This does not
close broader strategy/stop parameter grids, full provenance, semantic validation,
approval integration, production-equivalent risk/exit replay or phase-5 acceptance.
The rejected frozen trend experiment and historical 72/128 audit are unchanged.
