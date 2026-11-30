# Specification Audit: 2026-11-30

Audited code: `3a12f9edf8b9655235bf23ef1db8774e244c70a5`.
Specification: original **MASTER TECHNICAL SPECIFICATION v2.0**, not a reduced MVP.
Source attachment: `pasted-text.txt`, SHA256
`e1fea5714229cf2d378f386bbf9b1b56802608f5c36bc3bbfe638872898f207d`.

## Result And Meaning

The reproducible roadmap checklist contains **128 entries**: 86 implementation
items and 42 acceptance items from section 34, all 12 phases included.

- **72 complete: 56.25% of checklist entries.**
- **42 partial: 32.8125%.** They are NOT counted as complete.
- **14 missing: 10.9375%.** No implementation satisfying that item was found.
- **56 not closed: 43.75%.** This includes unfinished parts of existing modules.

These are exact counts of reviewed checklist classifications, NOT an objectively
exact percentage of all engineering effort, a deadline, or a deployment score.
Individual requirements differ greatly in size. Sections 9-33 supply the detailed
conditions used to avoid giving full credit to superficially present modules;
this checklist does not separately count every schema field or repeated rule.
Optional/future items (Python, ML, Redis, HTML reports, visual dashboard UI and
funding strategy) do not create extra mandatory roadmap entries. Phase 12's
read-only API IS included, even though a visual dashboard is deferred.

The earlier conversational 40%/60%-remaining numbers were not measured. They are
superseded by this baseline, not evidence that code was lost or suddenly written.
Future progress reports must name their checklist/version and actual changed rows.

## Rules

The accompanying [CSV](spec-audit-2026-11-30.csv) records the exact source line,
original requirement, phase, implementation/acceptance kind, evidence key and gap.
Every row was checked against the unchanged source attachment; no `Do NOT
implement` bullet was counted. Implementation and acceptance are separate entries
because the specification lists both; they are not independent units of effort.

`score=1` means implemented with relevant automated evidence within the stated
component scope. `0.5` is a PARTIAL marker, not a claim that half the work is done.
`0` means missing. The headline is `count(score == 1) / 128`, NOT the sum of scores.
Tests or a config flag alone do not prove a missing business lifecycle exists.
Mock-exchange tests establish behavior under modeled responses, not real exchange
acceptance. No requirement was credited because a production order was submitted.

| Phase | Complete | Partial | Missing | Total |
| --- | ---: | ---: | ---: | ---: |
| 1 Foundation/data | 18 | 0 | 0 | 18 |
| 2 Realtime | 11 | 2 | 0 | 13 |
| 3 Features/regime | 8 | 2 | 0 | 10 |
| 4 Research/backtest | 5 | 9 | 0 | 14 |
| 5 Validation/approval | 1 | 5 | 1 | 7 |
| 6 Strategies/selector | 8 | 1 | 0 | 9 |
| 7 Risk/Kill Switch | 11 | 2 | 0 | 13 |
| 8 Paper trading | 5 | 6 | 0 | 11 |
| 9 Live micro | 5 | 7 | 0 | 12 |
| 10 Edge/meta | 0 | 3 | 4 | 7 |
| 11 Portfolio | 0 | 4 | 3 | 7 |
| 12 Read-only API | 0 | 1 | 6 | 7 |
| **Total** | **72** | **42** | **14** | **128** |

Phase 1's roadmap items are implemented. That does not mean a fully containerized
application deployment, clean production acceptance or the complete platform is
finished: Compose currently provisions PostgreSQL, not the whole application.
Zero complete items in a later phase does not imply zero useful supporting code;
its partial contributions are retained explicitly instead of erased.

## Material Research Gaps Found

1. **Expectancy unit mismatch.**
   [PaperApprovalPolicy](../internal/config/approval.go) maps `min_expectancy_r`
   into `MinExpectancy`. The [gate](../internal/research/gates.go) compares this to
   `Metrics.Expectancy`, while [summary calculation](../internal/backtest/metrics.go)
   defines expectancy as net currency PnL divided by trade count, not R-multiples.
   Passing this threshold is not proof of meeting the specified expectancy in R.
   An explicit R metric and unit-correct gate are required before crediting full
   statistical approval. This audit documents the issue; it does not fix it.
2. **Regime coverage is not regime performance analysis.**
   [backtestSummaryMetrics](../internal/app/research/backtest.go) sets
   `RegimeAnalysisIncluded = coverage.Missing == 0`. The gate accepts that boolean.
   Having every regime observation does not establish per-regime PF, expectancy,
   drawdown or an identified regime-specific edge. The aggregate flag must not be
   presented as completion of the original regime-analysis requirement.
3. **Fixed folds are not the full specified walk-forward process.**
   [SummarizeRoundTripsByWalkForward](../internal/backtest/metrics.go) partitions
   existing trades. [summarizeBacktestWalkForward](../internal/app/research/backtest.go)
   gates those folds, but does not choose parameters on each train window then
   test them on its next unseen window. Parameter-stability reporting is missing.
4. **The generic split does not purge crossing positions.**
   [SummarizeRoundTripsBySplit](../internal/backtest/metrics.go) assigns a trade
   using only entry time. A trade entering before the split and exiting after it
   contributes its future outcome to in-sample metrics. The generic generator
   does not receive the split cutoff to prevent such a position. Causal feature
   and next-bar entry checks exist, but do not solve this train-boundary problem.
5. **The research surface is smaller than the full specification.**
   [Metrics](../internal/research/result.go) and [Summary](../internal/backtest/metrics.go)
   omit multiple requested measures, including Sharpe, Sortino, Calmar and proper
   R-based performance. General hypothesis-configured protective/trailing exits,
   outlier dependence checks and exact research-to-production code/config/data
   linkage are incomplete. The separate trend experiment has protective exits
   and a buy-and-hold comparison; that does not make them universal engine features.

Green tests confirm their current assertions, not these missing semantics.

## Cross-Cutting Specification Limits

- **Data/exchange, sections 8-11:** candles, trades, book snapshots and regimes are
  persisted. Ticker models contain funding/OI values, but historical funding/OI
  series, their storage/collection and derivative feature family were not found.
  [MarketDataClient](../internal/exchanges/exchange.go) exposes time/instruments/
  klines, not the entire specified public/private exchange surface. Existing
  private adapters do not imply cancel-order/fee-rate support is complete.
- **Hypothesis/research, sections 12-16:** YAML import/rules and durable rejected
  runs exist. The hypothesis model itself supports DRAFT, with reviewed PAPER
  authority in a separate grant model; this is not the complete specified
  DRAFT-to-LIVE-to-EDGE_DECAYED lifecycle. See the research issues above.
- **Risk/execution, sections 17-28:** pure risk checks, persistent stop, immutable
  journals and validation-local admission fencing exist. All automatic Kill Switch
  triggers, shared capital reservations, marked/open portfolio risk, live per-fill
  accounting/exits and the integrated PAPER-to-LIVE authority remain incomplete.
  A supplied `EdgeDecayed` flag or exposure number is not a computed source.
- **Monitoring/reporting/security, sections 29-33:** operator health/ops CLI and
  JSON/Markdown reports exist. The specified HTTP `/health` endpoint and dashboard
  API were not found. Neither were a unified monitoring service or top-level panic
  recovery/automatic protection for every required trigger. Default live-off,
  ENV confirmation and secret-safe connection errors exist, but full key-permission
  verification, real account/subaccount policy and deployment security have not
  been independently certified by this audit. Alerts/UI/HTML marked optional in
  the specification are not treated as missing mandatory implementations.
- **Quality gates, sections 35-36:** a clean deployment/sustained market run is not
  established by repository tests. No accepted 30-day live-data PAPER run or
  1-3-month live-micro validation evidence was identified. The frozen real-history
  trend candidate remains REJECTED. Code coverage of roadmap entries is not
  permission to trade, scale, or claim a validated profitable strategy.

## Evidence Index

These keys apply to the individual CSV rows; partial rows name the missing piece.
References describe checked behavior, not exhaustive security/formal verification.

| Key | Implementation | Automated evidence |
| --- | --- | --- |
| P1 | `internal/config`, `internal/logger`, `docker-compose.yml`, migrations 001-003, `internal/app/backfill`, `internal/exchanges/bybit/rest`, `cmd/backfill`, `README.md` | Config validation; paginated backfill/rejected responses; candle validation/gaps; REST mock responses; PostgreSQL candle/repository/migration tests |
| P2 | `cmd/collector/main.go`, `cmd/collector/runner.go`, `internal/app/realtime`, `internal/exchanges/bybit/websocket`, `internal/marketdata/realtime`, migration 004 | Collector payload persistence tests; heartbeat/reconnect/cancellation tables; parser/topic tests; orderbook snapshot/delta/reset and stale/spread tests |
| P3 | `internal/features`, `internal/app/features`, `internal/regime`, `internal/app/regime`, migration 005 | Price/trend/volatility/volume/microstructure/quality tests; as-of assembly; regime confidence/bad-data fallback; stored regime tests |
| P4 | `internal/hypothesis`, `internal/app/hypothesis`, `internal/app/research`, `internal/backtest`, `internal/research`, migrations 006-009 | Parser/validator/import; cost and round-trip tests; rule backtests; split/metrics/report tests; frozen trend experiment/diagnostic tests |
| P5 | `internal/backtest/metrics.go`, `internal/app/research/backtest.go`, `internal/research/gates.go`, `internal/strategy/approval.go`, `internal/config/approval.go` | Fixed-fold and gate tables; weak-OOS/failed-fold rejection; authorization evidence/revocation tests; no complete parameter-stability implementation |
| P6 | `internal/strategy/{strategy,signal,selector,trend,mean_reversion,breakout,audit}.go`, `internal/app/strategy/generation.go`, migration 026 | Every-regime selection; signal/risk-intent validation; concrete strategy tables; generation persists trade/NO_TRADE before returning; immutable signal repository tests |
| P7 | `internal/risk`, `internal/app/risk`, `internal/config/risk.go`, migrations 013-016 | Risk limits/decimal and instrument boundaries; entry-cost reserve evidence; stop/stale/Kill Switch refusal; decision/stop journal tests |
| P8 | `internal/paper`, `internal/app/paper`, sourced strategy services, `cmd/paper-*`, migrations 010-020 and 027-031 | DB-backed managed signal/fill/open/close/equity; cancellation/fill race; rollback/retries; revocation; account fencing and historical receipt compatibility |
| P9 | `internal/live`, `internal/app/live`, private Bybit REST adapters, `cmd/live-*`, migrations 021-025 | Mock exchange submission/status/account/position; duplicate prevention; preflight/handoff/deploy guards; stopped loops; persisted reconciliation/audit tests |
| P10 | `internal/strategy/selector.go`, `internal/strategy/generation.go`, config `EdgeDecay` | Selector rejects provided disabled/decayed state; no rolling detector or persisted computed actions found |
| P11 | `internal/risk/engine.go`, `internal/paper/account.go`, `internal/app/paper/account.go` | Supplied exposure caps and validation-local flat account tests; no global open-risk aggregation/reservations found |
| P12 | Existing application/repository/report boundaries | No required HTTP read API found; CLI/repositories do not receive endpoint credit |

## Verification Performed

- Re-read the original roadmap and substantive module requirements, rather than
  accepting older status prose as implementation evidence.
- Inspected production types, wiring, calculations, migrations and corresponding
  tests. Checked absence claims across production Go files and migration inventory.
- Matched every CSV source line and requirement string to the original attachment;
  checked checklist completeness/uniqueness against the parsed roadmap.
- `go test -count=1 ./...`: PASS, with `POSTGRES_TEST_DSN` pointing to an isolated
  disposable PostgreSQL 17 container; no production DB or real order was used.
- `go vet ./...`: PASS. Race testing of the affected trading/storage packages was
  already PASS for the same audited code in the immediately preceding slice; this
  audit did not rerun it or claim a repository-wide race pass.

No production business code was changed by this audit. The temporary test database
was stopped after verification. Repository docs/checklist are the audit output.

## Next Work, In Order

1. Correct research evidence semantics: R expectancy, train-boundary purging,
   actual regime-performance reporting, trained walk-forward/stability, outlier
   checks and code/config provenance. Add failing regression tests before fixes.
2. Complete one autonomous PAPER signal-to-settlement worker with marked account,
   scoped/global reservations and complete automatic risk-stop wiring. Retain the
   immutable recovery/cancellation contracts already implemented.
3. Run and record the clean-deployment and sustained live-data PAPER acceptance
   gates; a rejected candidate must remain rejected, not be enabled for a demo.
4. Complete edge/meta, portfolio, read-only API and remaining live lifecycle work.
   Actual LIVE micro and scaling remain behind their original time/evidence gates.
