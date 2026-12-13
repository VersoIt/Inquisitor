# Read-only dashboard API v1

The local monitoring command reads PostgreSQL. It does not migrate the database,
contact an exchange, submit orders, change approvals, disable strategies or accept
trading commands. It is not a public web server. The visual UI remains optional.

## Start

Use a migrated database and a dedicated reader login with schema USAGE, no write
privileges, and SELECT on just the tables below. Do not use the trading login or
pass exchange credentials. The example configuration keeps this command disabled.
In a separate local config set `monitoring.dashboard_api_enabled: true`, provide
`DATABASE_DSN` and a randomly generated `DASHBOARD_API_TOKEN` via the environment,
and run:

```powershell
go run ./cmd/dashboard-api -config configs/dashboard.local.yaml -port 8081
```

The token must contain 32-256 visible ASCII characters excluding spaces and commas.
Use at least 32 random bytes encoded as hex. Do not commit credentials, include
tokens in URLs or embed them in a browser bundle. The listener binds IPv4
loopback only. No CORS is enabled. A future UI can use a trusted same-origin
backend to authenticate users and add the token server-side. Do not forward
this plain HTTP listener onto the network.

Required tables:

- `hypotheses`, `research_runs`, `research_results`.
- `paper_validation_records`, `paper_validation_trades`, `paper_strategy_approvals`,
  `paper_order_tickets`, `paper_order_cancellations`, `paper_order_fills`,
  `paper_open_positions`, `paper_position_closes`, `paper_equity_events`.
- `live_order_submissions`, `live_order_acknowledgements`, `live_order_status_snapshots`,
  `live_position_snapshots`, `live_account_snapshots`, `live_loop_runs`.
- `risk_decisions`, `risk_kill_switch_events`.

Each request runs its reads in one read-only repeatable-read transaction. Different
requests can see different commits. The API omits raw YAML, file paths, run notes,
private exchange order IDs and config. Report summaries, risk reasons, balances
and positions remain sensitive. Render all returned text as plain text.

## HTTP contract

Only GET with one `Authorization: Bearer <token>` header and no body. Responses
are JSON with `Cache-Control: no-store`. Collections take optional `limit`
(default 25, range 1-100) and `before` (exclusive positive row ID). IDs and page
cursors are decimal strings, in descending database ID order, not time order.
The response is `{"items":[]}` when empty. When present, pass `next_before` as
`before` for the next page. Refresh from the first page to observe new records.

| Path | Projection |
| --- | --- |
| /v1/hypotheses | Name, version, status, content SHA256, last recorded matching result by exact content identity |
| /v1/reports | Recorded result index by run ID, hypothesis, version, status and outcome |
| /v1/report?run_id=... | Validated research-report/v1, including metrics, reasons and safety; not the separate walk-forward diagnostic archive |
| /v1/paper | Validation lifecycle, initial balance, last posted equity, open count, legacy trades and unrevoked grant count (not eligibility) |
| /v1/paper/positions | Open positions without a recorded close, entry price, quantity and open risk |
| /v1/live | Journaled submissions with nullable acknowledgement, latest matching exchange status, filled quantity and observation time |
| /v1/live/positions | Latest observation per exchange/category/symbol, including flat observations, mark, size, value and unrealised PnL |
| /v1/live/accounts | Latest equity and available balance per exchange/account type |
| /v1/live/runs | Recorded loop status, start/end, preflight flags and stop reason |
| /v1/risk/decisions | Recorded approvals and denials, strategy, mode, symbol and reason |
| /v1/risk/kill-switch | Events; current is determined by creation time then ID across all pages |
| /v1/edge?validation_id=... | Realized PAPER diagnostic described below |

Missing observations are not proof of zero exposure or a stopped process. Check
timestamps; this API reports stored state, not exchange freshness or a heartbeat.
Do not interpret the absence of a kill-switch event as proof of readiness.

```powershell
$headers = @{ Authorization = "Bearer $env:DASHBOARD_API_TOKEN" }
$api = 'http://127.0.0.1:8081/v1'
$page = Invoke-RestMethod "$api/reports?limit=10" -Headers $headers
if ($page.items.Count) {
    $id = [uri]::EscapeDataString($page.items[0].run_id)
    Invoke-RestMethod "$api/report?run_id=$id" -Headers $headers
}
```

Errors contain only an HTTP status description: 400 invalid request, 401 missing
or invalid credentials, 404 unknown route/record, 405 unsupported method, 500
encoding/response size failure, 503 saturated reader or unavailable/inconsistent
source, 504 request deadline. The server caps concurrent handlers performing
reads at eight, request contexts at five seconds, query strings at 1024 bytes
and published JSON at 4 MiB. The response cap is not a database memory bound.

## Edge diagnostic

This is an on-demand calculation for one validation, not a trading gate. With
`edge_decay.enabled: false`, the status is DISABLED and no ledger is read.
Otherwise the service reconciles the complete PAPER account ledger with its
closes and computes rolling 7/30/90-day windows plus the configured
`edge_decay.rolling_window_days` if different. The top-level status uses the
configured window. The time range is inclusive from UTC cutoff to observation.
Prior events establish the opening equity; peaks reset for each window.

Net outcomes determine profit factor (null without losses), win rate, quote
expectancy, peak-to-trough realized drawdown and trailing losing streak.
Breakeven breaks the streak. Deltas are recent minus the linked CANDIDATE
backtest; percentage differences are percentage points. The backtest must
precede PAPER planning, include costs, have a defined profit factor, quote
expectancy, nondegenerate win rate and positive measured drawdown. It is a
recorded reference, not independently verified strategy provenance.

- WARNING: profit factor below `edge_decay.min_recent_profit_factor` or
  drawdown above `edge_decay.max_recent_drawdown_pct`. Comparisons use exact
  cross-products, not rounded display values. Warnings survive thin samples.
- INSUFFICIENT_DATA: incomplete observation period, undefined profit factor,
  missing baseline, fewer than `research.min_trades` on either side or account
  blockers. Legacy simulations and unapplied closes suppress mixed results.
- NO_ALERT: none of these conditions were detected. Never trading permission.

No LIVE edge verdict, automatic actions, funding, R/slippage drift, portfolio
marks or meta-strategy selection are implied. The diagnostic does not write
events or implement `disable_on_decay`. Phase 10 remains incomplete.

## Verification

Run `go test -count=1 ./cmd/dashboard-api ./internal/app/dashboard ./internal/edge ./internal/storage/postgres`
with `POSTGRES_TEST_DSN` set to a disposable PostgreSQL URL. The integration
suite needs schema creation and CREATEROLE for a temporary SELECT-only login.
It exercises real loopback requests, read-only snapshot visibility, rollback
on corrupt data, ledger binding, current-state ordering, pagination, disabled
startup, malformed requests, authentication and shutdown. No real orders are used.
