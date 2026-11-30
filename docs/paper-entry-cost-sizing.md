# Paper Entry Cost Sizing

Configured PAPER risk policies now carry `EntryCosts` version
`entry-cost-reserve-v1`. The engine reserves modeled price impact and entry fees
before rounding quantity down. This avoids sizing entirely to the reference stop
distance and then discovering that normal entry costs exceed the same budget.
No trade/approval is granted by the model, and no live behavior is enabled.

## Exact Formula

Let P be reference entry, D the absolute entry-to-stop distance, S the quantity
step, F the configured fee rate, and B the lower policy/hypothesis risk budget.
MaxSpreadBPS is the full bid/ask spread; only half is charged as entry impact.

```text
i = (MaxSpreadBPS * 0.5 + MaxSlippageBPS) * 0.0001
B = Equity * min(PolicyRiskPct, HypothesisRiskPct) * 0.01
priceImpactPerUnit = P * i
entryFeePerUnit = P * (1 + i) * F * 0.0001
lossPerUnit = D + priceImpactPerUnit + entryFeePerUnit
wholeLots = floor(B / (lossPerUnit * S))
quantity = wholeLots * S
reservedLoss = quantity * lossPerUnit
```

The fee is max(configured maker, configured taker), not an unverified account fee.
The spread/slippage reserve uses policy maxima rather than only the current quote
or configured typical slippage. Both directions reserve fee at the upper price
envelope; this intentionally over-reserves a short's lower adverse entry fee.
LONG adverse entry is P*(1+i); SHORT is P*(1-i). The modeled adverse entry must
not reach/cross a positive take-profit. Reference stop geometry remains required.

Whole lots use decimal QuoRem at precision zero, not rounded division followed by
Floor. Percentage budgets and exposure/loss thresholds use exact decimal shifts
and drawdown cross-multiplication in this version. A quotient just below a lot
boundary cannot round up; tiny positive budgets do not disappear at 16 decimals.

Minimum notional is checked at the lower price envelope; portfolio/correlated
notional at the upper one. Quantity-step/minimum/maximum, runtime, authorization,
market freshness and every other safety check still apply. No maximum quantity
or exposure limit is silently bypassed to make a trade pass.

For the synthetic 100 USDT entry, 96 stop, 1000 equity, 0.25% budget, 0.001 step,
5bps max full spread, 10bps slippage cap and 5bps fee, quantity is 0.598 instead
of the old stop-only 0.625. Reserved loss is 2.496687375 within the same 2.5 budget.

## Audit And Compatibility

The `entry_costs_reserved` check carries typed candidate-sizing evidence in the
existing checks_json audit: budget, stop distance, impact/fee per unit, total unit
loss, step/quantity, reserved loss and price envelope. JSON round trips retain
the exact decimals; audit constructors own copies and validate internal math.
Paper risk validation reconstructs the entire decision from recorded policy and
inputs, rejecting changed policy or sizing evidence.

Decision/ticket `MaxLoss` keeps its existing reference stop-loss meaning
(quantity*D); it is not renamed to include fees, so existing database math and
provenance checks stay intact. Read `Sizing.ReservedLoss` for the modeled entry
reserve. A rejected decision still has zero executable quantity/MaxLoss; candidate
evidence may remain positive for diagnostics, never as an order permission.

An absent `EntryCosts` is the historical unversioned formula. It remains replayable
exactly and is omitted from JSON, as is absent sizing evidence. Current configured
PAPER admission always uses the new version; the config does not offer a switch
to suppress this reserve. Configured LIVE policies are unchanged and do not opt
into this PAPER model. No schema migration beyond 030 is needed.

The new policy changes operator config fingerprints. A saved run/decision from the
old policy cannot silently become a fresh permit: changed-policy and actual-fill
checks remain mandatory. Preserve old audit inputs/IDs; inspect/reconcile partial
old attempts rather than editing them or changing IDs to hide a failed operation.
Historical repositories can still read their original evidence. Exit settlement
is independent of this new-entry policy and remains available after revocation.

## Verification And Limits

Table-driven tests cover LONG/SHORT, zero/high/invalid fees, exact budget and lot
boundaries, non-power-of-ten steps, tiny prices/budgets, target crossings, minimum
notional and exposure envelopes, monotonic cost sensitivity, price-scale invariance,
strict loss/drawdown boundaries, ownership, JSON replay and tampered evidence.
Fill tests exercise all modeled fee/spread/slippage corners for both directions
and still reject the smallest actual budget overrun. The PostgreSQL-managed
fill/open/close/equity lifecycle now uses the original fine 0.001 step without a
coarse-lot workaround, and verifies the persisted policy/quantity through real IO.

This is a modeled entry reserve at the same reference mid, not a guarantee of
execution or a bound on total future trading loss. Changed prices/fees, costs
outside assumptions, gaps through stops, exit commissions/slippage, funding,
borrow costs, partial fills and global capital allocation are not solved here.
The actual fill guard still rejects protective-price crossings, stale/changed
authorization/policy and stop loss plus actual entry fee above the original budget.
Research validation, global reservations and sustained paper acceptance remain
separate requirements; the rejected frozen experiment remains rejected.
