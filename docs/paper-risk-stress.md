# PAPER risk stress

Compare hypothetical sizes on one validation's **same settled trades**, not
different market periods. With migrations applied and `DATABASE_DSN` set:

```powershell
go run ./cmd/paper-account -validation-id existing_validation -risk-stress
```

The command uses the [account inspector](paper-account.md) connection and timeout
options. It needs no exchange credentials. The read-only, repeatable-read
transaction includes the original positions, closes, equity events and inventory.
The report is separate from readiness (`-require-flat` is incompatible).
It neither starts a strategy nor changes approvals, risk limits or journals.

## Reading the JSON

- Identify the input by `ValidationID`, `Revision`, `AsOf`, `FirstEntry`,
  `LastExit` and `Trades`. These are realized PAPER results only.
- `InitialEquity`, `ObservedNetPnL` and `ObservedFees` refer to the unscaled
  journal. Fees are already deducted from net PnL. Do not subtract them again.
- For each trade, price risk is `abs(entry - original stop) * quantity`.
  Net R is net PnL divided by that risk. `MeanNetR` is the arithmetic
  mean across the original sequence, not a return on account equity.
- Each `PriceRiskPct` (0.0625, 0.125, 0.25, 0.5 or 1) is an absolute
  percentage, not a multiplier of configured risk. These are **not**
  [executable profiles](paper-schedule.md). In particular, 0.5 and 1
  are stress points only.

Each path starts with the validation's initial balance. In equity event order,
add `balance * (PriceRiskPct / 100) * pnl / priceRisk` to the current balance:

| Path | PnL and sequence |
| --- | --- |
| ObservedCosts | Recorded net PnL, including both fees and simulated execution prices. |
| DoubleFees | Recorded net PnL minus one additional copy of entry and exit fees. Spread and slippage stay unchanged. |
| WithoutBest | Original net PnL, omitting the single highest positive net R. Earliest wins ties. Omitted if fewer than two trades or no winner. |

`RemovedBestCloseID` identifies the same excluded trade for all fractions.
`MaxDrawdownPct` is measured from the highest balance so far (including the
start) at **realized closes only**. A nonpositive balance stops that path:
`ExhaustedAtCloseID` identifies the close, `Trades` includes it, and losses
are not clipped at 100%. Changes, individual and mean R, and percentage
returns round down to 32 decimal places; drawdown rounds up.

Example with synthetic data: starting at 1000, +2R, -1R, +0.5R at 1%
gives 1020, 1009.8, then 1014.849. Without the first trade the result
is 994.95. This is a calculation check, not a measured strategy result.

## Limits

Empty, incomplete, overlapping, future, inconsistent or legacy histories
fail rather than dropping records. A settled historical validation need not
still be running. An unfilled cancelled ticket is not a trade. A report
can be emitted for one trade; success says nothing about sample adequacy.

Orders are not reconstructed. The calculation uses continuous quantities and
unchanged prices; it does not simulate lot sizes, available capital, liquidity,
leverage, intratrade drawdowns, changed signals or admission decisions. A path
may therefore be impossible to execute. This is a sensitivity check, not
evidence of future profit or permission to place orders.

## Verification

Point `POSTGRES_TEST_DSN` only at a disposable test database for integration tests.

```powershell
go test -count=1 -run 'RiskStress|PaperAccountCommand|LifecyclePostgresSettlementAndRecovery' ./internal/paper ./cmd/paper-account ./cmd/paper-signal
```
