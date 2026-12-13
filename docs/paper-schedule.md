# Bounded PAPER candle scheduler

`paper-candle-schedule-v1` follows a single reviewed trend validation on one
symbol and interval. It uses persisted public market data and simulated
execution only. It does not import hypotheses, grant approvals, fetch exchange
data, start the collectors or place exchange orders.

## Operator contract

Use the [single-signal prerequisites](paper-signal-lifecycle.md), including
migration 033, a RUNNING validation and a currently authorized PAPER-only
configuration. Use a dedicated validation with no previous manual runs.
Keep signal-only, manual execution and other workers off that validation.
The example repository config continues to disable trading.

Example with an existing operator-provided PAPER configuration:

```powershell
go run ./cmd/paper-signal -config configs/paper.yaml -execute=true -lifecycle=true -schedule=true -approval-id REVIEWED_APPROVAL_ID -validation-id DEDICATED_VALIDATION_ID -symbol BTCUSDT -interval 1 -risk-profile half -ticks 300 -poll 1s -timeout 8m
```

Omit `-run-id`. Polls start immediately, then wait 100ms to 1m between checks.
Budget: 1-3600 checks (default 1), total timeout up to 1h (default 15s).
Leave room for database processing. Short freshness windows require timely
collectors, updated regimes and a sufficiently frequent poll. There is no
daemon after command exit. Timeout, cancellation, lock contention, source or
authorization errors stop the command, not the underlying PAPER exposure.

## Admission and recovery

1. Under the existing validation admission lock, read the latest durable run
   by creation time and ID. Verify its checksum, deterministic identity,
   chronology, approval, validation, exact profile and market. A conflicting
   latest run stops scheduling; do not switch profiles to escape an error.
2. Resume unfinished frozen inputs or an outstanding ticket before considering
   any new candle. A close alone is not terminal: an equity event must exist.
   The [execution lifecycle](paper-signal-lifecycle.md) rechecks the completed
   receipt under its own validation lock. No lock is held during the poll delay.
3. For a terminal result, require a candle closing strictly after the prior
   candle and completion time (receipt, cancellation or recorded equity).
   Only the most recently elapsed UTC interval within the configured maximum
   age is eligible. No catch-up trades, no use of forming candles.
4. Missing current closed candle, matching regime or recent book means idle.
   Readiness is a hint. The normal market snapshot still validates the latest
   data; invalid inputs fail closed. Verify the expected candle again before
   freezing. The run ID binds validation, scope and close time, not poll time.
   The existing frozen run is the durable cursor; there is no second checkpoint.

After an error, inspect the journals, then restart with identical validation,
approval, scope and settings. Do not invent a new ID. Stale decisions never
get refreshed; use the [cancellation procedure](paper-ticket-cancellation.md)
for unresolved unfilled tickets. An incomplete frozen run that cannot pass
current checks needs operator reconciliation.

## PAPER risk caps

| Profile | Multiplier of configured per-trade risk | Example with 0.25% config |
| --- | ---: | ---: |
| quarter | 0.25 | 0.0625% |
| half | 0.50 | 0.125% |
| base (default) | 1 | 0.25% |

These are sizing caps, not guaranteed maximum losses. Hypothesis limits,
lot rounding, modeled costs, current fill budget and all other controls still
apply. No multiplier above the configured cap is supported. A profile is
bound to the validation through the scheduled run fingerprint. Compare
profiles only in separate authorized PAPER validations with comparable inputs.
Different execution times and books can change the results. This is not a
paired backtest or an automatic profile selector.

For a sensitivity check on one settled sequence, see the [risk stress report](paper-risk-stress.md).
Its five fractions are not scheduler settings and do not change this table.

The final JSON is an invocation summary, not a balance statement. It includes
the active profile, risk cap, total and idle checks, newly recorded signals,
execution checks and observed settlements/cancellations. Replayed signals
are not new signals. LastActivity is the last non-idle check, not current
proof of a flat account. An already journaled terminal event can advance
the cursor without being counted again. Always reconcile the durable
account and inspect any open position before stopping supervision.

Verification: run `go test -count=1 -run TestPaperSchedule ./internal/app/strategy ./cmd/paper-signal`
with `POSTGRES_TEST_DSN` pointing to an isolated disposable database.
