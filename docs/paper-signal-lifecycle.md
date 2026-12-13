# Single-signal PAPER lifecycle

The opt-in `paper-trend-lifecycle-v1` profile follows **one** reviewed trend
signal. It uses persisted public market observations, not exchange orders.
Without `-lifecycle`, [paper-signal](paper-signal-runner.md) still stops at the
signal/risk/ticket receipt. Run the lifecycle only in a dedicated PAPER account.
Do not run manual or legacy execution operators against its ticket.

## Prerequisites

- Apply migrations through `033_paper_exact_fees.sql` using `cmd/migrate`.
  Migration 033 validates both fee identities by exact multiplication, without
  editing stored amounts. A conflicting historical fee stops migration: inspect
  the ledger rather than rounding or rewriting it. Allow for table validation
  locks when planning the migration.
- Use the existing [market source](paper-market.md), a RUNNING validation,
  its current reviewed trend approval, a reconciled flat account and the
  configured symbol/interval. Use a pool with at least two connections.
- This profile refuses disabled trading, LIVE mode, live or withdrawal
  permission and omitted modeled fees, spread or slippage. The example
  configuration remains disabled. No approval or trading flag is modified.
  A rejected experiment cannot be enabled by this command.

Example with an already authorized PAPER-only configuration:

```powershell
go run ./cmd/paper-signal -config configs/paper.yaml -execute=true -lifecycle=true -run-id trend-lifecycle-001 -approval-id REVIEWED_APPROVAL_ID -validation-id RUNNING_VALIDATION_ID -symbol BTCUSDT -interval 1 -ticks 120 -poll 1s -timeout 3m
```

The first check is immediate. The delay between subsequent checks is 100ms
to 1m (default 1s), with 1-3600 checks (default 1) and a total timeout of
at most 1h (default 15s). Set a deadline that includes processing time.
A new evaluation needs a new, explicit run ID. There is no background process
or automatic evaluation of the next candle in this mode. For a separate,
dedicated validation see [bounded candle scheduling](paper-schedule.md).

## Read the result

- `Signal.Receipt` identifies the original signal, risk decision and ticket.
  `Signal.Replayed` describes **only** that signal receipt. A resumed lifecycle
  can still advance an existing ticket. NO_TRADE and RISK_REJECTED are terminal
  with zero execution checks.
- `Terminal=false`: the check budget ran out. `WAITING_FOR_ENTRY_BOOK` means
  no later eligible observation yet. `OPEN` means the position is still
  exposed in simulation. No monitoring continues once the process exits.
- `Terminal=true` with `CANCELLED` means the unfilled ticket was withdrawn.
  `SETTLED` includes the close reason, net PnL after fees, equity after the
  event and source IDs. Only the journals are durable; stdout is not the ledger.

Each check takes a validation-scoped cooperative lock, verifies the completed
run and follows its exact ticket and deterministic child IDs. It never picks
another pending ticket. The lock is released before sleeping. Existing
[database fences](paper-account-fence.md), approval, Kill Switch, risk age
and actual modeled entry budget checks remain in force for new fills.

The latest book alone is eligible. A new entry needs an exchange timestamp
strictly after signal completion. Midpoint, observed spread, conservative
slippage and taker fees drive the fill. Stop and target checks use a later
midpoint; execution is modeled at the observed price, not the threshold.
Insufficient band-limited depth fails rather than simulating a full fill.
Missing, stale, future, malformed or overly wide books also fail. The worker
does not reconstruct price crossings between polls, partial fills, exchange
queues or guaranteed liquidity. A failed exit leaves the position open unless
a close already committed.

## Restart

On timeout, output failure or an uncertain write, inspect the journals and
retry **the same profile, run ID, source IDs, scope and configuration**.
Changing the poll budget is allowed. Profile and cost changes conflict with
the frozen configuration. A signal-only receipt cannot be upgraded by
switching on the lifecycle flag.

A committed fill without a position is reconciled from that fill, even after
approval revocation. A committed close without an equity event is accounted
without another quote or re-pricing. Terminal settlement replay preserves
the original event and applies PnL once. The validation must remain RUNNING
for settlement. There is no automatic stale-ticket cancellation or risk
refresh. Inspect unresolved exposure and use the explicit
[cancellation procedure](paper-ticket-cancellation.md) for stale unfilled
tickets. Never switch IDs to work around an uncertain result.

Verification: `go test -count=1 -run TestLifecycle ./cmd/paper-signal`
with `POSTGRES_TEST_DSN` pointing to an isolated disposable test database.
Synthetic scenarios are not evidence of live-data reliability or profit.
