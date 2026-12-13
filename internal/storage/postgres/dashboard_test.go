package postgres_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	d "github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/live"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

func dashboardService(db *sql.DB) d.Service {
	return d.Service{Reader: postgres.NewDashboardReader(db), Policy: edge.Policy{Days: 30, MinTrades: 2, MinProfitFactor: decimal.NewFromInt(1), MaxDrawdownPct: decimal.NewFromInt(8)}}
}

func dashboardReadOnlyDB(t *testing.T, db *sql.DB, dsn string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := u.Query().Get("search_path")
	if !regexp.MustCompile("^inquisitor_test_[a-f0-9]{16}$").MatchString(schema) {
		t.Fatal("requires isolated schema and URL DSN")
	}
	role := schema + "_dashboard"
	if _, err := db.ExecContext(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'dashboard_test_only'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, stmt := range []string{"DROP OWNED BY " + role, "DROP ROLE " + role} {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				t.Error(err)
			}
		}
	})
	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA " + schema + " TO " + role,
		"GRANT SELECT ON paper_strategy_approvals,live_position_snapshots,live_account_snapshots,live_loop_runs TO " + role,
		"GRANT SELECT ON hypotheses,research_runs,research_results,paper_validation_records,paper_validation_trades,paper_open_positions,paper_position_closes,paper_equity_events,paper_order_tickets,paper_order_cancellations,paper_order_fills,live_order_submissions,live_order_acknowledgements,live_order_status_snapshots,risk_decisions,risk_kill_switch_events TO " + role,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	u.User = url.UserPassword(role, "dashboard_test_only")
	reader, err := postgres.Open(ctx, config.DatabaseConfig{DSN: u.String(), MaxOpenConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	if _, err := reader.ExecContext(ctx, "UPDATE hypotheses SET status=status WHERE false"); err == nil {
		t.Fatal("dashboard role can write")
	}
	return reader
}

func TestDashboardReadOnlyProjections(t *testing.T) {
	db, dsn := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	applyMigrations(t, ctx, db)
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	h := testHypothesisRecord(t, at.Add(-time.Hour))
	if _, err := postgres.NewHypothesisRepository(db).UpsertHypotheses(ctx, []hypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	run := testResearchRun(t, at)
	run.HypothesisContentSHA256 = h.ContentSHA256
	run.Notes = []string{"private_note_marker"}
	repo := postgres.NewResearchRunRepository(db)
	if _, err := repo.UpsertRuns(ctx, []research.Run{run}); err != nil {
		t.Fatal(err)
	}
	result := candidateResearchResult(t, run.RunID, at)
	result.Metrics.ProfitFactorDefined = true
	result.Metrics.ProfitFactor = "1.25"
	result.Metrics.Expectancy = "2.5"
	result.Metrics.WinRatePct = 60
	result.Metrics.MaxDrawdownPct = 6
	final, err := research.FinalizeRun(run, result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RecordResult(ctx, final, result); err != nil {
		t.Fatal(err)
	}
	v := testPaperValidationRecord(at.Add(time.Hour))
	if _, err := postgres.NewPaperValidationRepository(db).RecordValidation(ctx, v); err != nil {
		t.Fatal(err)
	}
	sub := testLiveOrderSubmission(at)
	if _, err := postgres.NewRiskDecisionRepository(db).RecordDecision(ctx, testLiveRiskDecisionForSubmission(at.Add(-time.Second), sub)); err != nil {
		t.Fatal(err)
	}
	journal := postgres.NewLiveOrderJournalRepository(db)
	if _, err := journal.RecordOrderSubmission(ctx, sub); err != nil {
		t.Fatal(err)
	}
	switches := postgres.NewRiskKillSwitchRepository(db)
	for i := 0; i < 3; i++ {
		e := testKillSwitchEvent(at.Add(-time.Duration(i)*time.Minute), i == 0)
		e.EventID += "_" + strconv.Itoa(i)
		if _, err := switches.AppendKillSwitchEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	reader := dashboardReadOnlyDB(t, db, dsn)
	s := dashboardService(reader)
	get := func(view d.Collection) d.Item {
		t.Helper()
		page, err := s.List(ctx, d.Query{Collection: view, Limit: 1})
		if err != nil || len(page.Items) != 1 {
			t.Fatal(view, page, err)
		}
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"raw_yaml", "source_path", "private_note_marker", sub.ClientOrderID, "bybit_order_sqlmock_0001"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("private field returned", secret)
			}
		}
		return page.Items[0]
	}
	if row := get(d.Hypotheses).(d.Hypothesis); row.LastRunID == nil || *row.LastRunID != run.RunID || *row.LastOutcome != "CANDIDATE" {
		t.Fatal(row)
	}
	if row := get(d.Reports).(d.ReportSummary); row.RunID != run.RunID || row.Hypothesis != h.Name {
		t.Fatal(row)
	}
	if row := get(d.Paper).(d.Validation); row.LastEquity != nil || row.ActivePositions != 0 || row.ValidationID != v.ValidationID {
		t.Fatal(row)
	}
	if row := get(d.Decisions).(d.Decision); !row.Approved || row.Mode != "LIVE" {
		t.Fatal(row)
	}
	if row := get(d.Live).(d.Order); row.Acknowledgement != nil || row.ExchangeStatus != nil || row.Filled != nil {
		t.Fatal("invented exchange state", row)
	}
	if _, err := journal.RecordOrderAcknowledgement(ctx, testLiveOrderAcknowledgement(at.Add(time.Second), live.OrderStatusAccepted)); err != nil {
		t.Fatal(err)
	}
	for _, lag := range []int{5, 3} {
		if _, err := journal.RecordPositionSnapshot(ctx, testLivePositionSnapshot(at.Add(time.Duration(lag)*time.Second))); err != nil {
			t.Fatal(err)
		}
		if _, err := journal.RecordAccountSnapshot(ctx, testLiveAccountSnapshot(at.Add(time.Duration(lag)*time.Second))); err != nil {
			t.Fatal(err)
		}
		if _, err := journal.RecordOrderStatusSnapshot(ctx, testLiveOrderStatusSnapshot(at.Add(time.Duration(lag)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
	if row := get(d.Live).(d.Order); row.ObservedAt == nil || !row.ObservedAt.Equal(at.Add(5*time.Second)) || *row.Filled != "0.25" || *row.ExchangeStatus != "FILLED" {
		t.Fatal(row)
	}
	if rows, err := s.List(ctx, d.Query{Collection: d.Positions, Limit: 10}); err != nil || len(rows.Items) != 0 || rows.Items == nil {
		t.Fatal(rows, err)
	}
	if _, err := postgres.NewLiveLoopJournalRepository(db).RecordLiveLoopRunStarted(ctx, testLiveLoopRunStarted(at)); err != nil {
		t.Fatal(err)
	}
	if row := get(d.LiveRuns).(d.LiveRun); row.Status != "RUNNING" || row.FinishedAt != nil {
		t.Fatal(row)
	}
	if row := get(d.LivePositions).(d.LivePosition); !row.Open || !row.ObservedAt.Equal(at.Add(5*time.Second)) {
		t.Fatal(row)
	}
	if row := get(d.LiveAccounts).(d.LiveAccount); !row.ObservedAt.Equal(at.Add(5 * time.Second)) {
		t.Fatal(row)
	}
	for _, view := range []d.Collection{d.LivePositions, d.LiveAccounts} {
		page, err := s.List(ctx, d.Query{Collection: view, Before: get(view).Cursor(), Limit: 1})
		if err != nil || len(page.Items) != 0 {
			t.Fatal("pagination resurrected obsolete state", page, err)
		}
	}
	q := d.Query{Collection: d.Switches, Limit: 2}
	page, err := s.List(ctx, q)
	if err != nil || len(page.Items) != 2 || page.NextBefore == "" || page.Items[0].(d.Switch).Current {
		t.Fatal(page, err)
	}
	q.Before, err = strconv.ParseInt(page.NextBefore, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.List(ctx, q)
	if err != nil || len(last.Items) != 1 || last.NextBefore != "" || !last.Items[0].(d.Switch).Current || !last.Items[0].(d.Switch).Active {
		t.Fatal(last, err)
	}
	asOf := at.Add(2 * time.Hour)
	report, err := s.Reader.Report(ctx, run.RunID, asOf)
	if err != nil || len(report.Run.Notes) != 0 || report.Result.Metrics.Trades != 150 || report.Safety.LiveTradingAllowed {
		t.Fatal(report, err)
	}
	status, err := s.Edge(ctx, v.ValidationID, asOf)
	if err != nil || status.Status != "INSUFFICIENT_DATA" || len(status.Windows) != 3 || status.Baseline == nil || status.Baseline.ProfitFactor.String() != "1.25" {
		t.Fatal(status, err)
	}
	if _, err := s.Edge(ctx, "missing", asOf); !errors.Is(err, d.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Reader.Report(ctx, "' OR true --", asOf); !errors.Is(err, d.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{trades}','-1') WHERE run_id=$1`, run.RunID); err != nil {
		t.Fatal(err)
	}
	if bad, err := s.Reader.Report(ctx, run.RunID, asOf); err == nil || bad.Run.RunID != "" {
		t.Fatal("invalid report escaped", bad, err)
	}
	if got, err := s.Edge(ctx, v.ValidationID, asOf); err == nil || got.RunID != "" {
		t.Fatal("invalid baseline escaped", got, err)
	}
	if reader.Stats().InUse != 0 {
		t.Fatal("reader connection leaked")
	}
}
