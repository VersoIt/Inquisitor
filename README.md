# Inquisitor

Inquisitor is being built as a research-first crypto quant platform, not as a money-printing bot. The system should collect clean market data, test hypotheses honestly, reject weak ideas, and keep live trading disabled unless strict validation gates have been passed.

## Immediate Priority

Complete the original platform specification in tested vertical slices, while
keeping implementation readiness separate from strategy profitability. Remaining
work is tracked in [implementation status](docs/implementation-status.md); no
completed module can substitute for a validated edge or authorize live trading.

The first frozen
[experiment plan](docs/experiments/trend-spot-btc-1h-v1-plan.md) runs the existing
trend entry logic against public BTCUSDT spot hourly candles with next-open
execution, modeled stops, fees/spread/slippage, untouched-by-tuning 2025 validation,
four chronological blocks and doubled-cost stress. This is an OHLC-only research
model, not the full production regime/risk pipeline or live-trading approval.

```powershell
go run ./cmd/trend-experiment -download
```

No exchange keys, account access or database are required. Immutable candles and
the full report are written under `tmp/experiments/`; reports must never be
overwritten to hide an unsuccessful run. The full specification remains backlog,
not a claim that a profitable strategy already exists.

First measured result: [the frozen v1 candidate was rejected](docs/experiments/trend-spot-btc-1h-v1-result.md).
Its 2025 validation returned -7.11% in the model after costs; no trading approval
was issued and the thresholds were not loosened.

[Development-only diagnostics](docs/experiments/trend-spot-btc-1h-v1-development-diagnostics.md)
reconcile the frozen 2024 ledger into price movement, execution impact and fees,
without tuning or using validation trades. Run offline with `go run ./cmd/trend-diagnose`.

Paper settlement now preserves first-write audit times across delayed retries
and verifies accounting events against their source close. See the
[recovery contract](docs/paper-settlement-recovery.md) for tested failures and limits.

Reviewed PAPER bindings can now be granted, displayed and revoked through
`cmd/paper-approval`. See the [operator commands](docs/paper-approval-operator.md).
These commands do not start trading or approve the rejected experiment.

A bounded [paper signal cycle](docs/paper-signal-cycle.md) now connects authorized
signal journaling, risk evaluation and paper-ticket persistence at the application
layer. It does not fill orders; the bounded operator path is described below.

`cmd/paper-account` now [inspects a reconciled paper account](docs/paper-account.md)
from persisted journals. Risk-account fields are supplied only for a RUNNING,
fully flat ledger; open/pending or inconsistent state cannot become a fake balance.
Use [offline risk stress](docs/paper-risk-stress.md) to compare five hypothetical
sizes on the same settled trades, with doubled fees and best-trade removal.

`cmd/paper-market` now [inspects sourced paper market data](docs/paper-market.md)
from a coherent database snapshot, recomputing causal features and band-limited
book liquidity. It rejects stale/corrupt sources and does not start trading.

`cmd/paper-signal` now [runs one explicitly armed trend paper evaluation](docs/paper-signal-runner.md)
from these sources, with frozen inputs, a validation-wide cooperative lock and
recoverable receipts. By default it stops at the ticket. The opt-in
[single-signal lifecycle](docs/paper-signal-lifecycle.md) can monitor the same
ticket through a simulated fill, protective exit and equity accounting. Neither
mode places exchange orders. [Database account fencing](docs/paper-account-fence.md) now also
protects managed run/ticket/fill boundaries from stale accounts and legacy bypass.
The [bounded candle scheduler](docs/paper-schedule.md) can resume a dedicated
trend validation and process successive fresh candles with a fixed PAPER risk
cap. Always-on deployment and global portfolio admission remain open.

Configured PAPER risk now [reserves modeled entry costs during sizing](docs/paper-entry-cost-sizing.md)
before rounding to whole lots. Audit evidence records the version and reserve;
actual fill guards remain in force and historical decisions remain replayable.

`cmd/paper-cancel` now [cancels one unfilled paper ticket](docs/paper-ticket-cancellation.md)
with immutable operator audit and a database fill/cancel fence. Cancellation releases
pending inventory, not permission or money, and never sends an exchange request.

Configured research/PAPER admission now [keeps R expectancy separate from money](docs/research-expectancy-gate.md).
Currency-only or incomplete R evidence cannot pass `min_expectancy_r`; generic
fixed-horizon runs remain INCONCLUSIVE until actual initial-risk data is available.
New trend experiment reports now [capture entry-time risk and calculate R](docs/research-risk-returns.md)
from verified modeled fills, without rewriting the frozen rejected experiment.

Fixed-horizon research now [purges cross-boundary outcomes from train and fold scores](docs/research-temporal-partitions.md),
with separately reconciled PnL/fees and versioned admission evidence. Legacy OOS
flags alone cannot authorize current PAPER entry; trained walk-forward remains open.

Fixed-horizon results now [attribute outcomes to each entry's market regime](docs/research-regime-performance.md),
with reconciled trade counts, PnL/fees and descriptive performance statistics.
Coverage alone no longer passes regime analysis; profitable regime edge is not implied.

Configured research/PAPER now [rejects single-trade dependency](docs/research-outlier-robustness.md):
the full ledger, required OOS and enabled test folds must remain net-profitable
after removing their best net outcome. This is a fixed-ledger diagnostic, not a replay.

`cmd/research-walk-forward` now [selects holding horizons on train and independently replays the next test](docs/research-holding-walk-forward.md).
Its bounded read-only report cannot grant trading permission or replace the
remaining frozen-source, stability and persisted trained-validation requirements.

Use [multi-market screening](docs/research-holding-screen.md) to replay every
symbol in a run on one declared interval. It shares a consistent read view across
bounded workers and reports skipped and inconclusive markets alongside evaluated ones.

That command now [pins all six research/feature sources to one read-only PostgreSQL snapshot](docs/research-read-snapshot.md),
so updates during a replay cannot mix its input views. This is invocation-level
consistency, not a permanent dataset archive or new trading authorization.

Walk-forward reports now [describe train-only holding-grid sensitivity](docs/research-holding-stability.md),
including neighboring outcomes, sparse-grid distances, isolated positive peaks
and parameter changes across adjacent windows. This reuses existing train scores;
it is not a stability acceptance gate and cannot authorize PAPER/LIVE trading.

Optional `-report-path` now [publishes a complete walk-forward report to a new file](docs/research-report-publication.md)
after snapshot commit, with no overwrite and an exact-byte SHA256 receipt on
stderr. Stored diagnostics are not trusted imports or trading approvals.

Explicit `-diagnostic-id` can now [record the same bytes in an append-only diagnostic journal](docs/research-holding-journal.md)
after snapshot commit. Exact retries preserve first-write evidence; conflicting
reuse fails. This never updates research outcomes or grants PAPER/LIVE authority.

`cmd/research-walk-forward-report` now [recovers an archived report by ID](docs/research-holding-journal-read.md),
preserving exact bytes and optionally pinning the original SHA256. It needs only
journal SELECT access and never reruns a strategy or changes trading permissions.

Explicit `-stability-policy` now [checks sampled holding neighbors and parameter changes](docs/research-holding-review.md)
under frozen operator thresholds. New `Validation` distinguishes passed, failed
and incomplete scoped checks without changing selection or granting approval.

Archived reports can now be checked with `-verify-review` for
[internal review consistency](docs/research-holding-review-consistency.md),
rebuilding selection/gates from captured summaries and metrics before export.
Version v2 also reconciles test-trade hashes, exact money/counts, chronology and
regime/outlier attribution against the captured test rows.
New CLI reports now freeze a [reproducible summary algorithm](docs/research-fixed-summary-statistics.md).
Verification v3 rebuilds complete test summaries; `-require-test-statistics`
rejects legacy unversioned statistics instead of implying they were recalculated.
New CLI reports also [capture every train candidate's ledger](docs/research-holding-train-ledgers.md).
Verification v4 checks these before rebuilding train selection and review;
`-require-train-ledgers` rejects archives with no captured train evidence.
New reports also freeze an [exact execution-cost model](docs/research-holding-modeled-execution.md).
Verification v5 reconstructs captured train/test fills and returns from reference
prices/settings; `-require-modeled-execution` rejects legacy missing evidence.
This is model reconciliation, not proof that historical fills were achievable.
New CLI reports also [archive their complete execution candle series](docs/research-holding-candle-archive.md)
from the same read snapshot. Verification v6 checks all train/test price references
against those retained candles; `-require-source-candles` rejects missing legacy inputs.
This does not independently replay features or authenticate provider prices.
This does not certify their data provenance or enable trading.

New backtests and holding walk-forward samples now include
[closed-trade activity metrics](docs/research-trade-activity.md): holding/exposure
time, realized drawdown duration, losing streak, average win/loss, best/worst and
net return. JSON/Markdown and PostgreSQL retain the versioned observations.
Consistency v7 reconstructs present activity from captured train/test rows and
reports `activity_samples`; legacy missing observations are not invented.
These are descriptive closed-trade statistics, not marked-equity risk or approval.

New walk-forward CLI reports [compare each selected test against buy and hold](docs/research-holding-benchmark.md)
at equal fixed quantity. The comparison includes candle-close drawdowns, net
returns and separate fee, spread and slippage totals. Verification v8 rebuilds
both paths from archived candles and test trades before verified export.

The opt-in [local dashboard API](docs/dashboard-api.md) exposes 12 authenticated
GET routes for hypotheses, reports, PAPER/LIVE journals, risk events and rolling
PAPER diagnostics. It is disabled by default and has no trading endpoints.

## Current Scope

This repository has progressed from the Phase 1 market-data foundation through research and paper-validation lifecycle slices, and has started the Phase 7 risk boundary:

- Go module and baseline package layout.
- Docker Compose PostgreSQL service.
- YAML config loader with strict environment expansion.
- JSON structured logger.
- Internal market-data domain models.
- Public exchange market-data interface boundary.
- Bybit V5 public REST adapter for server time, instruments info, and klines.
- PostgreSQL candle repository adapter.
- PostgreSQL instrument repository adapter.
- PostgreSQL data quality event repository adapter.
- PostgreSQL public trade and orderbook snapshot repository adapters.
- Checksum-protected SQL migration runner and CLI command.
- Candle backfill application service and CLI command.
- Candle validation.
- Instrument validation.
- Candle gap detection.
- Initial PostgreSQL migrations for `instruments` and `candles`.
- Table-driven tests for config, migration loading, instrument validation, candle validation, gap detection, Bybit mapping, and backfill orchestration.
- Bybit V5 public WebSocket topic builders, client wrapper, and message parsers for klines, tickers, public trades, and orderbooks.
- Realtime topic orchestration for safe public stream subscriptions.
- Smoke-only realtime collector command that reads public WebSocket messages without writing to storage or trading.
- Realtime orderbook freshness, spread, and validity checks that emit data quality events.
- Realtime application service that persists klines, public trades, and valid orderbook snapshots while recording quality events.
- Local orderbook reconstruction from Bybit snapshot/delta messages, including atomic invalid-delta rejection.
- Collector persistence mode, bounded reconnects, heartbeat pings, read staleness timeouts, and orderbook resubscribe requests after invalid local book state.
- Initial Phase 3 price feature engine for closed contiguous candles with return, rolling range, and candle-shape features.
- Initial Phase 3 trend feature engine with MA/EMA, ADX, moving-average slope, and higher/lower high/low structure counts.
- Initial Phase 3 volatility feature engine with ATR, rolling log-return volatility, volatility z-score, Bollinger bands, and compression score.
- Initial Phase 3 volume feature engine with volume moving average, volume z-score, volume change, and turnover change.
- Initial Phase 3 microstructure feature engine with spread, top-N orderbook liquidity, orderbook imbalance, and trade aggressor imbalance.
- Initial Phase 3 data-quality feature engine with freshness, missing-candle count, runtime health flags, and feature completeness score.
- Initial Phase 3 application feature assembly service that loads candles, public trades, and orderbook snapshots, computes a complete feature set, and surfaces degraded data quality without making trading decisions.
- Initial Phase 3 deterministic regime detector and application classification service with explicit NO_TRADE fallback for low confidence, bad data, incomplete features, and volatility spikes.
- Initial Phase 3 regime state persistence with PostgreSQL migration, domain repository boundary, idempotent upsert adapter, and table-driven SQL tests.
- Initial Phase 3 regime classification command that computes and stores feature-derived regimes over persisted market data without strategy execution.
- Initial Phase 3 historical regime backfill that walks candle close times with sliding feature windows and per-candle data-quality observation time.
- Initial Phase 4 hypothesis YAML format with strict import validation, explicit research gates, regime gating, conservative risk/cost requirements, CLI validation/import command, PostgreSQL persistence, and table-driven tests.
- Initial Phase 4 research-run scheduling with a domain orchestration model, PostgreSQL persistence, CLI command, and no strategy execution.
- Initial Phase 4 research-result recording scaffold with conservative result validation, atomic run-status updates, PostgreSQL persistence, CLI command, and no strategy execution.
- Initial Phase 4 dry-run research preflight over persisted regime states, with coverage metrics and automatic result recording, still without strategy execution.
- Initial Phase 4 hypothesis rule evaluation over persisted regimes and recalculated feature snapshots, with signal-rule metrics and automatic result recording, still without trade execution or PnL.
- Initial Phase 4 cost-aware backtest domain math for conservative round trips, maker/taker fees, spread/slippage price impact, net PnL, profit factor, expectancy, win rate, and max drawdown.
- Initial Phase 4 fixed-horizon research backtest over rule matches, with explicit holding-period candles, fixed research quantity, cost-aware metrics, overlap prevention, and automatic result recording; still without risk-engine sizing, paper execution, or live trading.
- Initial Phase 4 explicit out-of-sample split metrics for fixed-horizon research backtests, including separate in-sample and out-of-sample trade counts, net PnL, profit factor, and drawdown.
- Initial Phase 4 JSON/Markdown research report artifacts for fixed-horizon backtests, with stable run metadata, decision status, metrics, validation reasons, and safety gaps.
- Initial Phase 4 conservative research gate evaluation for fixed-horizon backtests, using configured minimum trades, profit factor, expectancy, max drawdown, out-of-sample, walk-forward, regime-analysis, and cost-inclusion requirements.
- Initial Phase 4 fixed chronological walk-forward fold validation for research backtests, with per-fold conservative gate checks and explicit passed/failed fold counts.
- Initial Phase 4 candidate/rejection decisions for completed fixed-horizon validation: incomplete validation remains `INCONCLUSIVE`, completed failed gates become `REJECTED`, and completed passed gates become `CANDIDATE`; still without live trading.
- Initial Phase 4 paper-validation readiness guard and optional validation record persistence that allows paper-mode progression only for completed `CANDIDATE` research results with conservative paper simulation settings and live trading disabled.
- Initial Phase 4 paper-validation trade journal domain and PostgreSQL persistence for simulated round trips, conservative fill prices, fees, net PnL, and equity tracking; still without order placement or live trading.
- Initial Phase 4 paper simulation journal command that generates fixed-horizon round trips from persisted hypotheses, regime states, feature inputs, and candles, then writes them behind a persisted candidate-only validation record.
- Optional strict JSON paper-simulation input for deterministic manual scenarios, with the same conservative costs, candidate guard, and journal-conflict protection as generated simulations.
- Paper-validation lifecycle transitions with optimistic status guards, a real minimum-day boundary, explicit cancellation reasons, and a hard separation between offline simulation journals and fresh live-paper periods.
- Deterministic UTC daily paper-performance aggregation with equity-continuity validation and idempotent PostgreSQL snapshots for PnL, fees, expectancy, win rate, profit factor, and drawdown.
- Initial Phase 7 fail-closed trade Risk Engine with exact decimal position sizing, all 26 specified safety checks, configuration-to-policy mapping, and application orchestration; it does not place orders.
- Durable Phase 7 risk-decision audit records with executable intent snapshots and persistent Kill Switch events/state, with fail-closed application orchestration and append-only PostgreSQL storage; it still does not place orders.
- Initial Phase 7 immutable paper order tickets generated only from approved PAPER risk decisions during a RUNNING paper validation period; tickets are persisted but never sent to an exchange.
- Initial Phase 7 immutable paper order fill journal that records one conservative entry fill per ticket with copied ticket identity, exact fee/notional math, idempotent persistence, and PostgreSQL constraints.
- Initial Phase 7 paper open-position ledger that turns a ticket/fill pair into one tracked open position, preserving planned risk while computing actual open risk from the executed entry price.
- Initial Phase 7 immutable paper position close journal that closes one open position, computes realized gross/net PnL, fees, and return, and prevents duplicate closes for the same position.
- Initial Phase 7 paper equity event ledger that accounts each position close exactly once, advances validation equity with sequence continuity, and enforces equity math in domain code and PostgreSQL.
- Initial Phase 7 equity-ledger performance report that summarizes live-paper accounting events and can persist UTC daily snapshots from the close/equity journal.
- Initial Phase 7 paper position settlement use case that safely chains position close recording and equity accounting, allowing retries to continue after a close was already persisted.
- Initial Phase 7 conservative paper market execution helpers that derive simulated entry/exit fills from mid price plus fee/spread/slippage assumptions before recording fills or settlements.
- Initial Phase 7 automated paper entry/exit reconciliation, bounded execution-cycle CLI, app-layer explicit-scope guard, locked preflight guard, active Kill Switch entry guard, and Docker-backed smoke script that selects pending tickets/open positions, derives fresh orderbook mid prices, records conservative entry fills, opens paper positions, verifies duplicate-entry prevention, and settles triggered stop-loss/take-profit exits without sending exchange orders.
- Initial Phase 7 strategy trade-signal boundary that canonicalizes hypothesis-backed strategy signals, validates side-specific stop/take-profit geometry, snapshots hypothesis risk limits, and converts valid signals into `risk.TradeIntent` values without sizing or placing orders.
- Phase 6 strategy interface, explicit `NoTradeStrategy`, regime-based selector, and deterministic TrendStrategy, MeanReversionStrategy, and BreakoutStrategy implementations. Trend entries use closed-candle breakouts/pullbacks and ATR stops; range entries target the midpoint with stops outside the prior range; compression breakouts use confirmed closes, bounded extension, optional volume confirmation, and stops inside the prior range. All proposed prices use decimals. Selection checks mode-bound approval snapshots, hypothesis direction/scope, enabled state, edge-decay flag, confidence, timestamps, and Kill Switch before invoking a strategy.
- Initial Phase 7 live order submission boundary for approved LIVE risk decisions only, with deterministic client order IDs, durable pre-exchange journaling, exchange acknowledgement journaling, and duplicate-decision prevention.
- Bybit V5 private order-create adapter with HMAC signing, config-driven REST base URL, internal live-domain mapping, and tests that never place real orders.
- Live startup preflight use case and CLI that checks explicit live config, env confirmation, API credential presence, dedicated subaccount confirmation, withdrawal-disabled policy, initial-capital cap, inactive Kill Switch, fresh `UNIFIED` wallet-balance readiness, and fresh flat live positions for configured symbols before live startup, while persisting account and position readiness snapshots for audit.
- Armed live-submit CLI that refuses to send unless `-execute=true` is provided, reruns live startup preflight including fresh account-readiness and flat-position checks with durable audit snapshots, loads a persisted approved LIVE risk decision from PostgreSQL, records the submission before exchange I/O, submits through the exchange adapter, immediately reconciles the submitted order status by deterministic client order ID, and persists the status snapshot.
- Bybit V5 private wallet-balance adapter with HMAC-signed read-back of `UNIFIED` account equity, available balance, margin usage, coin-level liabilities, and collateral details for fail-closed live startup checks.
- Bybit V5 private position-list adapter with HMAC-signed read-back of live position snapshots by symbol, including flat-position handling and fail-closed detection of non-unique hedge-mode rows.
- App-layer live position reconciliation that compares exchange position size with submitted order executed quantity, persists durable position snapshots, and fails closed on unexpected flat/open/side/size mismatches.
- App-layer bounded live-loop orchestration guard that runs live startup preflight before the first iteration, enforces explicit max-iteration/runtime/iteration-timeout limits, checks the Kill Switch before every iteration, and exposes operator-visible stop reasons without creating signals or placing orders by itself.
- Operator-facing live-health CLI that runs the bounded live-loop guard with a no-op iteration, persists the same account/position preflight audit snapshots, reports health/stop reasons, and still cannot create signals or place orders.
- App-layer persisted LIVE decision loop iteration runner that can process one explicitly selected approved risk decision through the existing submit, order-status reconciliation, and position reconciliation pipeline, then requests bounded-loop stop.
- Explicitly armed live-loop CLI that refuses to run unless `-execute=true` is provided, reruns bounded startup preflight, checks the Kill Switch before iteration, processes exactly one operator-provided persisted LIVE risk decision, reconciles order status and position, and cannot discover signals or scan decisions by itself.
- Durable live-loop run and iteration audit records for operator-facing health/live-loop commands, including run bounds, preflight readiness, iteration actions, stop reasons, completion status, and errors.
- Deployment-oriented live-loop smoke command that applies migrations, seeds one deterministic approved micro-size LIVE risk decision, validates the live-order-plan/live-readiness/Kill Switch/live-loop-audit/deploy-check/live-ops-report handoff chain, runs the real bounded app/db pipeline against a fake exchange adapter, and verifies durable risk/order/status/live-loop audit rows without contacting Bybit or placing a real order.
- Operator-facing live-loop audit CLI that lists recent run and iteration audit rows with status, stop reason, decision/submission/client IDs, and exchange-submission flags without touching exchange APIs.
- Read-only pending LIVE decision scanner that lists approved LIVE risk decisions with no live order submission yet, ordered FIFO, so an operator can choose an explicit `decision_id` for `live-loop` without enabling automatic discovery or order placement.
- Explicitly armed pending LIVE decision selector for `live-loop` that can pick the oldest approved unsubmitted LIVE decision only when `-select-pending` and `-execute=true` are both provided, holds a PostgreSQL advisory lock so only one selector runs at a time, then runs the same bounded preflight, Kill Switch, submission, reconciliation, and audit pipeline for exactly one decision.
- Read-only live readiness CLI that checks live config/env/operator confirmation, capital cap, pending selector DB-pool safety, inactive Kill Switch, pending LIVE decision availability, optional live order plan artifact freshness, and recent live-loop audit status without contacting Bybit or placing orders, with an optional durable JSON checklist artifact.
- Operator-facing risk Kill Switch CLI that can inspect current persistent state, list audit events, and explicitly append activate/release events with required reasons.
- Read-only live order plan CLI that previews the exact `run_id`, deterministic `submission_id`/`client_order_id`, normalized order instructions, risk snapshot, notional, and safety side-effect flags for an explicit or FIFO-selected pending LIVE decision without reserving it, writing order rows, or contacting Bybit; `live-handoff-verify` can validate the saved plan/readiness/audit/deploy-check artifacts without DB or exchange access, and `live-loop -plan-file` revalidates the artifact chain against the current PostgreSQL risk snapshot before any startup preflight or exchange-capable work.
- Read-only live deploy check CLI that validates the final first-order operator command envelope before execution: fresh plan/readiness/audit artifacts, CLEAR audit review, no readiness warnings, explicit execute/subaccount flags, one bounded iteration, source-mode consistency, live micro capital/notional cap, and leverage no higher than `1`.
- Operator-facing live first-order check CLI that builds a reproducible Kill Switch state, plan/readiness/audit/deploy-check/ops-report artifact bundle, runs the final offline handoff verification, and prints the exact armed `live-loop` command plus post-order review/ops commands without running the order-capable step.
- Read-only live first-order review CLI that runs after the first armed micro order, correlates the saved plan artifact with PostgreSQL live-loop/order/ack/status/position journals, writes a JSON review artifact, and fails unless the order was submitted once, accepted, filled, and matched by the latest open position snapshot.
- Operator-facing live post-order check CLI that chains `live-first-order-review` and a hard-gated `live-ops-report -allow-no-pending` after the first armed micro order, writing separate review and post-order ops artifacts without placing orders.
- Read-only-by-default live ops report CLI that summarizes Kill Switch state, pending LIVE decisions, recent live-loop audit verdict, optional first-order review artifact freshness, and optional exchange-vs-DB position drift into `CLEAR`, `ATTENTION`, or `BLOCKED`, with an explicit opt-in Kill Switch activation flag for blocked drift.
- Read-only-by-default live position drift CLI that compares fresh exchange position snapshots with the latest persisted DB baselines, ignores market-noise fields such as mark price/PnL, blocks on exposure drift or abnormal exchange position status, and can explicitly persist an active Kill Switch event on blocked drift.
- Table-driven tests for WebSocket topics, subscription payloads, parser mappings, client behavior, realtime topic orchestration, realtime quality checks, and realtime repositories.

Strategy signals and abstentions now have a durable audit boundary: `GenerationService.GenerateAndRecord` validates the generated envelope against its evaluation context, snapshots reasons/features, and returns a signal only after a confirmed repository write. PostgreSQL migration `026_strategy_signals.sql` adds the append-only repository journal, with exact decimal trade JSON, first-write persistence time, idempotent retries, conflict detection, and bounded filtered reads. Nonfinite rejected statistics are recorded as strings rather than breaking JSON audit writes.

Paper strategy authorization now has an explicit reviewed binding in migration `027_paper_strategy_approvals.sql`. The application approval service loads current hypothesis/research/paper evidence, verifies the exact YAML hash and conservative gates, and supports permanent revocation. `AuthorizedGenerationService` replaces caller-provided approval fields with the database-derived snapshot before journaling a generated signal. This path only authorizes PAPER mode; it cannot promote a candidate to LIVE.

The next strategy slices should connect authorized, journaled signals into explicit paper risk evaluation flows and expose the reviewed workflow through operator commands before any always-on worker is considered. Unregistered strategies return `NO_TRADE`; the selector cannot infer approval from draft hypotheses. Prior range, compression, and volume baselines must belong to the previous candle so the entry candle cannot change its own trigger. See [implementation status](docs/implementation-status.md) for remaining specification work.

## What This Is Not

This project does not guarantee profit, does not assume any strategy has an edge, and must not place live orders by default. Backtests, paper trading, and any future live micro-size validation must include fees, spread, slippage, data quality checks, and risk controls.

## Requirements

- Go 1.25+
- Docker with Docker Compose
- PostgreSQL 17 via `docker-compose.yml`

## Setup

Create local environment values:

```powershell
Copy-Item .env.example .env
```

Start PostgreSQL:

```powershell
docker compose up -d postgres
```

Run tests:

```powershell
go test ./...
```

Run the full local quality gate:

```powershell
.\scripts\test.ps1
```

Run PostgreSQL repository integration tests:

```powershell
$env:POSTGRES_TEST_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go test ./internal/storage/postgres
```

## Configuration

The example config lives at `configs/config.example.yaml`. Environment placeholders such as `${DATABASE_DSN}` are expanded strictly, so missing required variables fail startup instead of silently producing unsafe defaults.

Important safety defaults:

- `trading.enabled: false`
- `trading.mode: paper`
- `trading.allow_live: false`
- `live.require_env_confirmation: true`
- `live.require_subaccount: true`
- `live.withdrawal_permission_allowed: false`

## Migrations

Initial migrations are in `migrations/`:

- `001_init.sql`
- `002_market_data.sql`
- `003_data_quality_events.sql`
- `004_realtime_market_data.sql`
- `005_regime_states.sql`
- `006_hypotheses.sql`
- `007_research_runs.sql`
- `008_research_results.sql`
- `009_research_run_market_scope.sql`
- `010_paper_validation_records.sql`
- `011_paper_validation_trades.sql`
- `012_paper_validation_lifecycle_performance.sql`
- `013_risk_controls.sql`
- `014_risk_decision_intent_snapshot.sql`
- `015_paper_order_tickets.sql`
- `016_risk_decision_max_loss_math.sql`
- `017_paper_order_fills.sql`
- `018_paper_open_positions.sql`
- `019_paper_position_closes.sql`
- `020_paper_equity_events.sql`
- `021_live_order_journal.sql`
- `022_live_order_status_snapshots.sql`
- `023_live_position_snapshots.sql`
- `024_live_account_snapshots.sql`
- `025_live_loop_audit.sql`

They define the first market-data, realtime, regime-state, hypothesis, research-run, research-result, paper-validation lifecycle, trade journal, daily performance, risk-decision audit, executable intent snapshot, paper order ticket/fill/open/close-position/equity, Kill Switch, live order journal, live order status snapshot, live position snapshot, live account snapshot, and live-loop audit tables and enforce core data-quality constraints directly in PostgreSQL.

Apply them with the built-in migration command:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/migrate -config configs/config.example.yaml -migrations migrations
```

Or use the helper script:

```powershell
.\scripts\migrate.ps1
```

The migration runner records applied versions in `schema_migrations` and refuses checksum mismatches.

## Candle Backfill

Backfill reads public Bybit market data and writes validated candles to PostgreSQL:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/backfill -config configs/config.example.yaml -symbols BTCUSDT -intervals 1 -start 2026-06-01T00:00:00Z -end 2026-06-02T00:00:00Z
```

Or use the helper script:

```powershell
.\scripts\backfill.ps1 -Symbols BTCUSDT -Intervals 1 -Start 2026-06-01T00:00:00Z -End 2026-06-02T00:00:00Z
```

The command stores instrument constraints first, validates candle structure, upserts without duplicates, logs inserted/updated counts separately, logs detected gaps, and persists `CANDLE_GAP` data quality events. It does not trade and does not require API keys.

## Realtime Collector

The collector subscribes to public Bybit WebSocket streams and reads a bounded number of messages for smoke verification. By default it does not write to PostgreSQL, does not use private streams, and cannot place orders.

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/collector -config configs/config.example.yaml -symbols BTCUSDT -intervals 1 -streams trade -messages 2 -timeout 25s
```

The default public endpoint is configured with `exchange.public_ws_url`. Stalled reads use `market_data.max_data_staleness_ms` as a per-read timeout and are retried with bounded reconnects using `-reconnect-attempts` and `market_data.reconnect_backoff_ms`. WebSocket heartbeat pings are sent with `-ping-interval`, which defaults to 20 seconds and can be disabled with `-ping-interval 0s`.

To explicitly persist supported realtime streams, apply migrations first and pass `-persist`:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/collector -config configs/config.example.yaml -symbols BTCUSDT -streams trade,orderbook -messages 5 -timeout 30s -persist
```

The current persistence path stores realtime klines, public trades, full orderbook snapshots, and orderbook data quality events. Orderbook deltas are applied to the latest local orderbook snapshot and persisted as reconstructed full snapshots; deltas received before a snapshot or deltas that would make the local book invalid are recorded as quality events.
Trade and orderbook snapshot storage are controlled by `market_data.store_trades` and `market_data.store_orderbook_snapshots`; quality events remain safety signals.

## Hypothesis Validation

Hypothesis drafts live as strict YAML research specs. Import validation currently accepts only `status: DRAFT`, rejects unknown YAML fields, requires explicit regime gates, blocks `NO_TRADE`, and enforces conservative research gates before any future strategy execution work can exist.

Validate the example draft:

```powershell
go run ./cmd/hypothesis -file hypotheses/examples/trend_momentum_draft.yaml
```

Or use the helper target:

```powershell
make hypothesis-validate HYPOTHESIS=hypotheses/examples/trend_momentum_draft.yaml
```

To persist a validated draft, apply migrations first and pass `-store`:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/hypothesis -config configs/config.example.yaml -file hypotheses/examples/trend_momentum_draft.yaml -store
```

Or use the helper target:

```powershell
make hypothesis-import HYPOTHESIS=hypotheses/examples/trend_momentum_draft.yaml
```

Validation-only mode does not connect to PostgreSQL. Import mode persists the draft spec and raw YAML idempotently by `(name, version)`. Neither mode runs a strategy or can place orders.

## Research Run Scheduling

Research runs are currently orchestration records only. Scheduling a run links an imported draft hypothesis to a historical research window, snapshots the hypothesis market scope and content hash, and stores a `PLANNED` run id. It does not execute a strategy, does not calculate PnL, and cannot place orders.

Apply migrations, import a hypothesis draft, then schedule a run:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/research -config configs/config.example.yaml -hypothesis-name trend_momentum_draft -hypothesis-version 0.1.0 -start 2026-06-01T00:00:00Z -end 2026-06-02T00:00:00Z
```

Or use the helper target:

```powershell
make research-schedule HYPOTHESIS_NAME=trend_momentum_draft HYPOTHESIS_VERSION=0.1.0 START=2026-06-01T00:00:00Z END=2026-06-02T00:00:00Z
```

To record the current no-executor scaffold outcome for a run:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/research-result -config configs/config.example.yaml -run-id research_... -final-status FAILED -outcome NOT_EXECUTED
```

This records a `research_results` row and updates the linked `research_runs.status` in one transaction. The domain rejects unsafe claims: `NOT_EXECUTED` cannot be `COMPLETED`, and any evaluated-trade result must include fees, spread, slippage, and regime-analysis flags. Candidate outcomes additionally require completed out-of-sample and walk-forward validation.

To run the current dry-run research preflight over persisted regime states:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/research-dry-run -config configs/config.example.yaml -run-id research_...
```

Dry-run preflight checks historical `regime_states` coverage for every symbol/interval in the run window and records an `INCONCLUSIVE` result when coverage is sufficient. If coverage is incomplete, it records `FAILED / NOT_EXECUTED`. It still does not execute a strategy, calculate PnL, emit signals, or place orders.

To evaluate imported hypothesis signal rules against persisted regimes and feature snapshots:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/research-evaluate-rules -config configs/config.example.yaml -run-id research_... -feature-lookback 168h
```

Rule evaluation reloads the exact draft hypothesis by `(name, version)` and verifies its content hash against the scheduled run before doing any work. It walks persisted `regime_states`, skips blocked or low-confidence regimes, recalculates features from stored candles/trades/orderbook snapshots, evaluates YAML signal rules, and records aggregate rule metrics. It still records `trades=0`, does not calculate PnL, and cannot place orders.

The backtest domain currently contains cost-aware trade math only. It computes executable round-trip prices from mid price plus conservative half-spread and slippage impact, applies maker/taker fees on both sides, and summarizes net-PnL metrics. It is not wired to strategy execution yet and cannot place orders.

To run the first fixed-horizon research backtest over rule matches:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/research-backtest -config configs/config.example.yaml -run-id research_... -holding-period-candles 1 -quantity 1
```

To include an explicit out-of-sample split:

```powershell
go run ./cmd/research-backtest -config configs/config.example.yaml -run-id research_... -holding-period-candles 1 -quantity 1 -out-of-sample-start 2026-06-02T00:00:00Z
```

To write a stable report artifact:

```powershell
go run ./cmd/research-backtest -config configs/config.example.yaml -run-id research_... -holding-period-candles 1 -quantity 1 -out-of-sample-start 2026-06-02T00:00:00Z -report-path reports/research_001.md -report-format markdown
```

`-report-format` accepts `json`, `markdown`, or `md`. JSON is the default when `-report-path` is provided.

To include fixed chronological walk-forward validation folds:

```powershell
go run ./cmd/research-backtest -config configs/config.example.yaml -run-id research_... -holding-period-candles 1 -quantity 1 -out-of-sample-start 2026-06-02T00:00:00Z -walk-forward-folds 4
```

This command only backtests rule matches after regime gating. It enters on the next candle open after a signal observation, exits after the explicit holding horizon, prevents overlapping simulated trades per symbol/interval, and applies conservative fees/spread/slippage. When `-out-of-sample-start` is provided, trades with entry time before the split are reported as in-sample and trades at or after the split are reported as out-of-sample. When `-walk-forward-folds` is greater than zero, trades are partitioned by entry time into fixed chronological folds across the research window; every fold is checked against configured conservative gates, except recursive out-of-sample and walk-forward requirements are disabled inside each fold. The command evaluates configured research gates from `research.*` and records explicit reasons such as `gate_min_trades_failed`, `gate_walk_forward_missing`, or `walk_forward_fold:2:gate_expectancy_failed`. Incomplete required validation stays `INCONCLUSIVE`; completed validation that fails gates becomes `REJECTED`; completed validation that passes gates becomes `CANDIDATE`. Optional reports include run metadata, decision status, metrics, validation reasons, and safety gaps, but they do not enable live trading. It does not perform risk-engine position sizing, paper execution, or live orders.

## Paper Validation Readiness

The paper command is a guard only. It loads a completed research run and result, verifies the result is `CANDIDATE`, checks that paper simulation includes fees, slippage, and spread, and refuses to proceed if live trading or withdrawal permissions are enabled. It does not place orders, does not simulate fills, and does not write paper trades.

By default, `configs/config.example.yaml` has `trading.enabled: false`, so the readiness check will return `paper_trading_disabled` until paper validation is explicitly enabled in a local config while keeping `trading.mode: paper` and `trading.allow_live: false`.

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/paper -config configs/config.example.yaml -run-id research_...
```

To persist an allowed validation plan as an idempotent paper-validation record, pass `-record`. The command writes a `paper_validation_records` row only when the plan is allowed; blocked plans are never recorded.

```powershell
go run ./cmd/paper -config configs/config.example.yaml -run-id research_... -record
```

For explicit reruns, pass a stable id:

```powershell
go run ./cmd/paper -config configs/config.example.yaml -run-id research_... -record -validation-id paper_validation_001
```

The command exits with a non-zero status when the plan is not allowed, making it safe to use as a gate before any future paper executor.

The paper simulation command generates offline round trips from the exact persisted hypothesis, historical regime states, feature inputs, and candles linked to a research run. It requires an existing allowed validation record from `cmd/paper -record`, rechecks that the linked result is still a completed `CANDIDATE`, requires sufficient regime coverage, applies configured conservative fees/spread/slippage, and writes equity before/after each trade. It cannot place orders.

Generate and record the journal:

```powershell
go run ./cmd/paper-simulate -config configs/config.example.yaml -validation-id paper_validation_001 -trade-id-prefix paper_trade_001 -symbol BTCUSDT -interval 1 -feature-lookback 168h -holding-period-candles 1 -quantity 1
```

Exact reruns must use the same trade prefix and economic inputs. The command rejects a different trade set when that validation already has journal rows.

For deterministic manual scenarios, pass a strict JSON file instead. Example input:

```json
{
  "round_trips": [
    {
      "direction": "LONG",
      "entry_time": "2026-06-18T12:00:00Z",
      "exit_time": "2026-06-18T13:00:00Z",
      "entry_mid_price": "100",
      "exit_mid_price": "110",
      "quantity": "1"
    }
  ]
}
```

Record the manual scenario:

```powershell
go run ./cmd/paper-simulate -config configs/config.example.yaml -validation-id paper_validation_001 -file reports/paper_simulation.json -trade-id-prefix paper_trade_001 -symbol BTCUSDT -interval 1
```

Build and persist UTC daily performance snapshots from a validation journal:

```powershell
go run ./cmd/paper-report -config configs/config.example.yaml -validation-id paper_validation_001 -action report -record-daily
```

Build and persist UTC daily performance snapshots from the live-paper equity ledger:

```powershell
go run ./cmd/paper-report -config configs/config.example.yaml -validation-id paper_validation_001 -action equity-report -record-daily
```

Start a real paper-observation period only with a fresh, empty journal. Offline simulations are intentionally rejected here so historical PnL cannot satisfy the live-paper requirement:

```powershell
go run ./cmd/paper-report -config configs/config.example.yaml -validation-id paper_validation_001 -action start
```

Completion is allowed only after the configured calendar-day minimum has elapsed and the live-paper position journal is fully settled: no active open positions, no duplicate close records, and every closed position must have exactly one equity-ledger event. `COMPLETED` means the observation period ended; it does not approve live trading. Approval still requires the future risk engine, kill-switch evidence, acceptable paper metrics, and manual review.

```powershell
go run ./cmd/paper-report -config configs/config.example.yaml -validation-id paper_validation_001 -action complete
go run ./cmd/paper-report -config configs/config.example.yaml -validation-id paper_validation_001 -action cancel -reason "operator requested stop"
```

List pending immutable paper order tickets that do not yet have a fill:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action pending -validation-id paper_validation_001 -symbol BTCUSDT -interval 1 -pending-limit 100
```

Source a fresh persisted orderbook quote for paper execution. The command fails closed when the latest snapshot is stale or the spread exceeds `risk.max_spread_bps`:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action quote -symbol BTCUSDT
```

Automatically reconcile the first pending paper entry by sourcing a fresh orderbook quote, simulating a conservative fill, and opening the paper position. This remains paper-only and fails closed on stale/wide quotes:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action auto-enter -validation-id paper_validation_001 -symbol BTCUSDT -interval 1 -liquidity TAKER
```

Automatically reconcile open paper exits by sourcing a fresh orderbook quote and settling only positions whose mid price has crossed stop-loss or take-profit. If no position is open or no exit trigger is hit, the command logs a skipped result and exits successfully:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action auto-exit -validation-id paper_validation_001 -symbol BTCUSDT -interval 1 -liquidity TAKER
```

Run a bounded paper execution cycle. Each cycle checks exits first, records at most one exit or one entry, and skips entry while any active open position remains. The CLI and application use case require an explicit `-symbol` and `-interval` for this action and validate scan limits before storage work. The CLI also takes a PostgreSQL advisory lock for that validation/symbol/interval, shared with cycle preflight, so a deployment loop cannot accidentally scan a whole validation scope or run two competing workers for the same paper market:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action auto-cycle -validation-id paper_validation_001 -symbol BTCUSDT -interval 1 -liquidity TAKER -cycle-limit 1
```

Preflight the same paper execution-cycle scope without writing fills, positions, closes, or equity events. It uses the same validation/symbol/interval advisory lock as `auto-cycle`, then checks paper safety config, RUNNING validation status, active Kill Switch entry blocking, fresh quote availability, pending-ticket counts, active/closed position counts, and whether closed positions already have equity ledger events:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action cycle-preflight -validation-id paper_validation_001 -symbol BTCUSDT -interval 1
```

Run the Docker-backed smoke for the bounded cycle. It applies migrations, seeds a repeatable RUNNING paper validation with one approved paper ticket and fresh orderbook snapshots, then verifies active Kill Switch entry blocking, entry, duplicate-entry prevention while the position is active, take-profit close, equity-ledger accounting, and settled validation completion. The scripts write a temporary paper-enabled config and do not modify `configs/config.example.yaml`:

```powershell
.\scripts\paper-cycle-smoke.ps1
```

```sh
sh scripts/paper-cycle-smoke.sh
```

Reconcile a conservative paper entry from an existing immutable paper order ticket and an observed market mid price. This writes the fill journal and opens the corresponding paper position idempotently; it does not send an exchange order:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action enter -fill-id paper_fill_001 -position-id paper_position_001 -ticket-id paper_ticket_001 -mid-price 100000 -liquidity TAKER -at 2026-07-16T12:00:00Z
```

If only the immutable fill journal needs to be recorded, use `-action fill`:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action fill -fill-id paper_fill_001 -ticket-id paper_ticket_001 -mid-price 100000 -liquidity TAKER -at 2026-07-16T12:00:00Z
```

Settle an existing paper open position from an observed exit mid price. This records the close journal and the equity ledger event idempotently:

```powershell
go run ./cmd/paper-execute -config configs/config.example.yaml -action settle -event-id paper_equity_001 -close-id paper_close_001 -position-id paper_position_001 -mid-price 101000 -liquidity TAKER -close-reason TAKE_PROFIT -at 2026-07-16T13:00:00Z
```

## Live Micro-Size Guardrails

Live trading remains disabled by default. Use a separate local live config, not `configs/config.example.yaml`, and keep API keys scoped to a dedicated subaccount with withdrawals disabled.

Run the read-only live readiness checklist before contacting Bybit or arming a live-loop order path. It checks config/env/operator confirmation, DB pool safety for pending selection, inactive Kill Switch, pending decision availability, optional plan artifact freshness, and recent live-loop audit state. It uses only PostgreSQL and local environment variables; pass `-artifact-path` when you want a durable JSON checklist for deployment/audit handoff:

```powershell
go run ./cmd/live-readiness -config configs/live.local.yaml -symbol BTCUSDT -subaccount-confirmed -max-initial-live-capital-usdt 100 -artifact-path artifacts/live-readiness.json
```

If you want to verify infrastructure readiness before a signal exists, pass `-require-pending=false`; before the first order path, keep the default `-require-pending=true`.

After writing a `live-order-plan` artifact, pass it to readiness as a final read-only handoff check. The artifact age is capped by `-max-plan-age`, which defaults to `10m`; if this fails, regenerate the plan instead of reusing the old file. FIFO `select-pending` artifacts carry their `pending_symbol` into readiness when `-symbol` is omitted, require that filter to match the selected decision symbol, and reject an explicitly mismatched `-symbol` before config or database setup:

```powershell
go run ./cmd/live-readiness -config configs/live.local.yaml -symbol BTCUSDT -plan-file artifacts/live-order-plan.json -subaccount-confirmed -max-initial-live-capital-usdt 100 -artifact-path artifacts/live-readiness.json
```

Run live startup preflight before any live submission. It reads the Bybit `UNIFIED` wallet balance, requires a fresh small account with no margin, borrow, locked funds, non-base assets, or open PnL, persists the account snapshot, then checks every configured `exchange.symbols` position, requires a fresh flat snapshot, and records each position snapshot in PostgreSQL:

```powershell
$env:TRADING_LIVE_CONFIRM="true"
$env:BYBIT_API_KEY="..."
$env:BYBIT_API_SECRET="..."
go run ./cmd/live-preflight -config configs/live.local.yaml -subaccount-confirmed -max-initial-live-capital-usdt 100
```

Run the bounded live-loop health command before wiring any autonomous iteration source. It reruns the same startup preflight, records the same audit snapshots, checks the Kill Switch before a no-op loop iteration, and logs `healthy`, `stop_reason`, and iteration counters without creating signals or placing orders:

```powershell
go run ./cmd/live-health -config configs/live.local.yaml -subaccount-confirmed -max-initial-live-capital-usdt 100 -run-id live_loop_health_001 -max-iterations 1
```

Run the deployment smoke before the first armed live-loop order path. It applies migrations, seeds one deterministic approved micro-size LIVE risk decision, builds and validates the same live-order-plan, live-readiness, inactive Kill Switch state, live-loop-audit, live-deploy-check, and CLEAR live-ops-report handoff chain used by the operator runbook, uses the real app use cases and PostgreSQL repositories, and verifies persisted risk-decision, live-order, status, and live-loop audit rows. The exchange adapter is fake in this smoke, so it never contacts Bybit and never places a real order:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/live-loop-smoke -config configs/config.example.yaml -migrations migrations -subaccount-confirmed -execute
```

Pass `-require-live-config` when you want the smoke to require `trading.enabled=true`, `trading.mode=live`, and `trading.allow_live=true` from the provided config instead of using smoke-only in-memory live flags. This command does not validate real Bybit credentials; use `live-preflight` and `live-health` for real account/API readiness.

Inspect recent live-loop audit rows after smoke, health, or an armed live-loop attempt. This command is read-only and does not contact exchange APIs:

```powershell
go run ./cmd/live-loop-audit -config configs/live.local.yaml -limit 10 -artifact-path artifacts/live-loop-audit.json
```

The summary log and optional JSON artifact include `review_status` (`CLEAR`, `REVIEW`, or `BLOCKED`) plus `operator_action_required`; `BLOCKED` means a recent run is still `RUNNING`, while `REVIEW` means a recent `FAILED` run should be inspected before proceeding. `live-readiness` copies the same audit verdict into its readiness artifact.

Useful filters:

```powershell
go run ./cmd/live-loop-audit -config configs/live.local.yaml -status FAILED -limit 5
go run ./cmd/live-loop-audit -config configs/live.local.yaml -run-id live_loop_001
```

Scan for approved LIVE risk decisions that have not yet been submitted as live orders. This is read-only, uses only PostgreSQL, does not contact Bybit, and does not feed `live-loop` automatically:

```powershell
go run ./cmd/live-decision-scan -config configs/live.local.yaml -symbol BTCUSDT -limit 10
```

Use the logged `next_decision_id` or a listed `decision_id` as the explicit `-decision-id` for `live-loop` only after the operator checks the audit and safety context.

Preview the exact live-loop order plan before arming execution. This command is read-only, uses only PostgreSQL, does not reserve the pending decision, does not write `live_order_submissions`, and does not contact Bybit. Pass `-artifact-path` to save a machine-readable JSON handoff file:

```powershell
go run ./cmd/live-order-plan -config configs/live.local.yaml -decision-id risk_decision_live_001 -run-id live_loop_001 -artifact-path artifacts/live-order-plan.json
```

The preview can also use the same FIFO pending source as `live-loop`, but it remains an unreserved preview; another operator/process can still consume that decision before execution:

```powershell
go run ./cmd/live-order-plan -config configs/live.local.yaml -select-pending -pending-symbol BTCUSDT -run-id live_loop_001 -artifact-path artifacts/live-order-plan.json
```

Alternatively, explicitly arm FIFO pending selection inside `live-loop`. This selects one oldest approved LIVE decision with no live order submission, optionally filtered by symbol, and cannot be combined with `-decision-id`. The selector holds a global PostgreSQL advisory lock for the whole bounded run, so only one pending selector can run at a time; set `database.max_open_conns` to `0` or at least `2` so the lock connection cannot starve normal repository queries:

```powershell
go run ./cmd/live-loop -config configs/live.local.yaml -select-pending -pending-symbol BTCUSDT -subaccount-confirmed -max-initial-live-capital-usdt 100 -run-id live_loop_001 -max-iterations 1 -max-runtime 15s -iteration-timeout 10s -execute
```

Run one explicitly armed bounded live-loop iteration for a persisted approved LIVE decision. This uses the same startup guard and per-iteration Kill Switch check as `live-health`; the iteration source must be either the `-decision-id` you provide or the explicitly armed FIFO selector above:

```powershell
go run ./cmd/live-loop -config configs/live.local.yaml -decision-id risk_decision_live_001 -subaccount-confirmed -max-initial-live-capital-usdt 100 -run-id live_loop_001 -max-iterations 1 -max-runtime 15s -iteration-timeout 10s -execute
```

For the safest handoff from preview to execution, pass the JSON artifacts to the armed `live-loop`: the order plan from `live-order-plan`, the PASS checklist from `live-readiness`, the recent `live-loop-audit` artifact, optionally the inactive Kill Switch state snapshot from `risk-kill-switch`, optionally the PASS go/no-go report from `live-deploy-check`, and optionally a fresh CLEAR `live-ops-report` artifact. Use an explicit `-decision-id` artifact with explicit execution, or a FIFO `-select-pending` artifact with `live-loop -select-pending`; mixed source modes are rejected before configuration, database, or exchange setup. `live-handoff-verify`, `live-deploy-check`, and armed `live-loop` verify audit artifact freshness plus audit summary/verdict consistency against the readiness artifact before any DB or exchange-capable command runs. `live-handoff-verify -kill-switch-file` and armed `live-loop -kill-switch-file` verify that the Kill Switch artifact is fresh, inactive, config-matched, and consistent with the readiness artifact when readiness is supplied. When `-kill-switch-file` is passed, `live-loop` rejects stale Kill Switch artifacts (`-max-kill-switch-age`, `10m` by default), active state, config mismatch, and readiness mismatch before config, database, or exchange-capable setup. `live-deploy-check` is the stricter final dry gate for the first live micro order: it also requires `-execute`, `-subaccount-confirmed`, one iteration, no readiness warnings, CLEAR audit review, max initial live capital and planned notional within the live micro limit, and planned leverage no higher than `1`; pass `-artifact-path` to persist a machine-readable go/no-go report even when the gate fails. When `-deploy-check-file` is passed, `live-loop` also rejects stale deployment-check artifacts (`-max-deploy-check-age`, `10m` by default), failed/warned deployment reports, and any mismatch between the saved go/no-go report and the actual plan/readiness/audit files or execution flags. `live-handoff-verify -ops-report-file` and armed `live-loop -ops-report-file` reject stale ops reports (`-max-ops-report-age`, `10m` by default), config mismatches, and any `ATTENTION` or `BLOCKED` ops status; `live-loop` does this before config, database, or exchange-capable setup. `live-readiness` records the exact plan-file SHA-256 in the checklist, and `live-loop` recomputes it before execution. `live-loop` rejects stale readiness artifacts (`-max-readiness-age`, `10m` by default), stale plan artifacts (`-max-plan-age`, `10m` by default), stale audit artifacts (`-max-audit-age`, `10m` by default), readiness FAIL/checklist mismatches, audit verdict mismatches, plan metadata or SHA-256 mismatches, and any current PostgreSQL risk snapshot drift before startup preflight or exchange setup:

```powershell
go run ./cmd/live-handoff-verify -config configs/live.local.yaml -plan-file artifacts/live-order-plan.json -readiness-file artifacts/live-readiness.json -kill-switch-file artifacts/risk-kill-switch-state.json -audit-file artifacts/live-loop-audit.json -deploy-check-file artifacts/live-deploy-check.json -ops-report-file artifacts/live-ops-report.json -decision-id risk_decision_live_001 -subaccount-confirmed -max-initial-live-capital-usdt 100 -max-iterations 1 -max-runtime 15s -iteration-timeout 10s -execute
```

```powershell
go run ./cmd/live-deploy-check -config configs/live.local.yaml -plan-file artifacts/live-order-plan.json -readiness-file artifacts/live-readiness.json -audit-file artifacts/live-loop-audit.json -artifact-path artifacts/live-deploy-check.json -decision-id risk_decision_live_001 -subaccount-confirmed -max-initial-live-capital-usdt 100 -max-iterations 1 -max-runtime 15s -iteration-timeout 10s -execute
```

```powershell
go run ./cmd/live-loop -config configs/live.local.yaml -plan-file artifacts/live-order-plan.json -readiness-file artifacts/live-readiness.json -kill-switch-file artifacts/risk-kill-switch-state.json -audit-file artifacts/live-loop-audit.json -deploy-check-file artifacts/live-deploy-check.json -ops-report-file artifacts/live-ops-report.json -subaccount-confirmed -max-initial-live-capital-usdt 100 -max-iterations 1 -max-runtime 15s -iteration-timeout 10s -execute
```

To build and verify the same first-order handoff bundle with one operator command, use `live-first-order-check`. It first snapshots persistent Kill Switch state to `risk-kill-switch-state.json`, then runs `live-order-plan`, `live-readiness`, `live-loop-audit`, `live-deploy-check`, a hard-gated `live-ops-report -fail-on-non-clear`, and final `live-handoff-verify -kill-switch-file -ops-report-file`, writes artifacts under `-artifact-dir`, then prints the exact armed `live-loop` command including `-kill-switch-file` and `-ops-report-file`. It also prints the post-order `live-first-order-review` command and a hard-gated `live-ops-report -allow-no-pending` command that writes `live-post-order-ops-report.json` after the first-order review passes. It does not run `live-loop` and cannot place an order by itself. Add `-position-drift` only when the generated ops report should also make private exchange position reads before first order handoff; add `-activate-kill-switch-on-position-drift-blocked` only when a `BLOCKED` exchange-vs-DB drift result should immediately persist an active Kill Switch event:

```powershell
go run ./cmd/live-first-order-check -config configs/live.local.yaml -decision-id risk_decision_live_001 -symbol BTCUSDT -artifact-dir artifacts/live-first-order -subaccount-confirmed -execute
```

```powershell
go run ./cmd/live-first-order-check -config configs/live.local.yaml -decision-id risk_decision_live_001 -symbol BTCUSDT -artifact-dir artifacts/live-first-order -position-drift -position-drift-symbols BTCUSDT,ETHUSDT -activate-kill-switch-on-position-drift-blocked -subaccount-confirmed -execute
```

For FIFO selection, use the same explicit selector source:

```powershell
go run ./cmd/live-first-order-check -config configs/live.local.yaml -select-pending -symbol BTCUSDT -artifact-dir artifacts/live-first-order -subaccount-confirmed -execute
```

After the armed `live-loop` command returns from the first real micro order, run the read-only post-order review gate. It loads the same plan artifact, reads PostgreSQL live-loop/order/status/position journals, writes a machine-readable review artifact, and exits non-zero unless the first order was submitted once, accepted, observed as `FILLED`, and matched by the latest open position snapshot:

```powershell
go run ./cmd/live-first-order-review -config configs/live.local.yaml -plan-file artifacts/live-first-order/live-order-plan.json -artifact-path artifacts/live-first-order/live-first-order-review.json
```

To run the post-order review and the follow-up hard-gated ops snapshot as one read-only operator step, use `live-post-order-check`. It writes `live-first-order-review.json`, then writes `live-post-order-ops-report.json` with `-allow-no-pending -fail-on-non-clear` so an idle queue is accepted only after a fresh first-order review passes:

```powershell
go run ./cmd/live-post-order-check -config configs/live.local.yaml -artifact-dir artifacts/live-first-order -symbol BTCUSDT
```

Manual `-expected-submission-id` and `-expected-client-order-id` flags are still available as a fallback when no artifact file is used.

Use `live-ops-report` for a read-only operational snapshot before the next armed action. It checks the current Kill Switch, pending LIVE decisions, recent live-loop audit verdict, and optionally the fresh first-order review artifact. By default, an empty pending LIVE decision queue is `ATTENTION`; after the first armed order has been reviewed, add `-allow-no-pending` together with a fresh `-first-order-review-file` to treat an idle queue as healthy. That mode still requires first-order review evidence, so it blocks instead of silently clearing when the review artifact is missing or stale. Add `-position-drift` when the report should also read current private exchange positions and compare them against the latest PostgreSQL baselines. Add `-activate-kill-switch-on-position-drift-blocked` when a `BLOCKED` drift result should immediately persist an active Kill Switch event before the command exits non-zero. The command writes `CLEAR`, `ATTENTION`, or `BLOCKED` into a durable JSON artifact; by default it exits successfully even for non-clear statuses so the report is still captured, `-fail-on-blocked` turns only `BLOCKED` into a hard gate, and `-fail-on-non-clear` fails on both `ATTENTION` and `BLOCKED`:

```powershell
go run ./cmd/live-ops-report -config configs/live.local.yaml -symbol BTCUSDT -first-order-review-file artifacts/live-first-order/live-first-order-review.json -allow-no-pending -fail-on-non-clear -artifact-path artifacts/live-ops-report.json
```

```powershell
go run ./cmd/live-ops-report -config configs/live.local.yaml -symbol BTCUSDT -position-drift -position-drift-symbols BTCUSDT,ETHUSDT -activate-kill-switch-on-position-drift-blocked -fail-on-blocked -artifact-path artifacts/live-ops-report.json
```

Pass the saved ops artifact to the next armed `live-loop` when you want this operational snapshot, including optional position drift, to be enforced as a pre-exchange gate.

Run `live-position-drift` when you need to compare current exchange positions against the latest persisted DB position baselines. It is read-only by default, uses private Bybit position reads plus PostgreSQL history, ignores volatile mark-price/PnL noise, reports stale/missing DB baselines as `ATTENTION`, and reports exposure drift or `LIQ`/`ADL` exchange status as `BLOCKED`. Add `-activate-kill-switch-on-blocked` only when a `BLOCKED` drift report should persist an active Kill Switch event:

```powershell
go run ./cmd/live-position-drift -config configs/live.local.yaml -symbols BTCUSDT,ETHUSDT -activate-kill-switch-on-blocked -fail-on-blocked
```

Inspect and operate the persistent Kill Switch with `risk-kill-switch`. `state` and `list` are read-only. `activate` and `release` append immutable audit events; both require `-reason`, and `-event-id` is optional for scripted idempotency. Pass `-artifact-path` when you want a durable machine-readable JSON snapshot of the observed state, listed events, or appended event:

```powershell
go run ./cmd/risk-kill-switch -config configs/live.local.yaml -action state -artifact-path artifacts/risk-kill-switch-state.json
go run ./cmd/risk-kill-switch -config configs/live.local.yaml -action list -limit 20 -artifact-path artifacts/risk-kill-switch-events.json
go run ./cmd/risk-kill-switch -config configs/live.local.yaml -action activate -reason "operator emergency stop" -artifact-path artifacts/risk-kill-switch-activate.json
go run ./cmd/risk-kill-switch -config configs/live.local.yaml -action release -reason "operator verified recovery" -artifact-path artifacts/risk-kill-switch-release.json
```

Submit one persisted approved LIVE risk decision manually. The command refuses to submit unless `-execute=true` is present, reruns startup preflight including the same fresh account and flat-position guards, generates deterministic idempotency IDs from `decision_id`, journals the submission before exchange I/O, records the exchange acknowledgement, then queries Bybit order status by the same deterministic client order ID, stores the status snapshot, reconciles the live position by symbol, and stores the position snapshot:

```powershell
go run ./cmd/live-submit -config configs/live.local.yaml -decision-id risk_decision_live_001 -subaccount-confirmed -max-initial-live-capital-usdt 100 -execute
```

Limit orders must also pass explicit order instructions:

```powershell
go run ./cmd/live-submit -config configs/live.local.yaml -decision-id risk_decision_live_001 -subaccount-confirmed -max-initial-live-capital-usdt 100 -order-type LIMIT -time-in-force POST_ONLY -limit-price 100000 -execute
```

The live submit command does not create signals, does not run strategies, does not size positions, and does not accept raw order payloads. It can only submit an already persisted approved LIVE risk-decision audit record.

The live loop command does not create signals, does not run strategies, and does not accept raw order payloads. It can only process one already persisted approved LIVE risk-decision audit record chosen by the operator or selected through the explicitly armed FIFO pending selector.

Both `live-health` and `live-loop` persist `live_loop_runs` and `live_loop_iterations` audit rows. If the run-start audit cannot be written, the loop fails before startup preflight or any order-capable iteration.

## Regime Classification

The regime command reads persisted candles, public trades, and orderbook snapshots, computes the latest feature set in the requested window, classifies the market regime, and upserts one `regime_states` row per symbol/interval. It does not run strategies and cannot place orders.

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/regime -config configs/config.example.yaml -symbols BTCUSDT -intervals 1 -lookback 168h
```

For historical research windows, `-end` acts as the data-quality observation time so old candles are not marked stale merely because the command is run later.

To backfill historical regime states without lookahead, pass `-historical`. The command walks target candle close times and, for each close time, computes features using only the prior `-feature-lookback` window:

```powershell
$env:DATABASE_DSN="postgres://inquisitor:inquisitor@localhost:5432/inquisitor?sslmode=disable"
go run ./cmd/regime -historical -config configs/config.example.yaml -symbols BTCUSDT -intervals 1 -start 2026-06-01T00:00:00Z -end 2026-06-02T00:00:00Z -feature-lookback 168h
```

## Make Targets

Common targets are available for environments with `make`:

```powershell
make quality
make migrate
make backfill SYMBOLS=BTCUSDT INTERVALS=1 START=2026-06-01T00:00:00Z END=2026-06-02T00:00:00Z
make regime SYMBOLS=BTCUSDT INTERVALS=1 REGIME_LOOKBACK=168h
make regime-backfill SYMBOLS=BTCUSDT INTERVALS=1 START=2026-06-01T00:00:00Z END=2026-06-02T00:00:00Z FEATURE_LOOKBACK=168h
make hypothesis-validate HYPOTHESIS=hypotheses/examples/trend_momentum_draft.yaml
make hypothesis-import HYPOTHESIS=hypotheses/examples/trend_momentum_draft.yaml
make research-schedule HYPOTHESIS_NAME=trend_momentum_draft HYPOTHESIS_VERSION=0.1.0 START=2026-06-01T00:00:00Z END=2026-06-02T00:00:00Z
make research-dry-run RUN_ID=research_...
make research-evaluate-rules RUN_ID=research_...
make research-backtest RUN_ID=research_... HOLDING_PERIOD_CANDLES=1 QUANTITY=1 OUT_OF_SAMPLE_START=2026-06-02T00:00:00Z WALK_FORWARD_FOLDS=4 REPORT_PATH=reports/research_001.md REPORT_FORMAT=markdown
make research-record-not-executed RUN_ID=research_...
make paper-validate RUN_ID=research_...
make paper-validate RUN_ID=research_... PAPER_RECORD=1 VALIDATION_ID=paper_validation_001
make paper-simulate VALIDATION_ID=paper_validation_001 PAPER_TRADE_PREFIX=paper_trade_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-simulate VALIDATION_ID=paper_validation_001 PAPER_SIM_FILE=reports/paper_simulation.json PAPER_TRADE_PREFIX=paper_trade_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-report VALIDATION_ID=paper_validation_001
make paper-equity-report VALIDATION_ID=paper_validation_001
make paper-start VALIDATION_ID=paper_validation_001
make paper-complete VALIDATION_ID=paper_validation_001
make paper-cancel VALIDATION_ID=paper_validation_001 PAPER_CANCEL_REASON="operator requested stop"
make paper-quote PAPER_SYMBOL=BTCUSDT
make paper-pending VALIDATION_ID=paper_validation_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-auto-enter VALIDATION_ID=paper_validation_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-auto-exit VALIDATION_ID=paper_validation_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-cycle-preflight VALIDATION_ID=paper_validation_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1
make paper-auto-cycle VALIDATION_ID=paper_validation_001 PAPER_SYMBOL=BTCUSDT PAPER_INTERVAL=1 PAPER_CYCLE_LIMIT=1
make paper-cycle-smoke
make paper-cycle-smoke-sh
make live-loop-smoke CONFIG=configs/config.example.yaml LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-loop-audit CONFIG=configs/live.local.yaml LIVE_AUDIT_LIMIT=10 LIVE_AUDIT_ARTIFACT=artifacts/live-loop-audit.json
make live-decision-scan CONFIG=configs/live.local.yaml LIVE_SCAN_SYMBOL=BTCUSDT LIVE_SCAN_LIMIT=10
make live-readiness CONFIG=configs/live.local.yaml LIVE_READINESS_SYMBOL=BTCUSDT LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_PLAN_FILE=artifacts/live-order-plan.json LIVE_READINESS_ARTIFACT=artifacts/live-readiness.json
make live-order-plan CONFIG=configs/live.local.yaml LIVE_DECISION_ID=risk_decision_live_001 LIVE_LOOP_RUN_ID=live_loop_001 LIVE_PLAN_FILE=artifacts/live-order-plan.json
make live-order-plan CONFIG=configs/live.local.yaml LIVE_SELECT_PENDING=1 LIVE_PENDING_SYMBOL=BTCUSDT LIVE_LOOP_RUN_ID=live_loop_001 LIVE_PLAN_FILE=artifacts/live-order-plan.json
make live-handoff-verify CONFIG=configs/live.local.yaml LIVE_PLAN_FILE=artifacts/live-order-plan.json LIVE_READINESS_FILE=artifacts/live-readiness.json LIVE_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-state.json LIVE_AUDIT_ARTIFACT=artifacts/live-loop-audit.json LIVE_DEPLOY_ARTIFACT=artifacts/live-deploy-check.json LIVE_OPS_REPORT_FILE=artifacts/live-ops-report.json LIVE_DECISION_ID=risk_decision_live_001 LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-deploy-check CONFIG=configs/live.local.yaml LIVE_PLAN_FILE=artifacts/live-order-plan.json LIVE_READINESS_FILE=artifacts/live-readiness.json LIVE_AUDIT_ARTIFACT=artifacts/live-loop-audit.json LIVE_DEPLOY_ARTIFACT=artifacts/live-deploy-check.json LIVE_DECISION_ID=risk_decision_live_001 LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-first-order-check CONFIG=configs/live.local.yaml LIVE_DECISION_ID=risk_decision_live_001 LIVE_PENDING_SYMBOL=BTCUSDT LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-first-order-check CONFIG=configs/live.local.yaml LIVE_DECISION_ID=risk_decision_live_001 LIVE_PENDING_SYMBOL=BTCUSDT LIVE_OPS_POSITION_DRIFT=1 LIVE_OPS_POSITION_DRIFT_SYMBOLS=BTCUSDT,ETHUSDT LIVE_OPS_ACTIVATE_KILL_SWITCH_ON_POSITION_DRIFT_BLOCKED=1 LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-first-order-review CONFIG=configs/live.local.yaml LIVE_FIRST_ORDER_ARTIFACT_DIR=artifacts/live-first-order
make live-post-order-check CONFIG=configs/live.local.yaml LIVE_FIRST_ORDER_ARTIFACT_DIR=artifacts/live-first-order LIVE_OPS_SYMBOL=BTCUSDT
make live-ops-report CONFIG=configs/live.local.yaml LIVE_OPS_SYMBOL=BTCUSDT LIVE_OPS_FIRST_ORDER_REVIEW_ARTIFACT=artifacts/live-first-order/live-first-order-review.json LIVE_OPS_ALLOW_NO_PENDING=1 LIVE_OPS_ARTIFACT=artifacts/live-ops-report.json LIVE_OPS_FAIL_ON_NON_CLEAR=1
make live-ops-report CONFIG=configs/live.local.yaml LIVE_OPS_SYMBOL=BTCUSDT LIVE_OPS_POSITION_DRIFT=1 LIVE_OPS_POSITION_DRIFT_SYMBOLS=BTCUSDT,ETHUSDT LIVE_OPS_ACTIVATE_KILL_SWITCH_ON_POSITION_DRIFT_BLOCKED=1 LIVE_OPS_FAIL_ON_BLOCKED=1
make live-position-drift CONFIG=configs/live.local.yaml LIVE_DRIFT_SYMBOLS=BTCUSDT,ETHUSDT LIVE_DRIFT_ACTIVATE_KILL_SWITCH_ON_BLOCKED=1 LIVE_DRIFT_FAIL_ON_BLOCKED=1
make risk-kill-switch CONFIG=configs/live.local.yaml RISK_KILL_SWITCH_ACTION=state RISK_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-state.json
make risk-kill-switch CONFIG=configs/live.local.yaml RISK_KILL_SWITCH_ACTION=list RISK_KILL_SWITCH_LIMIT=20 RISK_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-events.json
make risk-kill-switch CONFIG=configs/live.local.yaml RISK_KILL_SWITCH_ACTION=activate RISK_KILL_SWITCH_REASON="operator emergency stop" RISK_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-activate.json
make risk-kill-switch CONFIG=configs/live.local.yaml RISK_KILL_SWITCH_ACTION=release RISK_KILL_SWITCH_REASON="operator verified recovery" RISK_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-release.json
make live-health CONFIG=configs/live.local.yaml LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_HEALTH_RUN_ID=live_loop_health_001
make live-loop CONFIG=configs/live.local.yaml LIVE_PLAN_FILE=artifacts/live-order-plan.json LIVE_READINESS_FILE=artifacts/live-readiness.json LIVE_KILL_SWITCH_ARTIFACT=artifacts/risk-kill-switch-state.json LIVE_AUDIT_ARTIFACT=artifacts/live-loop-audit.json LIVE_DEPLOY_ARTIFACT=artifacts/live-deploy-check.json LIVE_OPS_REPORT_FILE=artifacts/live-ops-report.json LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1
make live-loop CONFIG=configs/live.local.yaml LIVE_SELECT_PENDING=1 LIVE_PENDING_SYMBOL=BTCUSDT LIVE_SUBACCOUNT_CONFIRMED=1 LIVE_EXECUTE=1 LIVE_LOOP_RUN_ID=live_loop_001
make paper-enter PAPER_FILL_ID=paper_fill_001 PAPER_POSITION_ID=paper_position_001 PAPER_TICKET_ID=paper_ticket_001 PAPER_MID_PRICE=100000 PAPER_EXECUTION_AT=2026-07-16T12:00:00Z
make paper-fill PAPER_FILL_ID=paper_fill_001 PAPER_TICKET_ID=paper_ticket_001 PAPER_MID_PRICE=100000 PAPER_EXECUTION_AT=2026-07-16T12:00:00Z
make paper-settle PAPER_EVENT_ID=paper_equity_001 PAPER_CLOSE_ID=paper_close_001 PAPER_POSITION_ID=paper_position_001 PAPER_MID_PRICE=101000 PAPER_CLOSE_REASON=TAKE_PROFIT PAPER_EXECUTION_AT=2026-07-16T13:00:00Z
```

## Architecture Boundary

Exchange-specific code must stay under `internal/exchanges/bybit` when it is added. Business logic should consume internal domain models from `internal/marketdata`, not raw Bybit responses.

Autonomous strategy execution, ML, a visual dashboard, Telegram, advanced portfolio risk and automatic edge-decay actions remain outstanding. Domain strategies select/generate proposals without storage or execution. Authorized application generation verifies a reviewed PAPER binding and current persisted evidence before passing a database-derived snapshot to the signal journal; it cannot size or submit orders or authorize LIVE.
