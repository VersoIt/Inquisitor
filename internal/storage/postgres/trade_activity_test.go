package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	domainhypothesis "github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

func TestResearchTradeActivityRoundTripAndCorruptEvidenceFailClosed(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	ctx := context.Background()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	h := testHypothesisRecord(t, at.Add(-time.Hour))
	if _, err := postgres.NewHypothesisRepository(db).UpsertHypotheses(ctx, []domainhypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	run := testResearchRun(t, at)
	run.HypothesisName, run.HypothesisVersion, run.HypothesisContentSHA256 = h.Name, h.Version, h.ContentSHA256
	run.WindowStart, run.WindowEnd = at.Add(-4*time.Minute), at
	repo := postgres.NewResearchRunRepository(db)
	if _, err := repo.UpsertRuns(ctx, []research.Run{run}); err != nil {
		t.Fatal(err)
	}
	var trades []backtest.RoundTrip
	for i, close := range []int64{98, 105} {
		entry := run.WindowStart.Add(time.Duration(i*2) * time.Minute)
		trade, err := backtest.EvaluateRoundTripFixed(ctx, backtest.RoundTripInput{Direction: backtest.DirectionLong, EntryTime: entry, ExitTime: entry.Add(time.Minute), EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.NewFromInt(close), Quantity: decimal.NewFromInt(1), Costs: backtest.CostModel{SlippageConservativeFactor: decimal.NewFromInt(1)}})
		if err != nil {
			t.Fatal(err)
		}
		trades = append(trades, trade)
	}
	a, err := backtest.AnalyzeTradeActivity(ctx, decimal.NewFromInt(1000), run.WindowStart, run.WindowEnd, trades)
	if err != nil {
		t.Fatal(err)
	}
	result, err := research.NewResult(research.ResultInput{RunID: run.RunID, FinalStatus: research.StatusCompleted, Outcome: research.OutcomeInconclusive, Summary: "Synthetic activity persistence fixture", RecordedAt: at,
		Metrics: research.Metrics{TradeActivity: &a, Trades: 2, GrossProfit: "5", GrossLoss: "2", NetPnL: "3", TotalFees: "0", InitialEquity: "1000", FinalEquity: "1003", FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true, RegimeAnalysisIncluded: true}})
	if err != nil {
		t.Fatal(err)
	}
	finalRun, err := research.FinalizeRun(run, result)
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := repo.RecordResult(ctx, finalRun, result); err != nil || stats.ResultInserted != 1 {
		t.Fatal(stats, err)
	}
	loaded, err := repo.ListResults(ctx, research.ResultQuery{RunID: run.RunID})
	if err != nil || len(loaded) != 1 || loaded[0].Metrics.TradeActivity == nil {
		t.Fatal(loaded, err)
	}
	want, _ := json.Marshal(a)
	got, _ := json.Marshal(loaded[0].Metrics.TradeActivity)
	if !bytes.Equal(want, got) {
		t.Fatal("JSONB changed trade activity", string(got))
	}
	metrics, err := json.Marshal(result.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, value string }{
		{"duration", "{trade_activity,exposure_pct}", `"999"`},
		{"money_binding", "{net_pnl}", `"999"`},
		{"future_version", "{trade_activity,version}", `"future-v99"`},
		{"unsafe_numeric", "{trade_activity,average_win_quote}", `"1e2147483647"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.ExecContext(ctx, "UPDATE research_results SET metrics_json=jsonb_set($2::jsonb,$3::text[],$4::jsonb) WHERE run_id=$1", run.RunID, string(metrics), tc.path, tc.value); err != nil {
				t.Fatal(err)
			}
			rows, err := repo.ListResults(ctx, research.ResultQuery{RunID: run.RunID})
			if err == nil || len(rows) != 0 {
				t.Fatal("corrupt persisted activity returned evidence", rows, err)
			}
		})
	}
	if _, err := db.ExecContext(ctx, "UPDATE research_results SET metrics_json=$2::jsonb WHERE run_id=$1", run.RunID, string(metrics)); err != nil {
		t.Fatal(err)
	}
	bad := result
	bad.Metrics.TradeActivity = backtest.CloneTradeActivity(&a)
	bad.Metrics.TradeActivity.Start = bad.Metrics.TradeActivity.Start.Add(time.Hour)
	bad.Metrics.TradeActivity.End = bad.Metrics.TradeActivity.End.Add(time.Hour)
	if _, err := repo.RecordResult(ctx, finalRun, bad); err == nil {
		t.Fatal("activity for another period was persisted")
	}
	if _, err := db.ExecContext(ctx, "UPDATE research_results SET metrics_json=metrics_json-'trade_activity' WHERE run_id=$1", run.RunID); err != nil {
		t.Fatal(err)
	}
	loaded, err = repo.ListResults(ctx, research.ResultQuery{RunID: run.RunID})
	if err != nil || len(loaded) != 1 || loaded[0].Metrics.TradeActivity != nil {
		t.Fatal("legacy result was not readable or acquired fake activity", loaded, err)
	}
	var approvals int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM paper_strategy_approvals").Scan(&approvals); err != nil || approvals != 0 {
		t.Fatal("activity persistence created permission", approvals, err)
	}
}
