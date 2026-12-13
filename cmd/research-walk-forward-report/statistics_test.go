package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/shopspring/decimal"
)

func fixedStatisticsDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	return statisticsDiagnostic(t, false, false)
}

func capturedTrainDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	return statisticsDiagnostic(t, true, false)
}

func modeledExecutionDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	return statisticsDiagnostic(t, true, true)
}

func sourceCandleDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	d := modeledExecutionDiagnostic(t)
	var r app.HoldingWalkForwardResult
	if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
		t.Fatal(err)
	}
	r.Settings.CandleArchiveVersion = research.HoldingCandleArchiveVersion
	r.SettingsSHA256 = statisticsSettingsHash(t, r)
	duration, err := marketdata.IntervalDuration(r.Plan.Interval)
	if err != nil {
		t.Fatal(err)
	}
	var rows []marketdata.Candle
	for at := r.SourceRun.WindowStart; at.Before(r.SourceRun.WindowEnd); at = at.Add(duration) {
		rows = append(rows, marketdata.Candle{Exchange: r.SourceRun.Exchange, Category: r.SourceRun.Category, Symbol: r.SourceRun.Symbols[0], Interval: r.Plan.Interval, OpenTime: at, CloseTime: at.Add(duration), Open: decimal.NewFromInt(100), High: decimal.NewFromInt(102), Low: decimal.NewFromInt(99), Close: decimal.NewFromInt(101), Volume: decimal.NewFromInt(1), Turnover: decimal.NewFromInt(101), IsClosed: true})
	}
	a, err := research.NewHoldingCandleArchive(context.Background(), r.SourceRun, rows)
	if err != nil {
		t.Fatal(err)
	}
	r.CandleArchive = &a
	return encodeStatisticsDiagnostic(t, r, "archive_source_candles_001", d.RecordedAt)
}

func tradeActivityDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	d := sourceCandleDiagnostic(t)
	var r app.HoldingWalkForwardResult
	if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
		t.Fatal(err)
	}
	attach := func(s *app.HoldingWalkForwardSample, rows []research.RegimeTrade) {
		var trades []backtest.RoundTrip
		for _, row := range rows {
			trades = append(trades, row.Trade)
		}
		a, err := backtest.AnalyzeTradeActivity(context.Background(), r.Settings.InitialEquity, s.Start, s.End, trades)
		if err != nil {
			t.Fatal(err)
		}
		s.Metrics.TradeActivity = &a
	}
	for i := range r.Windows {
		w := &r.Windows[i]
		for j := range w.Training {
			attach(&w.Training[j].Sample, w.Training[j].Ledger.Rows)
		}
		attach(w.Test, w.TestTrades)
	}
	return encodeStatisticsDiagnostic(t, r, "archive_trade_activity_001", d.RecordedAt)
}

func statisticsDiagnostic(t *testing.T, captureTrain, modeledExecution bool) research.HoldingDiagnostic {
	t.Helper()
	legacy := archivedDiagnostic(t)
	var r app.HoldingWalkForwardResult
	if err := json.Unmarshal(legacy.ReportJSON, &r); err != nil {
		t.Fatal(err)
	}
	r.Settings.SummaryVersion = backtest.FixedSummaryVersion
	if captureTrain {
		r.Settings.TrainLedgerVersion = app.HoldingTrainLedgerVersion
	}
	if modeledExecution {
		r.Settings.ExecutionVersion = backtest.FixedExecutionVersion
	}
	r.SettingsSHA256 = statisticsSettingsHash(t, r)
	r.SkippedWindows, r.UncheckedWindows, r.TestNetPnL = 0, len(r.Windows), decimal.NewFromInt(2)
	var training []research.HoldingWindowTraining
	var statuses []research.HoldingReviewStatus
	// Synthetic selected samples exercise archive consistency, not market causality.
	sample := func(start, end time.Time, holding int) (app.HoldingWalkForwardSample, []research.RegimeTrade) {
		input := backtest.RoundTripInput{Direction: backtest.DirectionLong, EntryTime: start, ExitTime: start.Add(time.Duration(holding) * time.Minute), EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.NewFromInt(101), Quantity: r.Settings.Quantity, Costs: r.Settings.Costs}
		var trade backtest.RoundTrip
		var err error
		if modeledExecution {
			trade, err = backtest.EvaluateRoundTripFixed(context.Background(), input)
		} else {
			trade, err = backtest.EvaluateRoundTrip(input)
		}
		if err != nil {
			t.Fatal(err)
		}
		summary, err := backtest.SummarizeRoundTripsFixed(context.Background(), r.Settings.InitialEquity, []backtest.RoundTrip{trade})
		if err != nil {
			t.Fatal(err)
		}
		rows := []research.RegimeTrade{{Trade: trade, EntryRegime: regime.RegimeTrendUp}}
		groups, err := research.SummarizeRegimePerformance(context.Background(), rows)
		if err != nil {
			t.Fatal(err)
		}
		outliers, err := research.SummarizeOutlierRobustness(context.Background(), []backtest.RoundTrip{trade}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		_, _ = h.Write([]byte(research.HoldingWalkForwardVersion + "\n" + app.BoundedWindowVersion + "\n"))
		if err := json.NewEncoder(h).Encode(rows[0]); err != nil {
			t.Fatal(err)
		}
		m := research.Metrics{Trades: 1, RegimeStates: 480, ExpectedRegimeStates: 480, RegimeCoveragePct: 100, FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true, RegimeAnalysisIncluded: true, GrossProfit: "1", GrossLoss: "0", TotalFees: "0", NetPnL: "1", Expectancy: "1", ProfitFactor: "0", WinRatePct: 100, InitialEquity: "1000", FinalEquity: "1001", RegimePerformance: &groups, OutlierRobustness: &outliers}
		return app.HoldingWalkForwardSample{Start: start, End: end, Summary: summary, Metrics: m, Coverage: app.RegimeCoverage{Expected: 480, Observed: 480, Percent: 100, Pairs: 1}, LedgerSHA256: hex.EncodeToString(h.Sum(nil))}, rows
	}
	for i := range r.Windows {
		w := &r.Windows[i]
		var scores []research.HoldingTrainScore
		for j := range w.Training {
			candidate := &w.Training[j]
			captured, rows := sample(w.Window.TrainStart, w.Window.TrainEnd, candidate.HoldingCandles)
			candidate.Sample = captured
			if captureTrain {
				candidate.Ledger = &app.HoldingTrainLedger{Rows: rows}
			}
			scores = append(scores, research.HoldingTrainScore{HoldingCandles: candidate.HoldingCandles, Trades: 1, NetPnL: "1"})
		}
		captured, rows := sample(w.Window.TestStart, w.Window.TestEnd, 1)
		w.SelectedHolding, w.Test, w.TestTrades, w.Reason = 1, &captured, rows, ""
		var err error
		w.TestGates, err = research.EvaluateMetricsGates(captured.Metrics, r.AppliedTestGates)
		if err != nil {
			t.Fatal(err)
		}
		training = append(training, research.HoldingWindowTraining{WindowIndex: w.Window.Index, Scores: scores})
		statuses = append(statuses, research.HoldingInconclusive)
	}
	sensitivity, err := research.BuildHoldingParameterStability(context.Background(), r.Plan, training)
	if err != nil {
		t.Fatal(err)
	}
	review, err := research.EvaluateHoldingWalkForwardReview(context.Background(), r.Plan, training, nil, statuses)
	if err != nil {
		t.Fatal(err)
	}
	r.ParameterStability, r.Validation = &sensitivity, &review
	if modeledExecution {
		return encodeStatisticsDiagnostic(t, r, "archive_modeled_execution_001", legacy.RecordedAt)
	}
	if captureTrain {
		return encodeStatisticsDiagnostic(t, r, "archive_captured_train_001", legacy.RecordedAt)
	}
	return encodeStatisticsDiagnostic(t, r, "archive_fixed_statistics_001", legacy.RecordedAt)
}

func statisticsSettingsHash(t *testing.T, r app.HoldingWalkForwardResult) string {
	t.Helper()
	h, err := research.ExperimentHash(struct {
		Version  string
		Run      research.Run
		Settings app.HoldingWalkForwardRequest
	}{research.HoldingWalkForwardVersion, r.SourceRun, r.Settings})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func encodeStatisticsDiagnostic(t *testing.T, r app.HoldingWalkForwardResult, id string, at time.Time) research.HoldingDiagnostic {
	t.Helper()
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	d, err := research.NewHoldingDiagnostic(id, append(raw, '\n'), at)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRequiredTestStatisticsFailBeforePublicationAndPreserveOutputRecovery(t *testing.T) {
	for _, stage := range []string{"verified", "legacy", "forged", "unknown_version", "stdout_failure", "publisher_failure"} {
		t.Run(stage, func(t *testing.T) {
			d := fixedStatisticsDiagnostic(t)
			if stage == "legacy" {
				d = archivedDiagnostic(t)
			} else if stage == "forged" || stage == "unknown_version" {
				var r app.HoldingWalkForwardResult
				if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
					t.Fatal(err)
				}
				if stage == "forged" {
					r.Windows[0].Test.Summary.Expectancy = decimal.RequireFromString("0.5")
					r.Windows[0].Test.Metrics.Expectancy = "0.5"
				} else {
					r.Settings.SummaryVersion = "unknown-v99"
					r.SettingsSHA256 = statisticsSettingsHash(t, r)
				}
				d = encodeStatisticsDiagnostic(t, r, d.DiagnosticID, d.RecordedAt)
			}
			o := options{diagnosticID: d.DiagnosticID, reportPath: filepath.Join(t.TempDir(), "report.json"), verifyReview: true, requireTestStatistics: true}
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout_failure" {
				writer = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			publisher := publishFunc(func(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
				if stage == "publisher_failure" {
					return filesystem.ReportReceipt{}, io.ErrClosedPipe
				}
				return filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes).WriteNew(ctx, path, encode)
			})
			r, err := execute(context.Background(), readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) { return d, nil }), o, writer, publisher)
			if stage == "legacy" || stage == "forged" || stage == "unknown_version" {
				if err == nil || out.Len() != 0 || !reflect.DeepEqual(r, outputReceipts{}) {
					t.Fatal("unverified statistics published evidence", r, err)
				}
			} else {
				if stage == "verified" {
					if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
						t.Fatal("strict export changed bytes", err)
					}
				} else if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal("output failure hidden", err)
				}
				if r.Review == nil || r.Review.TestSummaries != 2 || r.Review.TestTrades != 2 || r.Review.SummaryVersion != backtest.FixedSummaryVersion {
					t.Fatal("verification/receipt lost", r, err)
				}
				var diag bytes.Buffer
				if err := writeReceipts(&diag, r); err != nil || !strings.Contains(diag.String(), `summary_version="`+backtest.FixedSummaryVersion+`" test_summaries=2`) {
					t.Fatal(diag.String(), err)
				}
			}
			if stage == "verified" || stage == "stdout_failure" {
				raw, err := os.ReadFile(o.reportPath)
				if err != nil || !bytes.Equal(raw, d.ReportJSON) {
					t.Fatal("saved bytes changed/lost", err)
				}
			} else if _, err := os.Lstat(o.reportPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("failed verification/publication created a file", err)
			}
		})
	}
	if _, err := parseOptions([]string{"-diagnostic-id", "archive_report_001", "-require-test-statistics"}); err == nil {
		t.Fatal("strict verification accepted without verify-review")
	}
	if _, err := execute(context.Background(), nil, options{requireTestStatistics: true}, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "requires verify-review") {
		t.Fatal("invalid strict call reached storage", err)
	}
	var out, diag bytes.Buffer
	if err := run(context.Background(), []string{"-config", "must-not-be-read", "-diagnostic-id", "archive_report_001", "-require-test-statistics"}, &out, &diag); err == nil || strings.Contains(err.Error(), "configuration") || out.Len() != 0 || diag.Len() != 0 {
		t.Fatal("invalid strict flags reached config/output", err)
	}
}
