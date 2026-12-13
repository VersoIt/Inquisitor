package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	d "github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/research"
)

type DashboardReader struct{ db *sql.DB }

func NewDashboardReader(db *sql.DB) *DashboardReader { return &DashboardReader{db: db} }

func dashboardRead[T any](ctx context.Context, db *sql.DB, read func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	result, err := read(tx)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, d.ErrNotFound
	}
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return result, nil
}

type projection struct {
	query string
	scan  func(*sql.Rows) (d.Item, error)
}

// Only these static projections may be queried. Never expose raw YAML, paths,
// credential settings, private exchange identifiers or entire journal payloads.
var dashboardViews = map[d.Collection]projection{
	d.Hypotheses: {
		`SELECT h.id,h.name,h.version,h.status,h.content_sha256,h.imported_at,last.run_id,last.outcome
 FROM hypotheses h LEFT JOIN LATERAL (
 SELECT x.run_id,x.outcome FROM research_runs r JOIN research_results x USING(run_id)
 WHERE r.hypothesis_name=h.name AND r.hypothesis_version=h.version AND r.hypothesis_content_sha256=h.content_sha256
 ORDER BY x.recorded_at DESC,x.id DESC LIMIT 1) last ON true
 WHERE ($1::bigint=0 OR h.id<$1) ORDER BY h.id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Hypothesis
			err := rows.Scan(&x.ID, &x.Name, &x.Version, &x.Status, &x.SHA256, &x.ImportedAt, &x.LastRunID, &x.LastOutcome)
			return x, err
		}},
	d.Reports: {
		`SELECT x.id,x.run_id,r.hypothesis_name,r.hypothesis_version,x.final_status,x.outcome,x.recorded_at
 FROM research_results x JOIN research_runs r USING(run_id)
 WHERE ($1::bigint=0 OR x.id<$1) ORDER BY x.id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.ReportSummary
			err := rows.Scan(&x.ID, &x.RunID, &x.Hypothesis, &x.Version, &x.Status, &x.Outcome, &x.RecordedAt)
			return x, err
		}},
	d.Paper: {
		`SELECT v.id,v.validation_id,v.run_id,v.status,v.planned_at,v.initial_balance::text,e.equity_after::text,e.occurred_at,
 (SELECT count(*) FROM paper_open_positions p LEFT JOIN paper_position_closes c USING(position_id)
 WHERE p.validation_id=v.validation_id AND c.close_id IS NULL),
 (SELECT count(*) FROM paper_validation_trades t WHERE t.validation_id=v.validation_id),
 (SELECT count(*) FROM paper_strategy_approvals a WHERE a.validation_id=v.validation_id AND a.revoked_at IS NULL)
 FROM paper_validation_records v LEFT JOIN LATERAL (
 SELECT equity_after,occurred_at FROM paper_equity_events WHERE validation_id=v.validation_id ORDER BY sequence_number DESC LIMIT 1) e ON true
 WHERE ($1::bigint=0 OR v.id<$1) ORDER BY v.id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Validation
			err := rows.Scan(&x.ID, &x.ValidationID, &x.RunID, &x.Status, &x.PlannedAt, &x.InitialBalance, &x.LastEquity, &x.LastClose, &x.ActivePositions, &x.LegacyTrades, &x.UnrevokedGrants)
			return x, err
		}},
	d.Positions: {
		`SELECT p.id,p.position_id,p.validation_id,p.symbol,p.side,p.quantity::text,p.entry_price::text,p.open_risk::text,p.opened_at
 FROM paper_open_positions p LEFT JOIN paper_position_closes c USING(position_id)
 WHERE c.close_id IS NULL AND ($1::bigint=0 OR p.id<$1) ORDER BY p.id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Position
			err := rows.Scan(&x.ID, &x.PositionID, &x.ValidationID, &x.Symbol, &x.Side, &x.Quantity, &x.EntryPrice, &x.OpenRisk, &x.OpenedAt)
			return x, err
		}},
	d.Live: {
		`SELECT s.id,s.submission_id,s.symbol,s.side,s.quantity::text,s.created_at,a.status,
 o.exchange_status,o.cumulative_executed_quantity::text,o.observed_at
 FROM live_order_submissions s LEFT JOIN live_order_acknowledgements a USING(submission_id)
 LEFT JOIN LATERAL (SELECT exchange_status,cumulative_executed_quantity,observed_at
 FROM live_order_status_snapshots WHERE exchange=s.exchange AND client_order_id=s.client_order_id
 AND symbol=s.symbol AND category=s.category AND exchange_order_id=a.exchange_order_id
 ORDER BY observed_at DESC,id DESC LIMIT 1) o ON true
 WHERE ($1::bigint=0 OR s.id<$1) ORDER BY s.id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Order
			err := rows.Scan(&x.ID, &x.SubmissionID, &x.Symbol, &x.Side, &x.Quantity, &x.SubmittedAt, &x.Acknowledgement, &x.ExchangeStatus, &x.Filled, &x.ObservedAt)
			return x, err
		}},
	d.LivePositions: {
		`SELECT id,exchange,category,symbol,open,side,size::text,position_value::text,mark_price::text,unrealised_pnl::text,observed_at
 FROM (SELECT DISTINCT ON (exchange,category,symbol) id,exchange,category,symbol,open,side,size,position_value,mark_price,unrealised_pnl,observed_at
 FROM live_position_snapshots ORDER BY exchange,category,symbol,observed_at DESC,id DESC) latest
 WHERE ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.LivePosition
			err := rows.Scan(&x.ID, &x.Exchange, &x.Category, &x.Symbol, &x.Open, &x.Side, &x.Size, &x.Value, &x.Mark, &x.UnrealisedPnL, &x.ObservedAt)
			return x, err
		}},
	d.LiveAccounts: {
		`SELECT id,exchange,account_type,total_equity::text,total_available_balance::text,observed_at
 FROM (SELECT DISTINCT ON (exchange,account_type) id,exchange,account_type,total_equity,total_available_balance,observed_at
 FROM live_account_snapshots ORDER BY exchange,account_type,observed_at DESC,id DESC) latest
 WHERE ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.LiveAccount
			err := rows.Scan(&x.ID, &x.Exchange, &x.Type, &x.Equity, &x.Available, &x.ObservedAt)
			return x, err
		}},
	d.LiveRuns: {
		`SELECT id,run_id,status,started_at,finished_at,preflight_checked,preflight_ready,stop_reason
 FROM live_loop_runs WHERE ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.LiveRun
			err := rows.Scan(&x.ID, &x.RunID, &x.Status, &x.StartedAt, &x.FinishedAt, &x.PreflightChecked, &x.PreflightReady, &x.StopReason)
			return x, err
		}},
	d.Decisions: {
		`SELECT id,decision_id,strategy_name,mode,symbol,approved,reason,created_at FROM risk_decisions
 WHERE ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Decision
			err := rows.Scan(&x.ID, &x.DecisionID, &x.Strategy, &x.Mode, &x.Symbol, &x.Approved, &x.Reason, &x.CreatedAt)
			return x, err
		}},
	d.Switches: {
		`SELECT id,event_id,active,id=(SELECT id FROM risk_kill_switch_events ORDER BY created_at DESC,id DESC LIMIT 1),
 source,reason,created_at FROM risk_kill_switch_events
 WHERE ($1::bigint=0 OR id<$1) ORDER BY id DESC LIMIT $2`,
		func(rows *sql.Rows) (d.Item, error) {
			var x d.Switch
			err := rows.Scan(&x.ID, &x.EventID, &x.Active, &x.Current, &x.Source, &x.Reason, &x.CreatedAt)
			return x, err
		}},
}

func (r *DashboardReader) List(ctx context.Context, q d.Query) ([]d.Item, error) {
	view, ok := dashboardViews[q.Collection]
	if !ok || q.Before < 0 || q.Limit < 1 || q.Limit > d.MaxLimit {
		return nil, fmt.Errorf("invalid dashboard request")
	}
	return dashboardRead(ctx, r.db, func(tx *sql.Tx) ([]d.Item, error) {
		rows, err := tx.QueryContext(ctx, view.query, q.Before, q.Limit+1)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := make([]d.Item, 0, q.Limit+1)
		for rows.Next() {
			item, err := view.scan(rows)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return items, rows.Err()
	})
}

func readDashboardReport(ctx context.Context, tx *sql.Tx, id string, at time.Time) (research.Report, error) {
	run, err := scanResearchRun(tx.QueryRowContext(ctx, `SELECT run_id,hypothesis_name,hypothesis_version,hypothesis_content_sha256,
 exchange,category,status,window_start,window_end,planned_at,symbols_json::text,intervals_json::text,'[]'
 FROM research_runs WHERE run_id=$1`, id))
	if err != nil {
		return research.Report{}, err
	}
	result, err := scanResearchResult(tx.QueryRowContext(ctx, `SELECT run_id,final_status,outcome,summary,metrics_json::text,reasons_json::text,recorded_at
 FROM research_results WHERE run_id=$1`, id))
	if err != nil {
		return research.Report{}, err
	}
	if run.Status != result.FinalStatus {
		return research.Report{}, fmt.Errorf("dashboard run/result status mismatch")
	}
	report, err := research.BuildReport(research.ReportInput{Run: run, Result: result, GeneratedAt: at})
	if err != nil {
		return research.Report{}, err
	}
	if err := research.ValidateReport(report); err != nil {
		return research.Report{}, err
	}
	return report, nil
}

func (r *DashboardReader) Report(ctx context.Context, id string, at time.Time) (research.Report, error) {
	return dashboardRead(ctx, r.db, func(tx *sql.Tx) (research.Report, error) { return readDashboardReport(ctx, tx, id, at) })
}

func (r *DashboardReader) Evidence(ctx context.Context, id string, at time.Time) (paper.AccountLedger, research.Report, error) {
	type evidence struct {
		ledger paper.AccountLedger
		report research.Report
	}
	e, err := dashboardRead(ctx, r.db, func(tx *sql.Tx) (evidence, error) {
		ledger, err := readAccountLedger(ctx, tx, paper.AccountLedgerQuery{ValidationID: id, AsOf: at})
		if err != nil {
			return evidence{}, err
		}
		report, err := readDashboardReport(ctx, tx, ledger.Validation.RunID, at)
		if errors.Is(err, sql.ErrNoRows) {
			return evidence{}, fmt.Errorf("missing dashboard baseline")
		}
		return evidence{ledger, report}, err
	})
	return e.ledger, e.report, err
}
