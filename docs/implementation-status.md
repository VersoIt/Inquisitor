# Implementation Status

Scope: the full original Master Technical Specification v2.0, including phases 1-12.
This is a code inventory, not a claim that all phase acceptance checks have passed.
Passing unit tests does not establish deployment readiness or strategy profitability.

## Audited Baseline

The [2026-11-30 specification audit](spec-audit-2026-11-30.md), against code
`3a12f9e`, reviews all 128 implementation/acceptance entries of the original
12-phase roadmap: **72 complete (56.25%), 42 partial, 14 missing**. Partial entries
are not counted as complete. This is checklist closure, not time remaining or a
deployment/profitability percentage. It supersedes unmeasured conversational
40%/60%-remaining estimates. The linked CSV preserves every source line and gap.

The audit also identifies research-semantic gaps not implied by older inventory
wording below: currency expectancy is compared to an R-named threshold; regime
coverage is labeled analysis without per-regime performance; fixed folds lack
train-window parameter selection/stability; entry-time splits do not purge
positions crossing the boundary. Green tests alone do not close these gaps.

The first [audit follow-up](research-expectancy-gate.md) now fixes unit confusion:
configured research/PAPER policies require separate R expectancy with complete
trade coverage, and reject a currency-only or stale gate pass. Legacy results
remain readable, but cannot supply current R authority. Generic fixed-horizon
runs without initial-risk observations remain INCONCLUSIVE. Computing/verifying
those observations and the other research issues remain open; the 72/128 baseline
is unchanged because no entire partial roadmap item is finished by this fix.

The next [R producer slice](research-risk-returns.md) captures modeled executed-entry
stop risk before exit evaluation in new trend replays, verifies each closed trade,
and automatically derives a conservatively rounded per-trade R mean with a ledger
fingerprint. New artifacts are checked end-to-end; legacy artifacts are readable
without retroactive risk invention. Generic fixed-horizon/paper risk sourcing and
the remaining research requirements are still open; no whole audit row is reclassified.

The [temporal partition slice](research-temporal-partitions.md) now excludes trades
closing after train/fold cutoffs from those scores, with separate purged accounting
and current-version admission checks. Fixed-fold boundaries also handle indivisible
windows without misclassification or duration multiplication overflow. Historical
flags remain readable but cannot authorize current PAPER entry on their own.
This is not trained walk-forward, independent per-fold replay or parameter stability;
the historical audit snapshot and its 72/128 count remain unchanged.

The [entry-regime performance slice](research-regime-performance.md) replaces the
coverage-only analysis flag in new fixed-horizon runs with captured entry labels
and reconciled per-regime monetary outcomes. Reports expose counts, costs, win rate,
profit factor and quote expectancy; enabled fold gates use only eligible attributed
trades. Legacy flags do not authorize current PAPER entry. Per-regime R/drawdown,
sample sufficiency and profitable edge remain open, so the historical baseline is
not reclassified as a complete phase-5 acceptance.

The [single-trade dependency guard](research-outlier-robustness.md) now records
versioned full/OOS remove-best diagnostics, with exact cost/count reconciliation
and eligible-fold checks. Configured research and current PAPER require a strictly
positive remainder; missing legacy evidence cannot authorize entry. This covers
the fixed-ledger outlier check, not counterfactual replay, cluster sensitivity,
trained walk-forward or parameter stability. The historical audit remains unchanged.

The first [train-only holding-horizon walk-forward](research-holding-walk-forward.md)
now independently generates all declared candidates inside bounded train windows,
selects by net PnL and replays only the winner on each next test. A read-only CLI
emits the source/settings fingerprints, train scores, test ledgers and gate results.
It cannot rewrite the source or authorize trading. Frozen-source snapshots,
persisted trained-validation evidence, broader strategy parameters and stability
acceptance are still open; phase 5 and the historical audit remain partial.

The [multi-market holding screen](research-holding-screen.md) runs that same
selection and test path on all source symbols for one declared interval. Bounded
workers share a PostgreSQL snapshot and return an ordered, read-only summary.
This adds research throughput capability, not measured production capacity,
independent confirmation, portfolio performance or an approval path. No
historical audit requirement is reclassified.

The [walk-forward snapshot adapter](research-read-snapshot.md) now pins hypotheses,
runs, candles, regimes, trades and orderbooks to one read-only repeatable-read view
for the entire command, including feature assembly. Concurrent updates are isolated;
failed transaction completion emits no JSON report. This closes invocation-level
read consistency, not durable source archiving or full provenance/stability/approval
acceptance. Direct application callers without the adapter remain unattested.

The [train-only holding-grid sensitivity report](research-holding-stability.md)
now exposes neighboring train outcomes, sample counts, declared-grid distances,
isolated positive peaks and selection changes between adjacent eligible windows.
It reuses existing scores without additional test searches or database reads.
This is descriptive evidence, not full stability acceptance or a trading gate;
broader parameters, persisted validation/provenance and approval integration remain
open. No full phase-5 item or historical audit row is reclassified by this slice.

The walk-forward CLI can now [publish a new diagnostic report file](research-report-publication.md)
after snapshot commit, with atomic no-replace visibility, exact-byte SHA256 and
explicit failure receipts. Concurrent writes and output failures do not replace
or delete published evidence. This stores a diagnostic artifact, not a persisted
validation verdict or trusted import; approval integration and full provenance
remain open, and the historical audit is unchanged.

Optional [walk-forward diagnostic journaling](research-holding-journal.md) now
persists exact report bytes with source/settings/hash identity and first-write
timestamps in a separate append-only table. Idempotent/conflicting/concurrent
writes and post-commit output failures are tested. This is an integrity-checked
diagnostic archive, not semantic revalidation or trusted approval evidence;
stability acceptance, full provenance and admission integration remain open.
The historical 72/128 audit is not reclassified by this slice.

The [read-only diagnostic recovery command](research-holding-journal-read.md) now
loads a committed report by ID, verifies its envelope/hash and optional expected
SHA256, and preserves original bytes in stdout or a new file without recalculation.
Its narrow reader works with only journal SELECT access; source changes and later
output failures cannot rewrite evidence. This does not add semantic revalidation,
approval integration, a read-only HTTP API or whole-phase acceptance.

Optional [predeclared holding-stability checks](research-holding-review.md) now
require sampled unit neighbors, exact net-PnL retention, enough windows and a
bounded adjacent-selection change rate. The frozen policy is fingerprinted before
evaluation; `Validation` combines this train-only evidence with existing test-gate
decisions and never treats missing policy/evidence as a pass. Broader stability,
provenance and admission work remain open; the historical audit is unchanged.

Optional [archived review consistency](research-holding-review-consistency.md)
now checks source/settings/plan identity, sample projections, train selection,
test gates/counters, sensitivity and `Validation` against captured summaries and
metrics before export. A rehashed false verdict is not enough to pass. Version v2
now also reconciles captured test rows with their hashes, exact money/counts,
window/holding chronology, frozen quantity and regime/outlier claims. Missing
train-ledger reconstruction, legacy statistic derivation, market
provenance and approval remain outside this check; no whole audit row is reclassified.

New walk-forward CLI reports now freeze the [32-place summary algorithm](research-fixed-summary-statistics.md)
in their settings/hash. Consistency v3 reconstructs complete selected-test
summaries (including derived statistics) from captured trades. Strict
`-require-test-statistics` export rejects legacy unversioned statistics before
publication, while plain/limited export preserves original evidence. Shared
legacy calculation behavior and omission-compatible hashes remain unchanged.
Missing legacy train ledgers, fill/provenance reconstruction and admission integration
remain open; the historical 72/128 audit is not reclassified.

New CLI reports now also [capture every train candidate's ledger](research-holding-train-ledgers.md)
under a fingerprinted version, including unselected/empty/skipped cases. Consistency
v4 reconciles each train ledger's hash, money, chronology and complete statistics
before rebuilding selection/sensitivity/review. Strict `-require-train-ledgers`
rejects missing legacy capture before export. A combined train/test row budget
prevents silent truncation and unbounded row growth. Durable market/feature input
replay, fill/provenance certification and admission integration remain open; no
whole historical audit row is reclassified by this slice.

New CLI reports now freeze a separate [exact modeled-execution version](research-holding-modeled-execution.md).
Price impact/fees use exact decimal arithmetic and return has explicit 32-place
rounding. Consistency v5 reconstructs all captured train/test fills, notional and
return from frozen costs and captured reference prices; strict
`-require-modeled-execution` export refuses missing legacy evidence. Original
unversioned fill/backtest APIs and frozen experiment artifacts remain unchanged.
This does not authenticate market prices, historical fillability, feature causality
or actual exchange fees, and does not add approval/admission authority. The
historical 72/128 audit remains unchanged.

New CLI reports now [archive the complete execution candle series](research-holding-candle-archive.md)
with a scope/data digest through the pinned read snapshot. Consistency v6 binds
all captured train/test reference prices to these persisted entry-open/exit-close
observations; strict `-require-source-candles` export refuses missing legacy
history. Invalid/gapped/unclosed input or detected source-price drift fails with
no partial report. The archive is retained even for skipped/empty evaluations.
This is a durable execution-price slice, not all-source feature/signal replay,
provider authentication or historical fillability. No whole audit row is reclassified.

The [closed-trade activity slice](research-trade-activity.md) now computes holding
and exposure time, realized peak-to-recovery duration, consecutive losses, average
win/loss, extrema, net return and a fees-only gross/net gap in ordinary full-tape
backtests and all holding walk-forward train/test samples. Versioned observations
are validated, persisted in existing JSONB and exposed in JSON/Markdown reports.
Consistency v7 reconstructs present activity from captured rows, including empty
samples, without inventing legacy observations or granting trading permission.
Marked/intratrade risk, Sharpe/Sortino/Calmar, benchmarks and portfolio acceptance
remain open; the historical 72/128 audit is not reclassified by this slice.

The [walk-forward test benchmark](research-holding-benchmark.md) now reports
fixed-quantity buy-and-hold and selected-strategy return, maximum drawdown on
modeled close liquidation values, percentage-point differences and exact fee,
spread and slippage totals. Consistency v8 reconstructs the comparisons from
archived test inputs. This does not cover ordinary backtests, intrabar risk,
funding or portfolio acceptance. No historical audit row is reclassified.

### Phase 12 Follow-up (2026-12-13)

The [read-only dashboard API](dashboard-api.md) addresses the following seven
section 34 checklist entries. This is a scoped follow-up to the original CSV,
not a re-audit of the other 121 entries. The API serves stored observations;
it cannot fill in missing upstream lifecycles.

| Source line | Delivered evidence |
| --- | --- |
| 2360 | Authenticated loopback GET API, read-only snapshots and SELECT-only integration role |
| 2361 | Paginated hypotheses with version and matching last result |
| 2362 | Report index and validated research report by run ID |
| 2363 | PAPER validations/open positions and LIVE submission, account, position and loop state |
| 2364 | Risk decisions and kill-switch history including the current event |
| 2365 | Computed PAPER edge status with explicit scope, blockers and warning reasons; no LIVE verdict |
| 2368 | UI-consumable versioned JSON routes, documented contract and a loopback client test covering all routes |

Evidence: `cmd/dashboard-api`, `internal/app/dashboard`, `internal/edge`,
`internal/storage/postgres/dashboard_test.go` and the existing paper equity
integration fixture. Counting the seven API requirements at their stated scope
adds 7/128 (5.47 percentage points) to the historical checklist. No Phase 10
entry is promoted: LIVE monitoring, drift measures and operational enforcement
are not complete. This is not a deployment or profitability measure.

Delivery priority: finish the original specification in verified vertical slices,
without confusing completed infrastructure with a profitable strategy. Admission
to paper/live remains subject to the original research and safety gates.
`cmd/trend-experiment` replays existing trend entry logic on
spot OHLC candles with modeled protective exits and cost-aware cash sizing.
The fixed plan, limitations and acceptance gates are in
`docs/experiments/trend-spot-btc-1h-v1-plan.md`. Its output is research evidence,
not a persisted PAPER/LIVE approval. The complete specification remains backlog.
The first real-history run is complete: `trend-spot-btc-1h-v1` was REJECTED
(2025 validation: 108 trades, net -71.12 on simulated initial equity 1000).
See `docs/experiments/trend-spot-btc-1h-v1-result.md`; no approval was granted.
Development-only cost/exit/month/holding-time attribution is now reproducible via
`cmd/trend-diagnose`; all partitions reconcile with the original 2024 ledger.
See `docs/experiments/trend-spot-btc-1h-v1-development-diagnostics.md`.
This is diagnostic evidence, not a retuned candidate or new trading permission.

| Phase | Existing implementation | Outstanding work |
| --- | --- | --- |
| 1: Foundation/data | Configuration, Compose PostgreSQL, migrations, Bybit instruments/klines, backfill, validation, gaps, repositories | Recheck acceptance against a clean deployment |
| 2: Realtime | Public streams, persistence, book reconstruction, reconnects, stale-data checks | Sustained operation and fault/recovery acceptance |
| 3: Features/regime | Price/trend/volatility/volume/microstructure/quality features, regime detection and storage | Full feature inventory against specification, derivative inputs, operational acceptance |
| 4: Research/backtest | Hypothesis import, experiments, rule evaluation, cost-aware fixed-horizon backtests, OOS, reports | Full metrics/report inventory and execution-model acceptance beyond fixed horizons |
| 5: Validation | Purged fixed chronological folds, entry-regime monetary breakdown, versioned candidate/rejection gates | Trained walk-forward, parameter stability, per-regime R/drawdown and edge/sample-sufficiency acceptance, full approval lifecycle alignment |
| 6: Strategies/selector | Trade-signal boundary, strategies/selector, durable signal audit, reviewed PAPER binding CLI, linked risk/tickets, DB-backed market/flat-account sources and bounded trend operator with frozen inputs/recovery receipts | Autonomous worker, other operator strategy profiles, exact research-to-code/config provenance and universal admission wiring |
| 7: Risk/Kill Switch | Decimal sizing, versioned PAPER entry-cost reserve with audit evidence, trade limits, market filters, persistent decisions and manual Kill Switch | Audit all automatic Kill Switch triggers and recovery paths; complete execution-model acceptance against specification |
| 8: Paper | Order/fill/position/equity journals, immutable ticket cancellation, costs, settlement, guarded execution, sourced trend operator, managed account fencing and bounded multi-candle scheduling with PAPER risk profiles | Always-on supervision, admission for unmanaged paths, marked open-account context, global portfolio reservations and sustained paper acceptance |
| 9: Live micro | Explicit startup gates, submission journals, Bybit private adapters, reconciliation, operator commands | Complete live lifecycle including partial fills/exits/balance synchronization and acceptance after paper validation |
| 10: Edge/meta | Rolling realized PAPER windows, backtest deltas, warnings and existing selector flags | LIVE comparisons, R/slippage drift, durable checks/actions, automatic disabling and performance-aware selection |
| 11: Portfolio | Risk engine checks supplied exposure/position count; validation-local realized account and flat-inventory reconciliation | Marked/global portfolio calculation, open-risk aggregation, reservations, strategy exposure and allocation constraints |
| 12: Read-only API | Authenticated local API for hypotheses, reports, paper/live state, risk events and scoped PAPER edge status | Future visual UI and additional upstream evidence as other phases mature |

## Strategy Contract

The selector accepts one scoped approval snapshot and chooses a registered strategy
by regime. AuthorizedGenerationService now loads and verifies that snapshot from a
reviewed PAPER binding and current persisted research/paper evidence; it replaces
the caller's snapshot. A caller-provided snapshot is not proof of approval.
Paper approval cannot authorize live mode, and direction, symbol, timeframe,
exchange and category must match. Missing implementations return `NO_TRADE`.

TrendStrategy uses the latest two closed contiguous candles. Trend and volatility
features must belong to the current candle and the same market. An upward trend
requires EMA20 above EMA50, positive MA50 slope, and a bullish close above EMA20.
The close must break the previous high or recover after touching EMA20. Downward
trend rules are symmetric and additionally require shorts to be enabled.
The stop distance is ATR times the configured multiplier; the target uses the
configured R multiple. The initial leverage proposal is one. Risk Engine remains
responsible for quantity, instrument rounding, and final approval.

MeanReversionStrategy only operates in RANGE. It requires an intact prior rolling
range and a closed rebound candle in a configured lower/upper entry zone. The
current quote must still be inside that zone. The target is the range midpoint;
the stop is outside the range by a configured fraction of its width. A minimum
reward/risk threshold rejects entries with insufficient room to the target.
Short proposals require both runtime permission and a compatible hypothesis.

BreakoutStrategy only operates in BREAKOUT_SETUP. It requires prior volatility
compression and a closed candle beyond a configured confirmation margin. Wick-only
breaks, opening gaps beyond the range, sweeps of both boundaries, and excessive
extension return NO_TRADE. The current quote must also confirm the breakout and
remain within the extension limit. Stops sit inside the prior range; targets use
an R multiple. A positive MinVolumeMultiple enables confirmation against the prior
volume moving average; zero disables that optional check.

Both range strategies bind rolling-range features to the previous candle, with
the previous candle's full high/low inside those bounds. Breakout compression and
volume baselines also belong to the previous candle. Missing, incomplete, stale,
future, or differently scoped inputs cannot generate a trade. Compression is a
statistical float and must be finite; all price, volume-threshold and reward/risk
calculations use decimals. Threshold inclusivity is covered by table-driven tests,
alongside price-scale invariance and actual Risk Engine approval/rejection paths
for each strategy and direction.

Freshness uses both observation time and regime candle close, with an inclusive
maximum-age boundary. Recalculating old data cannot make it fresh. This initial
strategy path is intended for evaluation immediately after a candle closes.

Domain strategies have no storage, order submission or worker loop. The application
generation service now persists trade signals and `NO_TRADE` reasons before returning
a usable result. The authorized wrapper loads PAPER approval, and the stored-signal
use case records linked risk evaluations. Signal submission now connects those
evaluations to guarded paper tickets and the existing execution/settlement path.
Strategy parameters and technical triggers are implementation choices to research;
they do not establish an edge and cannot replace validation.

## Signal Journal

Migration 026 adds `strategy_signals`. `GenerationService.GenerateAndRecord` owns
the audit path: generate, verify envelope/context consistency, build an owned
snapshot, persist, then return the signal. Missing dependencies, cancellation,
invalid metadata, storage errors, conflicting IDs or invalid write acknowledgements
return an error with no usable signal. The lower-level generation service does not
grant approval; the authorized wrapper supplies its verified database snapshot.

Each record contains mode, market scope, hypothesis version, reason, evaluation
time, observation time, persistence time, exact decimal trade fields (if any),
and the feature evidence consumed by the strategies. Evidence uses string values
so a rejected NaN/Inf input can be logged. Invalid observation times may be retained
for NO_TRADE; trade proposals require consistent, valid observation timestamps.
Invalid envelope identity or mode is an invocation error rather than a stored signal.

An evaluation ID and its input/time must stay stable on retry. Identical content
returns Skipped; changed content returns ErrSignalConflict. Only the persistence
time may differ on a retry, and the first stored time remains unchanged. Audit
timestamps use UTC at PostgreSQL microsecond precision; monetary values remain
exact. Concurrent identical writes produce one row; concurrent conflicting writes
cannot overwrite it. Repository methods expose inserts and bounded filtered reads,
with no update method.

PostgreSQL integration tests cover migrations, decimal/JSON round trips, unchanged
first-write time, conflict detection, concurrency, selector-to-journal orchestration,
query boundaries, and rejection of malformed raw rows by database constraints.
This journal does not yet enforce that every existing risk-intent caller uses a
stored signal, and it does not establish approval or authorize execution.

## Paper Authorization

Migration 027 stores an explicit operator-reviewed binding between a strategy
family, hypothesis name/version/content hash, research run, RUNNING paper validation,
symbol and interval. The original review and grant time remain immutable; revocation
records reviewer, reason and time. Repeating the original grant cannot undo revocation.
The grant repository accepts exact retries; a grant with changed content conflicts.
The application stamps grants with its clock, so a later grant attempt with the same
ID is a new payload, not a replacement. Revocation retries preserve the first time
when reviewer/reason are unchanged; a conflicting revocation is rejected.

Evidence reads use one read-only REPEATABLE READ transaction. Every resolution
reloads all four sources: hypothesis, run, result and paper validation. Checks include
raw-YAML/parsed-spec agreement, exact hash and identity linkage, market scope,
strategy-family compatibility, chronology, completed CANDIDATE status, current
conservative research gates, all walk-forward folds passing, positive out-of-sample
PnL, sufficient out-of-sample profit factor, and bounded out-of-sample drawdown.
The hypothesis minimum trade count can tighten the configured policy. Revocation,
changed source content/results, or a stopped paper validation deny authorization.

Authorized generation ignores the caller's ApprovalSnapshot. It records the grant,
validation and run IDs plus the hypothesis hash in signal evidence. A source failure
or unavailable approval returns an error before invoking the generator or writing
a signal. No LIVE authorization is implemented in this path. Hypothesis YAML remains
a DRAFT research specification; the separate reviewed binding is the PAPER authority.

This binding permits controlled paper validation of a named implementation. Existing
research runs do not yet identify the precise strategy code/configuration, so the
binding does not establish that those exact implementations were backtested. Exact
strategy/config provenance remains necessary before broader automation/live approval.
Authorization is a snapshot, not an order reservation; eventual risk/execution
orchestration must recheck current authorization and runtime state at its boundary.

`cmd/paper-approval` now exposes reviewed grant, stored-record display and revoke
operations. Grant requires explicit review confirmation and the same conservative
policy mapping as the paper entry guard; it does not enable trading. Revocation
has an independent application use case with a narrow write-only port. CLI
show/revoke read the database DSN from ENV without requiring full application
configuration or research-policy construction. The PostgreSQL command test verifies
grant-to-revocation against actual repositories. See
`docs/paper-approval-operator.md`; generation/submission automation remains open.

## Stored-Signal Risk Evaluation

Migration 028 links one stored PAPER trade signal to one risk decision and the
reviewed approval used for evaluation. Intent/decision IDs are deterministic from
the signal ID, independent of the grant, so rebinding cannot create another risk
decision for the same signal. The source link and central `risk_decisions` audit
are written in one transaction. Foreign-key failure rolls back both; a per-signal
transaction advisory lock serializes concurrent persistence. No ticket is created.

`PaperRiskService.EvaluateStoredSignal` loads the journaled signal and resolves
approval again against current persisted evidence. Hypothesis/version, strategy,
market, regime, grant/validation/run IDs and content hash must agree. NO_TRADE,
LIVE, missing provenance, changed regimes, future records and unavailable approval
fail closed. Hypothesis approval flags and risk/confidence caps are replaced from
the resolved approval, never trusted from the old signal. The persistent kill
switch is mandatory and cannot clear a caller's active stop. A lower current
regime confidence also lowers the risk intent's confidence; it cannot retain an
obsolete higher score from signal generation.

The pure Risk Engine sizes the proposal against supplied account, instrument,
liquidity, spread/slippage and runtime snapshots. Both approvals and risk rejections
are journaled, including their input context, exact risk-policy snapshot and
individual checks. The stored outcome must be reproducible by the pure Risk Engine
from that context and policy, not merely syntactically valid. Effective data
time cannot be newer than the signal observation or regime candle close. Missing
and future quote times remain invalid rather than being hidden by that bound.
Audit timestamps use UTC microsecond precision and monetary values stay decimal.

An equivalent retry returns the original timestamps with `Replayed=true`, without
recomputing risk. A changed request or concurrent changed outcome conflicts;
neither overwrites the first result. Approval and kill-switch availability are
checked even before replay. Read/write errors, corrupt rows or inconsistent write
acknowledgements return no usable evaluation. SQL mocks cover failure boundaries;
PostgreSQL tests cover authorized selector/trend generation through linked risk
evaluation, round trips, rollback, concurrency, conflicts and revocation.

This is historical evaluation evidence, not an execution permit, reservation,
autonomous trading loop or portfolio-state calculation. Account/market/regime
snapshots still come from the caller; the numeric policy is recorded, but an exact
strategy/Risk Engine code version is not. The ticket boundary below now checks
freshness and authorization; autonomous context sourcing and prevention of
overcommitted portfolio exposure remain outstanding. No LIVE path is enabled.

## Signal-Backed Paper Entries

`PaperSignalSubmissionService.Submit` evaluates a persisted signal and creates a
deterministically identified ticket only for an approved, still-fresh calculation
and a matching current approval. Rejected risk decisions remain journaled without
a ticket. Existing unique decision/ticket constraints prevent duplicate tickets;
concurrent inserts or ambiguous write failures can be recovered only by reading an
exact matching persisted ticket. A historical ticket retry preserves its first
creation time, but does not authorize a new fill.

Ticket reads project source signal/approval IDs from migration 028's immutable
decision linkage. The caller cannot strip that provenance by choosing another
ticket ID. All new source-backed fills through the paper service require an entry
authorization adapter. `cmd/paper-execute` wires it from the current configuration;
missing/invalid authorization fails closed for these entries without removing
read/exit capabilities. Legacy manually sourced tickets retain their old path.

The guard reloads current approval evidence, checks every ticket field against
the risk result, requires unchanged risk policy and trading enabled, rejects stale
calculations and future/backdated invocation tricks, and bounds actual spread,
slippage and stop-loss distance plus entry fee against the original trade budget.
Insufficient rounding headroom rejects the fill rather than silently increasing
risk. This does not yet reserve future exit fees or model stop-execution gaps;
cost-aware proposal sizing remains necessary to avoid avoidable rejected entries.

The mandatory persistent kill-switch check remains in the paper fill service.
The PostgreSQL fill INSERT also locks the linked approval/validation rows and
requires an unrevoked grant and RUNNING validation. A revocation that commits
before the INSERT's authorization lock cannot be bypassed using an earlier
application check. This final SQL guard is not a replacement for the full
application evidence/policy checks.

Recovery of an already persisted identical fill is not new exposure and does not
require renewed entry authorization. Fill and open-position retries now preserve
their original recorded-at times even when retried later. Changed execution
payloads still conflict. Exits/accounting are not blocked by strategy revocation.

Position-close retries also preserve their first recorded-at time. Close and
equity writes use UTC microsecond journal precision, preventing nanosecond inputs
from conflicting after a PostgreSQL round trip. Settlement can resume after a
committed close without accounting, or a committed equity event with a lost
acknowledgement. An existing event must match its source close's identity, market,
PnL, fees and occurrence time before it is replayed. Changed payloads still fail;
close/accounting continue to require RUNNING validation. See
`docs/paper-settlement-recovery.md` for the tested contract and remaining limits.

Table-driven tests cover admission/authorization failures, decimal budget and age
boundaries, both directions, ambiguous writes, and recovery. A PostgreSQL test
exercises real authorized trend generation, risk evaluation, concurrent ticket
submission, rejected costly fills, guarded fill/open, revocation before INSERT,
late recovery, close and equity accounting. It is a deterministic simulated
lifecycle, not a sustained autonomous market-data deployment test. Account/regime
snapshots still come from callers, portfolio-wide reservations are not implemented,
and the signal-cycle operator CLI/worker remains to be added; reviewed grants
are now managed through the separate operator CLI described above.

## Bounded Paper Signal Cycle

`PaperSignalCycleService.Run` now connects current Kill Switch inspection,
authorized signal generation/journaling and stored-signal risk/ticket submission.
It processes one supplied observation, using one regime/runtime snapshot for both
generation and risk. `NO_TRADE` stops before risk; a journaled risk rejection stops
before ticket creation. `TICKET_RECORDED` means persistence, not fill authorization.

Each stage retains its existing immutable/idempotent journal contract. Errors and
cancellation return no usable cycle result despite possible partial commits;
identical retries recover committed stages. Tests cover failures before/after
writes, changed retries, late historical replay and safety changes between stages.
The PostgreSQL lifecycle now tests fresh/replayed cycle persistence and abstention
alongside its guarded execution/settlement checks. See `docs/paper-signal-cycle.md`.
The bounded sourced trend operator now wraps this cycle; always-on supervision,
portfolio reservations and LIVE permission remain outside it.

## Paper Account Source

`AccountSnapshotService` and `cmd/paper-account` now derive validation-local account
facts from one read-only REPEATABLE READ database snapshot. Source balances are not
CLI inputs. Equity events are reconciled with their closes and complete sequence;
inventory checks catch pending tickets, unopened fills, active positions and
unaccounted closes. Future/corrupt/partial reads fail rather than producing balance.

A RUNNING, positive-equity, fully flat ledger exposes risk account fields: realized
equity/peak, UTC day/week start balances, conservative gross realized loss budgets
and losing streak. An exposed/blocked ledger omits `Account` entirely. This does
not yet calculate marked equity or correlated exposure for active positions, combine
capital across validations, reserve risk, or make a snapshot an entry permit.
The PostgreSQL signal-cycle integration now sources its initial account through
this service. The bounded trend CLI now uses it too; autonomous workers and
universal admission remain open. See `docs/paper-account.md` for source limits.

## Paper Market Source

`PaperMarketService` and `cmd/paper-market` read 256 closed candles, the corresponding
latest regime, latest book and instrument in one read-only REPEATABLE READ snapshot.
Features are recomputed causally with explicit configs; prior range/compression/
volume cannot consume the current candle. Top/spread and sorted unique book levels
are checked; liquidity uses the weaker side inside a bounded mid-price band.
Stale, future, foreign, malformed, oversized or incomplete sources fail closed,
without newest-row fallback or refreshing input age via calculation time.

The PostgreSQL integration now connects both real sources through authorized
generation, stored-signal risk and idempotent paper-ticket creation without fills.
The new bounded trend operator persists these inputs, but universal admission,
reservations, exact regime/strategy provenance and marked open/global account
state remain open. See `docs/paper-market.md` for source limits.

## Sourced Trend Operator

Migration 029 and `cmd/paper-signal` add one explicitly armed, validation-scoped
trend evaluation. The operator sources market/account facts itself, verifies
current binding, freezes checksummed inputs before any signal write, and journals
a stable receipt after the existing signal/risk/ticket path. A cooperative
transaction advisory lock serializes its runs across all validation symbols.
Completed retries return historical receipts only; unfinished retries cannot
refresh their inputs, policy or account, except to recover their own unique
unfilled ticket. Other pending/exposed/changed inventory is refused.

Database-backed CLI tests verify ordinary/disabled/stopped runs, current research
gates, revoked/missing bindings, stale data, blocked account, interrupted ticket/
completion writes, late recovery and no fills. Always-on supervision, other strategy
profiles, unmanaged admission, marked/global portfolios and
exact research provenance remain open. See `docs/paper-signal-runner.md`.

## Single-Signal PAPER Lifecycle

The opt-in [lifecycle profile](paper-signal-lifecycle.md) joins one reviewed
sourced trend signal to a guarded simulated fill, position monitoring,
stop/target exit and realized accounting. Tests use synthetic data, including
failure after fill and after close, restart, revocation and terminal replay.
Migration 033 checks exact decimal entry and exit fees without division.
This is bounded orchestration, not a continuous scheduler, an approval grant,
or sustained acceptance on live observations. The historical audit is unchanged.

## Scheduled Trend PAPER

The [bounded scheduler](paper-schedule.md) admits successive fresh closed
candles for one dedicated validation and market, prioritizing unfinished work
from the journal. PAPER-only quarter, half and base profiles scale the
configured risk cap without increasing it. Synthetic tests cover actual
quantities, repeated polls, profile conflicts, restart and interrupted settlement.
No sustained acceptance, automatic strategy approval or historical audit
reclassification is implied.

## Managed Paper Account Fencing

Migration 030 versions validation-local accounts inside the same snapshot used by
the account reader. Database triggers serialize journal writes and advance revision
only for actual committed changes. Run freezing and ticket creation must match
that revision; managed fills require a completed run and only its own ticket's
revision delta. Legacy/manual admission cannot bypass managed run linkage. Exit
tracking/accounting remain available after revocation, with idempotent retries.

PostgreSQL tests cover admission races without advisory locks, competing legacy
writers, rollback/no-op retries, cross-search_path writes, managed fill checks,
costed lifecycle recovery and pre-fencing completed-receipt compatibility. This
is not global capital reservation, marked portfolio accounting
or atomic fencing of every Kill Switch transition. Pre-fencing partial inputs
need reconciliation. See `docs/paper-account-fence.md` for the exact scope.

## Paper Entry Cost Reserve

Configured PAPER policies now use `entry-cost-reserve-v1`: budget covers reference
stop distance plus policy-capped entry spread/slippage and the worst configured
entry fee before exact whole-lot rounding. Typed sizing evidence is persisted
inside existing risk checks and validated during paper replay. Min-notional and
exposure checks use conservative price envelopes. Old nil-model policies retain
their original replay semantics; changed policy cannot refresh an old entry permit.

The DB-backed managed lifecycle now fills the normal fine-step quantity without
the earlier coarse-lot headroom fixture. LONG/SHORT cost-corner, exact-boundary,
tiny-value, invariance, ownership and corruption tests cover the new model. Exit
costs, gaps, price drift, actual unmodeled fees, global allocation and sustained
paper acceptance remain separate work. See `docs/paper-entry-cost-sizing.md`.

## Paper Ticket Cancellation

Migration 031 adds immutable, scoped cancellation for unfilled tickets and the
explicitly armed `cmd/paper-cancel`. The application use case remains available
without trading/research config; database guards serialize it against fills and
advance revision once per actual event. Pending scans exclude cancellations before
LIMIT, account inventory reconciles them without balance changes, and stopped
validations do not regain permission. Old inputs/receipts remain historical;
cancelled partial runs cannot automatically resume.

Database-backed tests cover fill/cancel races, exact/conflicting concurrent retries,
rollback, immutable raw writes, schema binding, stopped/revoked state and fresh
admission after cancellation. CLI tests recover a committed cancellation after
output failure. Prepared-run abandonment without a ticket, autonomous orchestration,
global/marked accounting and sustained paper acceptance remain open. See
`docs/paper-ticket-cancellation.md`.
