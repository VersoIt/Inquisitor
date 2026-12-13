package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
)

func seedWalkForward(t *testing.T, ctx context.Context, db *sql.DB, symbols []string) research.Run {
	t.Helper()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	spec := hypothesis.Hypothesis{Name: "snapshot_command", Version: "v1", Status: hypothesis.StatusDraft, Description: "Snapshot command fixture", Thesis: "Synthetic feature source test",
		Market: hypothesis.MarketScope{Exchange: "bybit", Category: "linear", Symbols: symbols, Intervals: []string{"1"}}, Regime: hypothesis.RegimeScope{Allowed: []string{"RANGE"}, Blocked: []string{"NO_TRADE"}}, Direction: hypothesis.DirectionLong,
		Signals: []hypothesis.SignalRule{{Name: "ma", Description: "Complete MA", Feature: "trend.ma20", Operator: ">", Value: "0"}}, Risk: hypothesis.RiskRules{MaxRiskPerTradePct: 0.25, MinConfidence: 70, RequireStopLoss: true}, Validation: hypothesis.ValidationRules{MinTrades: 100, RequireOutOfSample: true, RequireWalkForward: true, RequireRegimeAnalysis: true}, Costs: hypothesis.CostRules{IncludeFees: true, IncludeSpread: true, IncludeSlippage: true}}
	raw, err := yaml.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec, err = hypothesis.ParseYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	h, err := hypothesis.NewRecord(spec, "snapshot-test.yaml", raw, at.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewHypothesisRepository(db).UpsertHypotheses(ctx, []hypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	r, err := research.NewPlannedRun(research.PlanInput{RunID: "snapshot_command_run", HypothesisName: h.Name, HypothesisVersion: h.Version, HypothesisContentSHA256: h.ContentSHA256, Exchange: "bybit", Category: "linear", Symbols: symbols, Intervals: []string{"1"}, WindowStart: at.Add(-6 * time.Minute), WindowEnd: at, PlannedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewResearchRunRepository(db).UpsertRuns(ctx, []research.Run{r}); err != nil {
		t.Fatal(err)
	}
	var candles []marketdata.Candle
	for i := 0; i < 306; i++ {
		openAt := r.WindowStart.Add(time.Duration(i-300) * time.Minute)
		candles = append(candles, marketdata.Candle{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", OpenTime: openAt, CloseTime: openAt.Add(time.Minute), Open: decimal.NewFromInt(100), High: decimal.NewFromInt(110), Low: decimal.NewFromInt(90), Close: decimal.NewFromInt(101).Add(decimal.NewFromInt(int64(i % 20)).Shift(-2)), Volume: decimal.NewFromInt(10), Turnover: decimal.NewFromInt(1000), IsClosed: true})
	}
	for _, symbol := range symbols {
		if symbol == "BTCUSDT" {
			continue
		}
		for _, c := range candles[:306] {
			c.Symbol = symbol
			if symbol == "ETHUSDT" {
				c.Close = c.Close.Sub(decimal.NewFromInt(3))
			}
			candles = append(candles, c)
		}
	}
	if _, err := postgres.NewCandleRepository(db).UpsertCandles(ctx, candles); err != nil {
		t.Fatal(err)
	}
	var states []regime.State
	var trades []marketdata.PublicTrade
	var books []marketdata.OrderbookSnapshot
	for i := 0; i < 6; i++ {
		entry := r.WindowStart.Add(time.Duration(i) * time.Minute)
		states = append(states, regime.State{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", OpenTime: entry.Add(-time.Minute), CloseTime: entry, CalculatedAt: entry, Regime: regime.RegimeRange, CandidateRegime: regime.RegimeRange, Confidence: 80, Reasons: []string{"synthetic"}})
		trades = append(trades, marketdata.PublicTrade{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", TradeID: fmt.Sprintf("snapshot_%d", i), Side: "Buy", Price: decimal.NewFromInt(100), Quantity: decimal.NewFromInt(1), TradeTime: entry.Add(-time.Millisecond), Sequence: int64(i + 1)})
		books = append(books, marketdata.OrderbookSnapshot{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Depth: 1, Bids: []marketdata.OrderbookLevel{{Price: decimal.NewFromInt(99), Quantity: decimal.NewFromInt(1)}}, Asks: []marketdata.OrderbookLevel{{Price: decimal.NewFromInt(101), Quantity: decimal.NewFromInt(1)}}, BestBid: decimal.NewFromInt(99), BestAsk: decimal.NewFromInt(101), Spread: decimal.NewFromInt(2), SpreadBPS: decimal.NewFromInt(200), UpdateID: int64(i + 1), Sequence: int64(i + 1), ExchangeTime: entry.Add(-time.Millisecond), MatchingEngineTime: entry.Add(-time.Millisecond), CreatedAt: entry.Add(-time.Millisecond)})
	}
	for _, symbol := range symbols {
		if symbol == "BTCUSDT" || symbol == "SOLUSDT" {
			continue
		}
		for i := range 6 {
			s, tr, b := states[i], trades[i], books[i]
			s.Symbol, tr.Symbol, b.Symbol = symbol, symbol, symbol
			tr.TradeID = symbol + tr.TradeID
			states = append(states, s)
			trades = append(trades, tr)
			books = append(books, b)
		}
	}
	if _, err := postgres.NewRegimeStateRepository(db).UpsertStates(ctx, states); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewPublicTradeRepository(db).InsertPublicTrades(ctx, trades); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewOrderbookSnapshotRepository(db).CreateOrderbookSnapshots(ctx, books); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSnapshotCommandUsesRealFeatureSourcesWithoutPoolFallback(t *testing.T) {
	db, dsn := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r := seedWalkForward(t, ctx, db, []string{"BTCUSDT"})
	costs, err := backtest.NewCostModel(0, 0, 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The pinned tx owns the only connection. Any accidentally pooled reader in
	// the production feature/research wiring would block until the deadline.
	db.SetMaxOpenConns(1)
	var output bytes.Buffer
	err = execute(ctx, newSnapshotHoldingRunner(db, appfeatures.DefaultServiceConfig()), app.HoldingWalkForwardRequest{
		RunID: r.RunID, TrainBars: 2, TestBars: 2, MinTrainTrades: 1, Holdings: []int{1, 2},
		InitialEquity: decimal.NewFromInt(1000), Quantity: decimal.NewFromInt(1), Costs: costs,
		SummaryVersion: backtest.FixedSummaryVersion, TrainLedgerVersion: app.HoldingTrainLedgerVersion,
		ExecutionVersion: backtest.FixedExecutionVersion, CandleArchiveVersion: research.HoldingCandleArchiveVersion,
		BenchmarkVersion: backtest.BenchmarkVersion,
	}, &output)
	if err != nil {
		t.Fatal(err)
	}
	var report app.HoldingWalkForwardResult
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.SourceSnapshot == nil || !report.SourceSnapshot.ReadOnly || report.SourceSnapshot.Isolation != "repeatable read" || len(report.Windows) != 2 || report.Windows[0].SelectedHolding == 0 || report.Windows[0].Test == nil || report.PaperTradingAllowed || report.LiveTradingAllowed {
		t.Fatal("wrong snapshot report", report)
	}
	if db.Stats().InUse != 0 {
		t.Fatal("snapshot connection still leased during JSON output")
	}
	if report.ParameterStability == nil || report.ParameterStability.Version != research.HoldingParameterStabilityVersion || len(report.ParameterStability.Windows) != len(report.Windows) || report.ParameterStability.SelectedWindows != 2 {
		t.Fatal("snapshot command omitted train sensitivity", report.ParameterStability)
	}
	archive, err := research.NewHoldingDiagnostic("real_feature_ledger_check", output.Bytes(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	proof, err := app.VerifyHoldingReviewConsistency(ctx, archive)
	if err != nil || proof.TestTrades < 2 || proof.Version != app.HoldingReviewConsistencyVersion || proof.TestSummaries != 2 || proof.SourceCandles != 6 || proof.CandleReferenceTrades != proof.TrainTrades+proof.TestTrades || proof.ActivitySamples != 6 {
		t.Fatal("real feature test ledger did not reconcile", proof, err)
	}
	if report.Validation == nil || report.Validation.Status != research.HoldingInconclusive || report.Validation.Stability != nil {
		t.Fatal("missing policy or disabled gates claimed combined pass", report.Validation)
	}
	if proof.BenchmarkVersion != backtest.BenchmarkVersion || proof.BenchmarkWindows != 2 || report.Windows[0].TestBenchmark == nil {
		t.Fatal("snapshot omitted buy-and-hold comparisons", proof)
	}
	for i, window := range report.Windows {
		if report.ParameterStability.Windows[i].SelectedHolding != window.SelectedHolding || report.ParameterStability.Windows[i].WindowIndex != window.Window.Index {
			t.Fatal("snapshot sensitivity disagrees with actual train selection")
		}
	}
	var results int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_results").Scan(&results); err != nil || results != 0 {
		t.Fatal("diagnostic wrote research results", results, err)
	}

	t.Setenv("DATABASE_DSN", dsn)
	for _, stage := range []string{"success", "stdout_failure", "receipt_failure"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.json")
			var stdout, diagnostics bytes.Buffer
			var out io.Writer = &stdout
			var diag io.Writer = &diagnostics
			if stage == "stdout_failure" {
				out = failingWriter{}
			}
			if stage == "receipt_failure" {
				diag = failingWriter{}
			}
			err := run(ctx, []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-run-id", r.RunID, "-train-bars", "2", "-test-bars", "2", "-holdings", "1,2", "-min-train-trades", "1", "-report-path", path}, out, diag)
			if stage == "success" && err != nil || stage != "success" && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatal("wrong archived command outcome", err)
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal("published report lost", readErr)
			}
			var saved app.HoldingWalkForwardResult
			if err := json.Unmarshal(raw, &saved); err != nil || saved.SourceSnapshot == nil || saved.ParameterStability == nil || saved.SourceRun.RunID != r.RunID || saved.PaperTradingAllowed || saved.LiveTradingAllowed {
				t.Fatal("saved report lost validation evidence or granted trading", err)
			}
			digest := sha256.Sum256(raw)
			receipt := filesystem.ReportReceipt{Path: path, Bytes: int64(len(raw)), SHA256: hex.EncodeToString(digest[:])}
			if stage != "stdout_failure" {
				assertSavedWalkForwardReport(t, receipt, stdout.Bytes())
			}
			if stage != "receipt_failure" && diagnostics.String() != fmt.Sprintf("walk-forward report saved: path=%q bytes=%d sha256=%s\n", receipt.Path, receipt.Bytes, receipt.SHA256) {
				t.Fatal("missing exact saved-report receipt", diagnostics.String())
			}
		})
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_results").Scan(&results); err != nil || results != 0 {
		t.Fatal("file publication wrote research results", results, err)
	}
	var diagnosticCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_holding_diagnostics").Scan(&diagnosticCount); err != nil || diagnosticCount != 0 {
		t.Fatal("default read-only command wrote diagnostic journal", diagnosticCount, err)
	}
	journal := postgres.NewHoldingDiagnosticRepository(db)
	for _, stage := range []string{"success", "stdout_failure", "receipt_failure"} {
		t.Run("journal_"+stage, func(t *testing.T) {
			id := "journal_command_" + stage
			path := filepath.Join(t.TempDir(), "report.json")
			args := []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-run-id", r.RunID, "-train-bars", "2", "-test-bars", "2", "-holdings", "1,2", "-min-train-trades", "1", "-diagnostic-id", id, "-report-path", path}
			var stdout, diagnostics bytes.Buffer
			var out io.Writer = &stdout
			var diag io.Writer = &diagnostics
			if stage == "stdout_failure" {
				out = failingWriter{}
			}
			if stage == "receipt_failure" {
				diag = failingWriter{}
			}
			err := run(ctx, args, out, diag)
			if stage == "success" && err != nil || stage != "success" && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatal("wrong journal command outcome", err)
			}
			stored, err := journal.GetHoldingDiagnostic(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			checked, err := app.VerifyHoldingReviewConsistency(ctx, stored)
			if err != nil || checked.BenchmarkVersion != backtest.BenchmarkVersion || checked.BenchmarkWindows != 2 {
				t.Fatal("CLI journal lost benchmark evidence", checked, err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, stored.ReportJSON) {
				t.Fatal("journal and file bytes differ", err)
			}
			if stage != "stdout_failure" && !bytes.Equal(stdout.Bytes(), stored.ReportJSON) {
				t.Fatal("journal and stdout differ")
			}
			if stage != "receipt_failure" && (!strings.Contains(diagnostics.String(), `id="`+id+`" inserted=true`) || !strings.Contains(diagnostics.String(), "sha256="+stored.ReportSHA256)) {
				t.Fatal("missing committed journal receipt", diagnostics.String())
			}
			// Rerunning the evaluation produces a new snapshot, not an idempotent
			// retry of the original bytes. It must not replace the first record.
			args[len(args)-1] = filepath.Join(t.TempDir(), "retry.json")
			var retryOut, retryDiag bytes.Buffer
			if err := run(ctx, args, &retryOut, &retryDiag); !errors.Is(err, research.ErrHoldingDiagnosticConflict) || retryOut.Len() != 0 || retryDiag.Len() != 0 {
				t.Fatal("new snapshot replaced committed evidence", err)
			}
			again, err := journal.GetHoldingDiagnostic(ctx, id)
			if err != nil || !bytes.Equal(again.ReportJSON, stored.ReportJSON) || !again.RecordedAt.Equal(stored.RecordedAt) {
				t.Fatal("conflict changed first record", err)
			}
		})
	}
	t.Run("journal_survives_file_failure_after_snapshot_commit", func(t *testing.T) {
		failure := errors.New("file publication failed")
		runner := &journalHoldingRunner{runner: newSnapshotHoldingRunner(db, appfeatures.DefaultServiceConfig()), journal: journal, id: "journal_file_failure", clock: clock.SystemClock{}}
		publisher := reportPublishFunc(func(context.Context, string, func(io.Writer) error) (filesystem.ReportReceipt, error) {
			return filesystem.ReportReceipt{}, failure
		})
		var stdout bytes.Buffer
		_, err := executeWithReport(ctx, runner, app.HoldingWalkForwardRequest{RunID: r.RunID, TrainBars: 2, TestBars: 2, MinTrainTrades: 1, Holdings: []int{1, 2}, InitialEquity: decimal.NewFromInt(1000), Quantity: decimal.NewFromInt(1), Costs: costs}, &stdout, filepath.Join(t.TempDir(), "report.json"), publisher)
		if !errors.Is(err, failure) || stdout.Len() != 0 || runner.receipt.DiagnosticID != runner.id {
			t.Fatal("file error hid journal commit", runner.receipt, err)
		}
		stored, err := journal.GetHoldingDiagnostic(ctx, runner.id)
		if err != nil || stored.ReportSHA256 != runner.receipt.ReportSHA256 {
			t.Fatal("committed journal lost after file failure", err)
		}
	})
	t.Run("predeclared_policy_survives_journal_and_file", func(t *testing.T) {
		dir := t.TempDir()
		policyPath := filepath.Join(dir, "policy.json")
		reportPath := filepath.Join(dir, "report.json")
		policy := research.HoldingStabilityPolicy{Version: research.HoldingStabilityPolicyVersion, MinWindows: 2, MinNeighborRetentionPct: "50", MaxSelectionChangeBPS: 0}
		raw, err := json.Marshal(policy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(policyPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, diag bytes.Buffer
		if err := run(ctx, []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-run-id", r.RunID, "-train-bars", "2", "-test-bars", "2", "-holdings", "1,2", "-min-train-trades", "1", "-stability-policy", policyPath, "-diagnostic-id", "journal_stability_policy", "-report-path", reportPath}, &stdout, &diag); err != nil {
			t.Fatal(err)
		}
		stored, err := journal.GetHoldingDiagnostic(ctx, "journal_stability_policy")
		if err != nil {
			t.Fatal(err)
		}
		var saved app.HoldingWalkForwardResult
		if err := json.Unmarshal(stored.ReportJSON, &saved); err != nil || saved.Settings.StabilityPolicy == nil || *saved.Settings.StabilityPolicy != policy || saved.Validation == nil || saved.Validation.Stability == nil || saved.Validation.Stability.Policy != policy {
			t.Fatal("policy not frozen in stored evidence", err)
		}
		verified, err := app.VerifyHoldingReviewConsistency(ctx, stored)
		if err != nil || saved.Settings.SummaryVersion != backtest.FixedSummaryVersion || verified.SummaryVersion != backtest.FixedSummaryVersion || verified.TestSummaries != 2 || verified.TestTrades < 2 || verified.TrainLedgerVersion != app.HoldingTrainLedgerVersion || verified.TrainSummaries != 4 || verified.TrainTrades < 4 {
			t.Fatal("CLI did not freeze/reconcile test statistics", verified, err)
		}
		if saved.Settings.ExecutionVersion != backtest.FixedExecutionVersion || verified.ExecutionVersion != backtest.FixedExecutionVersion || verified.ExecutionTrades != verified.TrainTrades+verified.TestTrades {
			t.Fatal("CLI did not freeze/reconcile modeled execution", verified)
		}
		if saved.CandleArchive == nil || verified.SourceCandles != 6 || verified.CandleReferenceTrades != verified.ExecutionTrades || verified.CandleArchiveSHA256 != saved.CandleArchive.SHA256 {
			t.Fatal("CLI did not archive complete snapshot candles or bind prices", verified)
		}
		// Both winners lie at the declared two-candidate grid edges, so the
		// required +/-1 neighborhood cannot be certified from these sources.
		if saved.Validation.Stability.Status != research.HoldingInconclusive || saved.Validation.Status != research.HoldingInconclusive || saved.PaperTradingAllowed || saved.LiveTradingAllowed {
			t.Fatal("incomplete policy/R evidence claimed pass", saved.Validation)
		}
		if !bytes.Equal(stdout.Bytes(), stored.ReportJSON) {
			t.Fatal("journal lost exact policy/report bytes")
		}
		file, err := os.ReadFile(reportPath)
		if err != nil || !bytes.Equal(file, stored.ReportJSON) {
			t.Fatal("file differs from policy journal", err)
		}
		if err := os.WriteFile(policyPath, []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
		again, err := journal.GetHoldingDiagnostic(ctx, "journal_stability_policy")
		if err != nil || !bytes.Equal(again.ReportJSON, stored.ReportJSON) {
			t.Fatal("later policy-file edits changed archive", err)
		}
	})
	var sourceStatus string
	if err := db.QueryRowContext(ctx, "SELECT status FROM research_runs WHERE run_id=$1", r.RunID).Scan(&sourceStatus); err != nil || sourceStatus != string(r.Status) {
		t.Fatal("journal changed source lifecycle", sourceStatus, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_results").Scan(&results); err != nil || results != 0 {
		t.Fatal("journal created research decision", results, err)
	}
}
