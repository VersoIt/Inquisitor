package research

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

type HoldingWalkForwardRequest struct {
	RunID                                  string
	TrainBars, TestBars, MinTrainTrades    int
	Holdings                               []int
	InitialEquity, Quantity                decimal.Decimal
	Costs                                  backtest.CostModel
	FeatureLookback                        time.Duration
	CandleLimit, TradeLimit, SnapshotLimit int
	TestGates                              domain.ResultGatePolicy
	StabilityPolicy                        *domain.HoldingStabilityPolicy `json:",omitempty"`
	SummaryVersion                         string                         `json:",omitempty"`
	TrainLedgerVersion                     string                         `json:",omitempty"`
	ExecutionVersion                       string                         `json:",omitempty"`
	CandleArchiveVersion                   string                         `json:",omitempty"`
	BenchmarkVersion                       string                         `json:",omitempty"`
}

type HoldingWalkForwardSample struct {
	Start, End   time.Time
	Coverage     RegimeCoverage
	Skipped      BacktestSkipped
	Summary      backtest.Summary
	Metrics      domain.Metrics
	LedgerSHA256 string
}

type HoldingTrainingResult struct {
	HoldingCandles int
	Sample         HoldingWalkForwardSample
	Ledger         *HoldingTrainLedger `json:",omitempty"`
}

type HoldingWindowResult struct {
	Window          domain.TrainTestWindow
	Training        []HoldingTrainingResult
	SelectedHolding int
	Test            *HoldingWalkForwardSample     `json:",omitempty"`
	TestTrades      []domain.RegimeTrade          `json:",omitempty"`
	TestBenchmark   *backtest.BenchmarkComparison `json:",omitempty"`
	TestGates       domain.ResultGateEvaluation
	Reason          string `json:",omitempty"`
}

type HoldingWalkForwardResult struct {
	SourceSnapshot     *domain.SourceReadSnapshot        `json:",omitempty"`
	ParameterStability *domain.HoldingParameterStability `json:",omitempty"`
	Validation         *domain.HoldingWalkForwardReview  `json:",omitempty"`
	CandleArchive      *domain.HoldingCandleArchive      `json:",omitempty"`

	Version                                                        string
	SourceRun                                                      domain.Run
	Plan                                                           domain.HoldingWalkForwardPlan
	Settings                                                       HoldingWalkForwardRequest
	SettingsSHA256                                                 string
	AppliedTestGates                                               domain.ResultGatePolicy
	Windows                                                        []HoldingWindowResult
	PassedWindows, FailedWindows, SkippedWindows, UncheckedWindows int
	TestNetPnL                                                     decimal.Decimal
	AllTestGatesPassed                                             bool
	PaperTradingAllowed, LiveTradingAllowed                        bool
	Limitations                                                    []string
}

// EvaluateHoldingWalkForward is read-only. Each candidate is generated independently
// inside train; only the selected candidate is generated on the next test window.
// This report cannot replace persisted CANDIDATE/approval evidence.
func (s *Service) EvaluateHoldingWalkForward(ctx context.Context, req HoldingWalkForwardRequest) (HoldingWalkForwardResult, error) {
	source, err := s.prepareHoldingSource(ctx, req)
	if err != nil {
		return HoldingWalkForwardResult{}, err
	}
	if len(source.run.Symbols) != 1 || len(source.run.Intervals) != 1 {
		return HoldingWalkForwardResult{}, fmt.Errorf("holding walk-forward v1 requires one symbol and interval")
	}
	return s.evaluateHoldingMarket(ctx, source, source.run.Symbols[0], source.run.Intervals[0])
}

type holdingSource struct {
	run domain.Run
	req HoldingWalkForwardRequest
}

func (s *Service) prepareHoldingSource(ctx context.Context, req HoldingWalkForwardRequest) (holdingSource, error) {
	if err := ctx.Err(); err != nil {
		return holdingSource{}, err
	}
	if s == nil || s.runs == nil {
		return holdingSource{}, fmt.Errorf("holding walk-forward requires a research run repository")
	}
	req.Holdings = slices.Clone(req.Holdings)
	if req.StabilityPolicy != nil {
		policy := *req.StabilityPolicy
		req.StabilityPolicy = &policy
	}
	if err := validateHoldingWalkForwardRequest(req); err != nil {
		return holdingSource{}, err
	}
	if req.FeatureLookback == 0 {
		req.FeatureLookback = defaultRuleEvaluationFeatureLookback
	}
	runs, err := s.runs.ListRuns(ctx, domain.Query{RunID: req.RunID, Limit: 2})
	if err != nil {
		return holdingSource{}, fmt.Errorf("load walk-forward source: %w", err)
	}
	if len(runs) != 1 || runs[0].RunID != req.RunID {
		return holdingSource{}, fmt.Errorf("walk-forward requires exactly one matching source run")
	}
	run := runs[0]
	if err := domain.ValidateRun(run); err != nil {
		return holdingSource{}, err
	}
	run.Symbols, run.Intervals, run.Notes = slices.Clone(run.Symbols), slices.Clone(run.Intervals), slices.Clone(run.Notes)
	return holdingSource{run, req}, nil
}

func (src holdingSource) plan(interval string) domain.HoldingWalkForwardPlan {
	req := src.req
	return domain.HoldingWalkForwardPlan{Start: src.run.WindowStart, End: src.run.WindowEnd, Interval: interval, TrainBars: req.TrainBars, TestBars: req.TestBars, MinTrainTrades: req.MinTrainTrades, Holdings: slices.Clone(req.Holdings)}
}

func (s *Service) evaluateHoldingMarket(ctx context.Context, source holdingSource, symbol, interval string) (HoldingWalkForwardResult, error) {
	// Scope the archive and local report only. Trade generation must validate
	// the original, unmodified market universe against the imported hypothesis.
	req, run := source.req, source.run
	run.Symbols, run.Intervals = []string{symbol}, []string{interval}
	plan := source.plan(interval)
	windows, err := domain.HoldingWalkForwardWindows(plan)
	if err != nil {
		return HoldingWalkForwardResult{}, err
	}
	fingerprint, err := holdingSettingsFingerprint(run, req)
	if err != nil {
		return HoldingWalkForwardResult{}, err
	}
	policy := holdingTestGates(req.TestGates)
	result := HoldingWalkForwardResult{Version: domain.HoldingWalkForwardVersion, SourceRun: run, Plan: plan, Settings: req, SettingsSHA256: fingerprint, AppliedTestGates: policy,
		Limitations: []string{
			"read-only diagnostic, not persisted research approval or permission to trade",
			"fixed quantity and holding-horizon search, not production-equivalent risk/stop execution",
			"each window starts flat with the same initial equity; test PnL sum is not compounded portfolio performance",
			"source snapshot consistency requires adapter metadata; ledger hashes are not complete code/data/config provenance",
			"regime processing timestamps and feature provenance are not a general no-lookahead certification",
			"runtime websocket/book health is assumed, not reconstructed historical evidence",
			"later train windows may include earlier test history; this is rolling validation, not a permanent holdout",
			"optional predeclared holding-neighborhood checks are scoped diagnostics, not full stability approval or embargo",
		}}
	if req.CandleArchiveVersion != "" {
		result.CandleArchive, err = s.captureHoldingCandles(ctx, run)
		if err != nil {
			return HoldingWalkForwardResult{}, err
		}
	}
	var trainingEvidence []domain.HoldingWindowTraining
	var ledgerBudget holdingLedgerBudget
	for _, window := range windows {
		fold := HoldingWindowResult{Window: window}
		var scores []domain.HoldingTrainScore
		for _, holding := range plan.Holdings {
			sample, rows, err := s.evaluateHoldingSample(ctx, source, symbol, interval, window.TrainStart, window.TrainEnd, holding)
			if err != nil {
				return HoldingWalkForwardResult{}, fmt.Errorf("window %d train holding %d: %w", window.Index, holding, err)
			}
			candidate := HoldingTrainingResult{HoldingCandles: holding, Sample: sample}
			if req.TrainLedgerVersion != "" {
				if err := ledgerBudget.add(len(rows)); err != nil {
					return HoldingWalkForwardResult{}, err
				}
				candidate.Ledger = &HoldingTrainLedger{Rows: rows}
			}
			fold.Training = append(fold.Training, candidate)
			trades := sample.Summary.Trades
			if sample.Coverage.Missing != 0 {
				trades = 0
			}
			scores = append(scores, domain.HoldingTrainScore{HoldingCandles: holding, Trades: trades, NetPnL: sample.Summary.NetPnL.String()})
		}
		selected, err := domain.SelectHoldingOnTrain(plan, scores)
		if err != nil {
			return HoldingWalkForwardResult{}, err
		}
		trainingEvidence = append(trainingEvidence, domain.HoldingWindowTraining{WindowIndex: window.Index, Scores: scores})
		fold.SelectedHolding = selected
		if selected == 0 {
			fold.Reason = "no_eligible_train_candidate"
			result.SkippedWindows++
			result.Windows = append(result.Windows, fold)
			continue
		}
		sample, trades, err := s.evaluateHoldingSample(ctx, source, symbol, interval, window.TestStart, window.TestEnd, selected)
		if err != nil {
			return HoldingWalkForwardResult{}, fmt.Errorf("window %d test holding %d: %w", window.Index, selected, err)
		}
		if err := ledgerBudget.add(len(trades)); err != nil {
			return HoldingWalkForwardResult{}, err
		}
		fold.Test, fold.TestTrades = &sample, trades
		fold.TestGates, err = domain.EvaluateMetricsGates(sample.Metrics, policy)
		if err != nil {
			return HoldingWalkForwardResult{}, err
		}
		if sample.Coverage.Missing != 0 {
			fold.Reason = "test_regime_coverage_incomplete"
		}
		switch {
		case !policy.Enabled:
			result.UncheckedWindows++
		case sample.Coverage.Missing == 0 && fold.TestGates.Passed:
			result.PassedWindows++
		default:
			result.FailedWindows++
		}
		result.TestNetPnL = result.TestNetPnL.Add(sample.Summary.NetPnL)
		result.Windows = append(result.Windows, fold)
	}
	if err := ctx.Err(); err != nil {
		return HoldingWalkForwardResult{}, err
	}
	stability, err := domain.BuildHoldingParameterStability(ctx, plan, trainingEvidence)
	if err != nil {
		return HoldingWalkForwardResult{}, err
	}
	result.ParameterStability = &stability
	result.AllTestGatesPassed = policy.Enabled && result.PassedWindows == len(windows)
	var testStatuses []domain.HoldingReviewStatus
	for _, w := range result.Windows {
		status := domain.HoldingInconclusive
		if policy.Enabled && w.Test != nil && w.Test.Coverage.Missing == 0 {
			decision, err := domain.DecideResultFromGates(w.Test.Metrics, policy, w.TestGates)
			if err != nil {
				return HoldingWalkForwardResult{}, err
			}
			switch decision.Outcome {
			case domain.OutcomeCandidate:
				status = domain.HoldingChecksPassed
			case domain.OutcomeRejected:
				status = domain.HoldingChecksFailed
			}
		}
		testStatuses = append(testStatuses, status)
	}
	review, err := domain.EvaluateHoldingWalkForwardReview(ctx, plan, trainingEvidence, req.StabilityPolicy, testStatuses)
	if err != nil {
		return HoldingWalkForwardResult{}, err
	}
	result.Validation = &review
	if _, err := verifyHoldingReportCandleReferences(ctx, result); err != nil {
		return HoldingWalkForwardResult{}, err
	}
	if req.BenchmarkVersion != "" {
		result.Limitations = append(result.Limitations, "test benchmarks use equal fixed quantity and modeled close liquidation; not all-in returns, intrabar risk or funding-adjusted results")
		for i, w := range result.Windows {
			result.Windows[i].TestBenchmark, err = holdingTestBenchmark(ctx, req, result.CandleArchive, w)
			if err != nil {
				return HoldingWalkForwardResult{}, err
			}
		}
	}
	return result, nil
}

func holdingTestGates(policy domain.ResultGatePolicy) domain.ResultGatePolicy {
	policy.RequireOutOfSample, policy.RequireWalkForward = false, false
	return policy
}

func holdingSettingsFingerprint(run domain.Run, req HoldingWalkForwardRequest) (string, error) {
	return domain.ExperimentHash(struct {
		Version  string
		Run      domain.Run
		Settings HoldingWalkForwardRequest
	}{domain.HoldingWalkForwardVersion, run, req})
}

func validateHoldingWalkForwardRequest(req HoldingWalkForwardRequest) error {
	if req.BenchmarkVersion != "" && (req.BenchmarkVersion != backtest.BenchmarkVersion || req.CandleArchiveVersion != domain.HoldingCandleArchiveVersion) {
		return fmt.Errorf("test benchmark requires supported benchmark and candle archive versions")
	}
	if req.CandleArchiveVersion != "" && (req.CandleArchiveVersion != domain.HoldingCandleArchiveVersion || req.ExecutionVersion != backtest.FixedExecutionVersion) {
		return fmt.Errorf("candle archive requires supported archive and modeled execution versions")
	}
	if req.ExecutionVersion != "" && (req.ExecutionVersion != backtest.FixedExecutionVersion || req.SummaryVersion != backtest.FixedSummaryVersion || req.TrainLedgerVersion != HoldingTrainLedgerVersion) {
		return fmt.Errorf("modeled execution requires supported execution, summary and train ledger versions")
	}
	if req.TrainLedgerVersion != "" && (req.TrainLedgerVersion != HoldingTrainLedgerVersion || req.SummaryVersion != backtest.FixedSummaryVersion) {
		return fmt.Errorf("captured train ledgers require supported ledger and fixed summary versions")
	}
	if req.SummaryVersion != "" && req.SummaryVersion != backtest.FixedSummaryVersion {
		return fmt.Errorf("unsupported holding summary version")
	}
	if req.StabilityPolicy != nil {
		if err := domain.ValidateHoldingStabilityPolicy(*req.StabilityPolicy); err != nil {
			return err
		}
	}
	if req.RunID == "" || req.RunID != strings.TrimSpace(req.RunID) || len(req.Holdings) < 2 || len(req.Holdings) > domain.MaxHoldingWalkForwardCandidates {
		return fmt.Errorf("walk-forward requires run identity and bounded candidate set")
	}
	for _, v := range []decimal.Decimal{req.InitialEquity, req.Quantity, req.Costs.MakerFeeBPS, req.Costs.TakerFeeBPS, req.Costs.SpreadBPS, req.Costs.SlippageBPS, req.Costs.SlippageConservativeFactor, req.TestGates.MinProfitFactor, req.TestGates.MinExpectancy} {
		if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
			return fmt.Errorf("walk-forward numeric bounds exceeded")
		}
	}
	validateCosts := backtest.ValidateCostModel
	if req.ExecutionVersion != "" {
		validateCosts = backtest.ValidateFixedCostModel
	}
	return validateBacktestRequestWithCosts(BacktestRequest{RunID: req.RunID, FeatureLookback: req.FeatureLookback, HoldingPeriodCandles: req.Holdings[0], InitialEquity: req.InitialEquity, Quantity: req.Quantity, Costs: req.Costs, ResultGates: req.TestGates, CandleLimit: req.CandleLimit, TradeLimit: req.TradeLimit, SnapshotLimit: req.SnapshotLimit}, validateCosts)
}

func (s *Service) evaluateHoldingSample(ctx context.Context, source holdingSource, symbol, interval string, start, end time.Time, holding int) (HoldingWalkForwardSample, []domain.RegimeTrade, error) {
	req, run := source.req, source.run
	run.WindowStart, run.WindowEnd = start, end
	g, err := s.GenerateRuleTrades(ctx, TradeGenerationRequest{Run: run, Symbol: symbol, Interval: interval, CloseWithinWindow: true, MinRegimeCoveragePct: 100, HoldingPeriodCandles: holding, Quantity: req.Quantity, Costs: req.Costs, FeatureLookback: req.FeatureLookback, CandleLimit: req.CandleLimit, TradeLimit: req.TradeLimit, SnapshotLimit: req.SnapshotLimit, ExecutionVersion: req.ExecutionVersion})
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	var summary backtest.Summary
	if req.SummaryVersion == backtest.FixedSummaryVersion {
		summary, err = backtest.SummarizeRoundTripsFixed(ctx, req.InitialEquity, g.Trades)
	} else {
		summary, err = backtest.SummarizeRoundTrips(req.InitialEquity, g.Trades)
	}
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	metrics := backtestSummaryMetrics(g.Coverage, summary)
	metrics.RegimeAnalysisIncluded = len(g.Trades) > 0
	metrics.FeatureEvaluationFailures = g.Skipped.FeatureIncomplete
	regimes, err := domain.SummarizeRegimePerformance(ctx, g.RegimeTrades)
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	outliers, err := domain.SummarizeOutlierRobustness(ctx, g.Trades, time.Time{})
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	metrics.RegimePerformance, metrics.OutlierRobustness = &regimes, &outliers
	activity, err := backtest.AnalyzeTradeActivity(ctx, req.InitialEquity, start, end, g.Trades)
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	metrics.TradeActivity = &activity
	ledgerHash, err := holdingLedgerHash(ctx, g.RegimeTrades)
	if err != nil {
		return HoldingWalkForwardSample{}, nil, err
	}
	return HoldingWalkForwardSample{Start: start, End: end, Summary: summary, Metrics: metrics, Coverage: g.Coverage, Skipped: g.Skipped, LedgerSHA256: ledgerHash}, g.RegimeTrades, nil
}
