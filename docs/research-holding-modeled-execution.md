# Reconstructed Modeled Execution

New walk-forward CLI reports freeze
`Settings.ExecutionVersion = "exact-bps-fixed-return-execution-v1"` in their
settings fingerprint. This requires the fixed summary algorithm and captured
train ledgers. Every train candidate and selected test uses that execution model.
The train selection rule is unchanged, but exact costs may change net PnL and
the selected horizon compared with legacy arithmetic that rounded costs away.
The different fingerprint prevents treating those experiments as identical.

## Model Contract

The domain's `EvaluateRoundTripFixed` uses bounded decimal arithmetic:

- Half-spread is exactly spread BPS / 2; modeled slippage is BPS times the frozen
  conservative factor. Both are applied adversely to entry and exit prices.
- Price impact and fee rates divide by 10000 exactly using decimal shifts, not
  the process-global division precision. Quantity, notional, fees and PnL are
  multiplied/added exactly, without intermediate monetary rounding.
- Entry and exit fees use their respective liquidity roles. The generic domain
  calculator supports maker/taker; the holding-generation contract always uses
  **TAKER on both legs**, so archive reconstruction does not guess liquidity.
- Net return is net PnL / executed entry notional, rounded to 32 decimal places,
  nearest with ties away from zero. Executed fills carry canonical UTC times.
- Inputs and serialized arithmetic outputs have scale within +/-128 and at most
  2048 coefficient bits. Costs must be nonnegative and the slippage factor
  positive; combined half-spread/slippage must be strictly below 10000 BPS.
  Known unrepresentable cost components fail validation before market-data reads.
  Cancellation/failure returns no partial trade.

`MidPrice` here means the captured reference input. The current generator supplies
candle open/close prices, **not authenticated historical order-book mids or live
executable quotes**. There is no exchange tick/lot rounding, actual queue position,
partial fill, latency, market-impact or production stop/risk reconstruction.
Maker fill behavior remains a model assumption, not a claim that liquidity existed.

Legacy `EvaluateRoundTrip`, `EvaluateFill` and unversioned generation retain their
existing behavior. `SummaryVersion` alone does not alter fills. Application callers
opt into the new execution version explicitly; unsupported/incompatible versions
fail before source reads. The ordinary persisted backtest path and frozen rejected
experiment are not silently migrated to this model.

## Verification And Recovery

Consistency verification first rebuilds each captured
train/test trade from its direction, reference prices and timestamps, plus frozen
quantity and costs, using TAKER/TAKER. It compares all round-trip/fill fields,
including fee BPS, spread, slippage, notional and return, then performs the existing
ledger hash, money/statistics, selection/sensitivity and review reconciliation.
The generator's execution version is also exposed in `TradeGenerationResult`.
Version v6 can additionally reconcile reference prices against a
[persisted execution-candle series](research-holding-candle-archive.md). That
series is now included by the CLI but does not authenticate provider data.

Receipts expose `execution_version` and `execution_trades` (number of complete
round trips reconstructed across all train/test samples, including unselected
training). Legacy reports have an empty version and zero reconstructed executions.
An empty captured experiment has zero executions; a known version is not a claim
of observed trades, passing performance or approval.

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -verify-review -require-modeled-execution -report-path reports/checked-execution-001.json
```

ID/path are placeholders. `-require-modeled-execution` requires `-verify-review`
and rejects archives without this execution contract before file/stdout publication.
The known execution contract already requires train capture and fixed summaries;
the older strict flags may be supplied explicitly too. Plain export and limited
verification remain available for legacy reports without inventing evidence.
Exact-byte recovery, expected-SHA pins, no-replace files and post-publication error
receipts are unchanged. Only journal SELECT is needed; no new migration is required.

The combined 100000-row and 128 MiB archive/file bounds remain. These are not
total-memory or hard-time guarantees. This does not authenticate source prices,
rebuild signals/features from durable inputs, prove historical fillability, or
certify exchange fees/code provenance. A coherently fabricated input ledger and
matching model claims can pass. No research outcome, approval, PAPER/LIVE permission
or order is created; the historical 72/128 audit remains unchanged.
