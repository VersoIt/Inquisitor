package research

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

const HoldingReviewConsistencyVersion = "holding-review-consistency-v8"

type HoldingReviewConsistency struct {
	Version               string
	DiagnosticID          string
	ReportSHA256          string
	SettingsSHA256        string
	ReviewStatus          domain.HoldingReviewStatus
	Windows               int
	TestTrades            int
	SummaryVersion        string
	TestSummaries         int
	TrainLedgerVersion    string
	TrainTrades           int
	TrainSummaries        int
	ExecutionVersion      string
	ExecutionTrades       int
	CandleArchiveVersion  string
	CandleArchiveSHA256   string
	SourceCandles         int
	CandleReferenceTrades int
	ActivitySamples       int
	BenchmarkVersion      string
	BenchmarkWindows      int
}

// VerifyHoldingReviewConsistency checks summaries, metrics and captured trade rows.
// Modeled execution is checked over captured mids, not authenticated market data.
func VerifyHoldingReviewConsistency(ctx context.Context, d domain.HoldingDiagnostic) (HoldingReviewConsistency, error) {
	if err := ctx.Err(); err != nil {
		return HoldingReviewConsistency{}, err
	}
	if len(d.ReportJSON) == 0 || len(d.ReportJSON) > domain.MaxHoldingDiagnosticBytes || !utf8.Valid(d.ReportJSON) {
		return HoldingReviewConsistency{}, fmt.Errorf("review consistency requires bounded UTF-8 input")
	}
	r, err := decodeHoldingReview(ctx, d.ReportJSON)
	if err != nil {
		return HoldingReviewConsistency{}, fmt.Errorf("decode review consistency input: %w", err)
	}
	if err := domain.ValidateHoldingDiagnostic(d); err != nil {
		return HoldingReviewConsistency{}, err
	}
	if r.Validation == nil {
		return HoldingReviewConsistency{}, fmt.Errorf("archived Validation is missing; plain export remains available")
	}
	if r.SourceRun.RunID != d.SourceRunID || r.Settings.RunID != d.SourceRunID || len(r.SourceRun.Symbols) != 1 || len(r.SourceRun.Intervals) != 1 {
		return HoldingReviewConsistency{}, fmt.Errorf("review source identity mismatch")
	}
	if err := validateHoldingWalkForwardRequest(r.Settings); err != nil {
		return HoldingReviewConsistency{}, err
	}
	hash, err := holdingSettingsFingerprint(r.SourceRun, r.Settings)
	if err != nil || hash != r.SettingsSHA256 || hash != d.SettingsSHA256 {
		return HoldingReviewConsistency{}, fmt.Errorf("review settings fingerprint mismatch")
	}
	p := domain.HoldingWalkForwardPlan{Start: r.SourceRun.WindowStart, End: r.SourceRun.WindowEnd, Interval: r.SourceRun.Intervals[0], TrainBars: r.Settings.TrainBars, TestBars: r.Settings.TestBars, MinTrainTrades: r.Settings.MinTrainTrades, Holdings: r.Settings.Holdings}
	if !p.Start.Equal(r.Plan.Start) || !p.End.Equal(r.Plan.End) || p.Interval != r.Plan.Interval || p.TrainBars != r.Plan.TrainBars || p.TestBars != r.Plan.TestBars || p.MinTrainTrades != r.Plan.MinTrainTrades || !slices.Equal(p.Holdings, r.Plan.Holdings) {
		return HoldingReviewConsistency{}, fmt.Errorf("review plan does not match frozen settings")
	}
	windows, err := domain.HoldingWalkForwardWindows(p)
	if err != nil {
		return HoldingReviewConsistency{}, err
	}
	if len(r.Windows) != len(windows) {
		return HoldingReviewConsistency{}, fmt.Errorf("review window coverage mismatch")
	}
	policy := r.Settings.TestGates
	policy.RequireOutOfSample, policy.RequireWalkForward = false, false
	if !holdingJSONEqual(policy, r.AppliedTestGates) {
		return HoldingReviewConsistency{}, fmt.Errorf("applied test gates differ from frozen policy")
	}
	var training []domain.HoldingWindowTraining
	var statuses []domain.HoldingReviewStatus
	passed, failed, skipped, unchecked := 0, 0, 0, 0
	net := decimal.Zero
	testTrades := 0
	testSummaries := 0
	trainTrades, trainSummaries := 0, 0
	activitySamples := 0
	for i, w := range r.Windows {
		if err := ctx.Err(); err != nil {
			return HoldingReviewConsistency{}, err
		}
		if !sameHoldingWindow(w.Window, windows[i]) || len(w.Training) != len(p.Holdings) {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d structure mismatch", i+1)
		}
		scores := make([]domain.HoldingTrainScore, 0, len(p.Holdings))
		for j, t := range w.Training {
			if t.HoldingCandles != p.Holdings[j] {
				return HoldingReviewConsistency{}, fmt.Errorf("window %d train grid order/coverage mismatch", i+1)
			}
			if err := verifyHoldingSample(t.Sample, w.Window.TrainStart, w.Window.TrainEnd, p.TrainBars, r.Settings.InitialEquity); err != nil {
				return HoldingReviewConsistency{}, fmt.Errorf("window %d train sample: %w", i+1, err)
			}
			if r.Settings.TrainLedgerVersion != "" {
				if t.Ledger == nil {
					return HoldingReviewConsistency{}, fmt.Errorf("window %d train holding %d ledger missing", i+1, t.HoldingCandles)
				}
				if err := verifyHoldingLedger(ctx, t.Sample, t.Ledger.Rows, r.Settings, p.Interval, t.HoldingCandles); err != nil {
					return HoldingReviewConsistency{}, fmt.Errorf("window %d train holding %d ledger: %w", i+1, t.HoldingCandles, err)
				}
				trainTrades += len(t.Ledger.Rows)
				trainSummaries++
				if t.Sample.Metrics.TradeActivity != nil {
					activitySamples++
				}
			} else if t.Ledger != nil {
				return HoldingReviewConsistency{}, fmt.Errorf("train ledger present without frozen ledger version")
			}
			count := t.Sample.Summary.Trades
			if t.Sample.Coverage.Missing != 0 {
				count = 0
			}
			scores = append(scores, domain.HoldingTrainScore{HoldingCandles: t.HoldingCandles, Trades: count, NetPnL: t.Sample.Summary.NetPnL.String()})
		}
		selected, err := domain.SelectHoldingOnTrain(p, scores)
		if err != nil {
			return HoldingReviewConsistency{}, err
		}
		if w.SelectedHolding != selected {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d train selection mismatch", i+1)
		}
		training = append(training, domain.HoldingWindowTraining{WindowIndex: i + 1, Scores: scores})
		if selected == 0 {
			if w.Test != nil || len(w.TestTrades) != 0 || !holdingJSONEqual(w.TestGates, domain.ResultGateEvaluation{}) || w.Reason != "no_eligible_train_candidate" {
				return HoldingReviewConsistency{}, fmt.Errorf("window %d has test claims without a selection", i+1)
			}
			skipped++
			statuses = append(statuses, domain.HoldingInconclusive)
			continue
		}
		if w.Test == nil {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d selected test is missing", i+1)
		}
		if err := verifyHoldingSample(*w.Test, w.Window.TestStart, w.Window.TestEnd, p.TestBars, r.Settings.InitialEquity); err != nil {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d test sample: %w", i+1, err)
		}
		if err := verifyHoldingLedger(ctx, *w.Test, w.TestTrades, r.Settings, p.Interval, selected); err != nil {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d test ledger: %w", i+1, err)
		}
		testTrades += len(w.TestTrades)
		if w.Test.Metrics.TradeActivity != nil {
			activitySamples++
		}
		if r.Settings.SummaryVersion == backtest.FixedSummaryVersion {
			testSummaries++
		}
		gates, err := domain.EvaluateMetricsGates(w.Test.Metrics, policy)
		if err != nil {
			return HoldingReviewConsistency{}, err
		}
		if !holdingJSONEqual(gates, w.TestGates) {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d test gate claims mismatch", i+1)
		}
		reason := ""
		if w.Test.Coverage.Missing != 0 {
			reason = "test_regime_coverage_incomplete"
		}
		if w.Reason != reason {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d test reason mismatch", i+1)
		}
		status := domain.HoldingInconclusive
		if !policy.Enabled {
			unchecked++
		} else if w.Test.Coverage.Missing == 0 && gates.Passed {
			passed++
		} else {
			failed++
		}
		if policy.Enabled && w.Test.Coverage.Missing == 0 {
			decision, err := domain.DecideResultFromGates(w.Test.Metrics, policy, gates)
			if err != nil {
				return HoldingReviewConsistency{}, err
			}
			if decision.Outcome == domain.OutcomeCandidate {
				status = domain.HoldingChecksPassed
			} else if decision.Outcome == domain.OutcomeRejected {
				status = domain.HoldingChecksFailed
			}
		}
		statuses = append(statuses, status)
		net = net.Add(w.Test.Summary.NetPnL)
	}
	if r.PassedWindows != passed || r.FailedWindows != failed || r.SkippedWindows != skipped || r.UncheckedWindows != unchecked || !r.TestNetPnL.Equal(net) || r.AllTestGatesPassed != (policy.Enabled && passed == len(windows)) {
		return HoldingReviewConsistency{}, fmt.Errorf("aggregate test accounting/gate mismatch")
	}
	sensitivity, err := domain.BuildHoldingParameterStability(ctx, p, training)
	if err != nil {
		return HoldingReviewConsistency{}, err
	}
	if r.ParameterStability == nil || !holdingJSONEqual(sensitivity, *r.ParameterStability) {
		return HoldingReviewConsistency{}, fmt.Errorf("captured train sensitivity mismatch")
	}
	review, err := domain.EvaluateHoldingWalkForwardReview(ctx, p, training, r.Settings.StabilityPolicy, statuses)
	if err != nil {
		return HoldingReviewConsistency{}, err
	}
	if !holdingJSONEqual(review, *r.Validation) {
		return HoldingReviewConsistency{}, fmt.Errorf("captured Validation mismatch")
	}
	if err := ctx.Err(); err != nil {
		return HoldingReviewConsistency{}, err
	}
	executionTrades := 0
	if r.Settings.ExecutionVersion != "" {
		executionTrades = trainTrades + testTrades
	}
	references, err := verifyHoldingReportCandleReferences(ctx, r)
	if err != nil {
		return HoldingReviewConsistency{}, err
	}
	benchmarkWindows := 0
	for _, w := range r.Windows {
		expected, err := holdingTestBenchmark(ctx, r.Settings, r.CandleArchive, w)
		if err != nil {
			return HoldingReviewConsistency{}, err
		}
		if !holdingJSONEqual(expected, w.TestBenchmark) {
			return HoldingReviewConsistency{}, fmt.Errorf("window %d test benchmark mismatch", w.Window.Index)
		}
		if expected != nil {
			benchmarkWindows++
		}
	}
	var archiveHash string
	sourceCandles := 0
	if r.CandleArchive != nil {
		archiveHash, sourceCandles = r.CandleArchive.SHA256, len(r.CandleArchive.Candles)
	}
	return HoldingReviewConsistency{
		Version: HoldingReviewConsistencyVersion, DiagnosticID: d.DiagnosticID,
		ReportSHA256: d.ReportSHA256, SettingsSHA256: hash, ReviewStatus: review.Status,
		Windows: len(windows), TestTrades: testTrades,
		SummaryVersion: r.Settings.SummaryVersion, TestSummaries: testSummaries,
		TrainLedgerVersion: r.Settings.TrainLedgerVersion,
		TrainTrades:        trainTrades, TrainSummaries: trainSummaries,
		ExecutionVersion: r.Settings.ExecutionVersion, ExecutionTrades: executionTrades,
		CandleArchiveVersion: r.Settings.CandleArchiveVersion, CandleArchiveSHA256: archiveHash,
		SourceCandles: sourceCandles, CandleReferenceTrades: references,
		ActivitySamples:  activitySamples,
		BenchmarkVersion: r.Settings.BenchmarkVersion, BenchmarkWindows: benchmarkWindows,
	}, nil
}

func sameHoldingWindow(a, b domain.TrainTestWindow) bool {
	return a.Index == b.Index && a.TrainStart.Equal(b.TrainStart) && a.TrainEnd.Equal(b.TrainEnd) && a.TestStart.Equal(b.TestStart) && a.TestEnd.Equal(b.TestEnd)
}

func holdingJSONEqual(a, b any) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && string(x) == string(y)
}

func verifyHoldingSample(s HoldingWalkForwardSample, start, end time.Time, bars int, equity decimal.Decimal) error {
	if !s.Start.Equal(start) || !s.End.Equal(end) || s.Coverage.Expected != bars || s.Coverage.Pairs != 1 || s.Coverage.Observed < 0 || s.Coverage.Observed > bars || s.Coverage.Missing != bars-s.Coverage.Observed {
		return fmt.Errorf("sample boundaries/coverage mismatch")
	}
	percent := math.Round(float64(s.Coverage.Observed)/float64(bars)*10000) / 100
	if s.Coverage.Percent != percent {
		return fmt.Errorf("sample coverage percentage mismatch")
	}
	for _, n := range []int{s.Skipped.WindowBoundary, s.Skipped.RegimeBlocked, s.Skipped.FeatureIncomplete, s.Skipped.NoDirection, s.Skipped.NoFutureCandles, s.Skipped.Overlapping} {
		if n < 0 || n > bars {
			return fmt.Errorf("invalid skipped count")
		}
	}
	b := s.Summary
	if b.WinRate.IsNegative() || b.WinRate.GreaterThan(decimal.NewFromInt(1)) || b.MaxDrawdown.IsNegative() || b.ProfitFactor.IsNegative() || b.ProfitFactorDefined != b.GrossLoss.IsPositive() || !b.ProfitFactorDefined && !b.ProfitFactor.IsZero() || b.NetPnL.IsZero() && !b.Expectancy.IsZero() || b.Expectancy.Sign()*b.NetPnL.Sign() < 0 {
		return fmt.Errorf("sample summary statistic bounds/sign mismatch")
	}
	if b.Trades < 0 || b.Trades > bars || b.Wins < 0 || b.Wins > b.Trades || b.Losses < 0 || b.Losses > b.Trades || b.Breakeven < 0 || b.Breakeven > b.Trades || b.Wins+b.Losses+b.Breakeven != b.Trades || b.GrossProfit.IsNegative() || b.GrossLoss.IsNegative() || b.TotalFees.IsNegative() || !b.NetPnL.Equal(b.GrossProfit.Sub(b.GrossLoss)) || !b.InitialEquity.Equal(equity) || !b.FinalEquity.Equal(equity.Add(b.NetPnL)) {
		return fmt.Errorf("sample summary accounting mismatch")
	}
	if err := domain.ValidateHoldingDiagnosticSHA256(s.LedgerSHA256); err != nil {
		return err
	}
	expected := backtestSummaryMetrics(s.Coverage, b)
	if s.Metrics.RegimePerformance == nil || s.Metrics.OutlierRobustness == nil {
		return fmt.Errorf("sample attribution/outlier evidence is missing")
	}
	expected.RegimeAnalysisIncluded = b.Trades > 0
	expected.FeatureEvaluationFailures = s.Skipped.FeatureIncomplete
	expected.RegimePerformance, expected.OutlierRobustness = s.Metrics.RegimePerformance, s.Metrics.OutlierRobustness
	expected.TradeActivity = s.Metrics.TradeActivity
	if s.Metrics.TradeActivity != nil && (!s.Metrics.TradeActivity.Start.Equal(start) || !s.Metrics.TradeActivity.End.Equal(end)) {
		return fmt.Errorf("sample trade activity period mismatch")
	}
	if !holdingJSONEqual(expected, s.Metrics) {
		return fmt.Errorf("sample metrics projection mismatch")
	}
	// Validate nested attribution/accounting using existing domain validators,
	// but do not claim those inputs were reconstructed from archived trades.
	if _, err := domain.EvaluateMetricsGates(s.Metrics, domain.ResultGatePolicy{}); err != nil {
		return err
	}
	return nil
}
