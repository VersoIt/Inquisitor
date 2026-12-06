package postgres_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/features"
	domainhypothesis "github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

// Persistence sources are real; signal features remain explicit synthetic inputs.
type walkForwardFeatures struct{}

func (walkForwardFeatures) Compute(context.Context, appfeatures.ComputeRequest) (appfeatures.FeatureSet, error) {
	return appfeatures.FeatureSet{Trend: []features.TrendFeatures{{MA20: decimal.NewFromInt(101), MA50: decimal.NewFromInt(100), Complete: true}}}, nil
}

func TestHoldingWalkForwardPostgresSourcesRemainReadOnly(t *testing.T) {
	ctx := context.Background()
	db, _ := testutil.IsolatedPostgres(t)
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	h := testHypothesisRecord(t, at.Add(-time.Hour))
	raw := []byte(strings.Replace(h.RawYAML, "    - RANGE", "    - TREND_UP", 1))
	spec, err := domainhypothesis.ParseYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	h, err = domainhypothesis.NewRecord(spec, h.SourcePath, raw, h.ImportedAt)
	if err != nil {
		t.Fatal(err)
	}
	hypotheses := postgres.NewHypothesisRepository(db)
	if _, err := hypotheses.UpsertHypotheses(ctx, []domainhypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	run, err := research.NewPlannedRun(research.PlanInput{RunID: "holding_walk_forward_001", HypothesisName: h.Name, HypothesisVersion: h.Version, HypothesisContentSHA256: h.ContentSHA256, Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at.Add(-6 * time.Minute), WindowEnd: at, PlannedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	// This read-only path may inspect a finalized source without reissuing it.
	run.Status = research.StatusCompleted
	runs := postgres.NewResearchRunRepository(db)
	if _, err := runs.UpsertRuns(ctx, []research.Run{run}); err != nil {
		t.Fatal(err)
	}
	var states []regime.State
	var candles []marketdata.Candle
	for i, prices := range [][2]int64{{100, 90}, {110, 111}, {100, 102}, {100, 103}, {100, 104}, {100, 105}} {
		entry := run.WindowStart.Add(time.Duration(i) * time.Minute)
		states = append(states, regime.State{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", OpenTime: entry.Add(-time.Minute), CloseTime: entry, CalculatedAt: entry, Regime: regime.RegimeTrendUp, CandidateRegime: regime.RegimeTrendUp, Confidence: 80, Reasons: []string{"synthetic"}})
		open, close := decimal.NewFromInt(prices[0]), decimal.NewFromInt(prices[1])
		candles = append(candles, marketdata.Candle{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", OpenTime: entry, CloseTime: entry.Add(time.Minute), Open: open, Close: close, High: decimal.Max(open, close).Add(decimal.NewFromInt(1)), Low: decimal.Min(open, close).Sub(decimal.NewFromInt(1)), Volume: decimal.NewFromInt(10), Turnover: decimal.NewFromInt(1000), IsClosed: true})
	}
	regimes, candleRepo := postgres.NewRegimeStateRepository(db), postgres.NewCandleRepository(db)
	if _, err := regimes.UpsertStates(ctx, states); err != nil {
		t.Fatal(err)
	}
	if _, err := candleRepo.UpsertCandles(ctx, candles); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := db.QueryRowContext(ctx, "SELECT row_to_json(r)::text FROM research_runs r WHERE run_id=$1", run.RunID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	costs, err := backtest.NewCostModel(0, 0, 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	s := app.NewService(hypotheses, runs, app.WithRegimeRepository(regimes), app.WithCandleRepository(candleRepo), app.WithFeatureAssembler(walkForwardFeatures{}), app.WithResultRecorder(runs))
	got, err := s.EvaluateHoldingWalkForward(ctx, app.HoldingWalkForwardRequest{RunID: run.RunID, TrainBars: 2, TestBars: 2, Holdings: []int{1, 2}, MinTrainTrades: 1, InitialEquity: decimal.NewFromInt(1000), Quantity: decimal.NewFromInt(1), Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 2 || got.Windows[0].SelectedHolding != 2 || got.Windows[1].SelectedHolding != 1 || got.TestNetPnL.String() != "12" || got.PaperTradingAllowed || got.LiveTradingAllowed || got.AllTestGatesPassed {
		t.Fatal("wrong diagnostic", got)
	}
	if got.ParameterStability == nil || got.ParameterStability.Version != research.HoldingParameterStabilityVersion || got.ParameterStability.SelectedWindows != 2 || got.ParameterStability.SelectionChanges != 1 || got.ParameterStability.ConsecutiveSelectedPairs != 1 {
		t.Fatal("database-backed train sensitivity missing or inconsistent", got.ParameterStability)
	}
	var after string
	if err := db.QueryRowContext(ctx, "SELECT row_to_json(r)::text FROM research_runs r WHERE run_id=$1", run.RunID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("source research run was rewritten")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_results").Scan(&count); err != nil || count != 0 {
		t.Fatal("read-only evaluation persisted a result", count, err)
	}
}
