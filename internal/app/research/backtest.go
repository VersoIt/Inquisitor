package research

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
	domainbacktest "github.com/VersoIt/Inquisitor/internal/backtest"
	domainhypothesis "github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domainregime "github.com/VersoIt/Inquisitor/internal/regime"
	domainresearch "github.com/VersoIt/Inquisitor/internal/research"
)

type BacktestRequest struct {
	CloseWithinWindow bool

	RunID                string
	FeatureLookback      time.Duration
	MinRegimeCoveragePct float64
	HoldingPeriodCandles int
	OutOfSampleStart     time.Time
	WalkForwardFolds     int
	InitialEquity        decimal.Decimal
	Quantity             decimal.Decimal
	Costs                domainbacktest.CostModel
	ResultGates          domainresearch.ResultGatePolicy
	CandleLimit          int
	TradeLimit           int
	SnapshotLimit        int
	Runtime              appfeatures.RuntimeState
	UseRuntimeState      bool
}

type BacktestResult struct {
	Run         domainresearch.Run
	Result      domainresearch.Result
	Stats       domainresearch.RecordResultStats
	Summary     domainbacktest.Summary
	Trades      []domainbacktest.RoundTrip
	Split       BacktestSplit
	WalkForward BacktestWalkForward
	Coverage    RegimeCoverage
	Skipped     BacktestSkipped
	Gates       domainresearch.ResultGateEvaluation
}

type BacktestSplit struct {
	Included         bool
	SplitTime        time.Time
	InSample         domainbacktest.Summary
	OutOfSample      domainbacktest.Summary
	PartitionVersion string                  `json:",omitempty"`
	Purged           *domainbacktest.Summary `json:",omitempty"`
}

type BacktestWalkForward struct {
	RegimePerformance []domainresearch.RegimePerformance `json:",omitempty"`
	OutlierRobustness []domainresearch.OutlierRobustness `json:",omitempty"`

	Included    bool
	Passed      bool
	Summary     domainbacktest.WalkForwardSummary
	FoldGates   []domainresearch.ResultGateEvaluation
	PassedFolds int
	FailedFolds int
	Trades      int
	Reasons     []string
}

type BacktestSkipped struct {
	WindowBoundary int `json:",omitempty"`

	RegimeBlocked     int
	FeatureIncomplete int
	NoDirection       int
	NoFutureCandles   int
	Overlapping       int
}

func (s *Service) BacktestRules(ctx context.Context, req BacktestRequest) (BacktestResult, error) {
	if err := ctx.Err(); err != nil {
		return BacktestResult{}, err
	}
	if s == nil || s.hypotheses == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires hypothesis repository")
	}
	if s.runs == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires research run repository")
	}
	if s.results == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires result recorder")
	}
	if s.regimes == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires regime repository")
	}
	if s.featureAssembler == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires feature assembler")
	}
	if s.candles == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires candle repository")
	}
	if s.clock == nil {
		return BacktestResult{}, fmt.Errorf("research backtest service requires clock")
	}
	if err := validateBacktestRequest(req); err != nil {
		return BacktestResult{}, err
	}

	run, err := s.loadOpenRun(ctx, strings.TrimSpace(req.RunID))
	if err != nil {
		return BacktestResult{}, err
	}
	if err := validateOutOfSampleStart(req.OutOfSampleStart, run); err != nil {
		return BacktestResult{}, err
	}
	generation, err := s.GenerateRuleTrades(ctx, TradeGenerationRequest{
		CloseWithinWindow:    req.CloseWithinWindow,
		Run:                  run,
		FeatureLookback:      req.FeatureLookback,
		MinRegimeCoveragePct: req.MinRegimeCoveragePct,
		HoldingPeriodCandles: req.HoldingPeriodCandles,
		Quantity:             req.Quantity,
		Costs:                req.Costs,
		CandleLimit:          req.CandleLimit,
		TradeLimit:           req.TradeLimit,
		SnapshotLimit:        req.SnapshotLimit,
		Runtime:              req.Runtime,
		UseRuntimeState:      req.UseRuntimeState,
	})
	if err != nil {
		return BacktestResult{}, err
	}
	if !generation.CoverageSufficient {
		metrics := backtestSummaryMetrics(generation.Coverage, domainbacktest.Summary{})
		result, finalRun, stats, err := s.recordBacktestResult(
			ctx,
			run,
			domainresearch.StatusFailed,
			domainresearch.OutcomeNotExecuted,
			"Fixed-horizon research backtest failed: historical regime coverage is insufficient; trades were not evaluated.",
			metrics,
			append(generation.CoverageReasons, "regime_coverage_below_threshold"),
		)
		if err != nil {
			return BacktestResult{}, err
		}
		return BacktestResult{Run: finalRun, Result: result, Stats: stats, Coverage: generation.Coverage}, nil
	}

	trades := generation.Trades
	skipped := generation.Skipped
	summary, err := domainbacktest.SummarizeRoundTrips(req.InitialEquity, trades)
	if err != nil {
		return BacktestResult{}, err
	}
	split, err := summarizeBacktestSplit(req.InitialEquity, trades, req.OutOfSampleStart)
	if err != nil {
		return BacktestResult{}, err
	}
	walkForward, err := summarizeBacktestWalkForward(ctx, req.InitialEquity, generation, run, req.WalkForwardFolds, req.ResultGates)
	if err != nil {
		return BacktestResult{}, err
	}
	metrics := backtestMetrics(generation.Coverage, summary, split, walkForward, skipped)
	activityEnd := run.WindowEnd
	for _, trade := range trades {
		if trade.Exit.Time.After(activityEnd) {
			activityEnd = trade.Exit.Time
		}
	}
	activity, err := domainbacktest.AnalyzeTradeActivity(ctx, req.InitialEquity, run.WindowStart, activityEnd, trades)
	if err != nil {
		return BacktestResult{}, err
	}
	metrics.TradeActivity = &activity
	outliers, err := domainresearch.SummarizeOutlierRobustness(ctx, trades, req.OutOfSampleStart)
	if err != nil {
		return BacktestResult{}, err
	}
	metrics.OutlierRobustness = &outliers
	performance, err := domainresearch.SummarizeRegimePerformance(ctx, generation.RegimeTrades)
	if err != nil {
		return BacktestResult{}, err
	}
	metrics.RegimePerformance = &performance
	metrics.RegimeAnalysisIncluded = len(trades) > 0
	gates, err := domainresearch.EvaluateMetricsGates(metrics, req.ResultGates)
	if err != nil {
		return BacktestResult{}, err
	}
	decision, err := domainresearch.DecideResultFromGates(metrics, req.ResultGates, gates)
	if err != nil {
		return BacktestResult{}, err
	}

	reasons := append(generation.CoverageReasons,
		"outlier_robustness:"+outliers.Version,
		"regime_performance:"+performance.Version,
		fmt.Sprintf("fixed_horizon_candles:%d", req.HoldingPeriodCandles),
		fmt.Sprintf("trade_quantity:%s", req.Quantity.String()),
		fmt.Sprintf("backtest_trades:%d", len(trades)),
	)
	if split.Included {
		reasons = append(reasons,
			"out_of_sample_start:"+split.SplitTime.Format(time.RFC3339),
			fmt.Sprintf("in_sample_trades:%d", split.InSample.Trades),
			fmt.Sprintf("out_of_sample_trades:%d", split.OutOfSample.Trades),
		)
		reasons = append(reasons, "temporal_partition:"+split.PartitionVersion)
		if split.Purged != nil {
			reasons = append(reasons, fmt.Sprintf("split_purged_trades:%d", split.Purged.Trades))
		}
		if split.OutOfSample.Trades == 0 {
			reasons = append(reasons, "out_of_sample_no_trades")
		}
	} else {
		reasons = append(reasons, "out_of_sample_not_run")
	}
	if len(trades) == 0 {
		reasons = append(reasons, "no_rule_matches_backtested")
	}
	if walkForward.Included {
		reasons = append(reasons,
			fmt.Sprintf("walk_forward_folds:%d", len(walkForward.Summary.Folds)),
			fmt.Sprintf("walk_forward_passed_folds:%d", walkForward.PassedFolds),
			fmt.Sprintf("walk_forward_failed_folds:%d", walkForward.FailedFolds),
		)
		reasons = append(reasons, walkForward.Reasons...)
		if walkForward.Summary.Purged != nil {
			reasons = append(reasons, fmt.Sprintf("walk_forward_purged_trades:%d", walkForward.Summary.Purged.Trades))
		}
	} else {
		reasons = append(reasons, "walk_forward_not_run")
	}
	if gates.Enabled {
		reasons = append(reasons, gates.Reasons...)
	}
	reasons = append(reasons, decision.Reasons...)
	result, finalRun, stats, err := s.recordBacktestResult(ctx, run, decision.FinalStatus, decision.Outcome, decision.Summary, metrics, reasons)
	if err != nil {
		return BacktestResult{}, err
	}
	return BacktestResult{
		Run:         finalRun,
		Result:      result,
		Stats:       stats,
		Summary:     summary,
		Trades:      trades,
		Split:       split,
		WalkForward: walkForward,
		Coverage:    generation.Coverage,
		Skipped:     skipped,
		Gates:       gates,
	}, nil
}

func validateBacktestRequest(req BacktestRequest) error {
	return validateBacktestRequestWithCosts(req, domainbacktest.ValidateCostModel)
}

func validateBacktestRequestWithCosts(req BacktestRequest, validateCosts func(domainbacktest.CostModel) error) error {
	if strings.TrimSpace(req.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	featureLookback := req.FeatureLookback
	if featureLookback == 0 {
		featureLookback = defaultRuleEvaluationFeatureLookback
	}
	if featureLookback <= 0 {
		return fmt.Errorf("feature_lookback must be positive")
	}
	if req.MinRegimeCoveragePct < 0 || req.MinRegimeCoveragePct > 100 {
		return fmt.Errorf("min_regime_coverage_pct must be no more than 100")
	}
	if req.HoldingPeriodCandles <= 0 {
		return fmt.Errorf("holding_period_candles must be positive")
	}
	if req.WalkForwardFolds < 0 {
		return fmt.Errorf("walk_forward_folds must be greater than or equal to zero")
	}
	if req.WalkForwardFolds == 1 {
		return fmt.Errorf("walk_forward_folds must be zero or at least 2")
	}
	if req.InitialEquity.LessThanOrEqual(decimal.Zero) {
		return fmt.Errorf("initial_equity must be positive")
	}
	if req.Quantity.LessThanOrEqual(decimal.Zero) {
		return fmt.Errorf("quantity must be positive")
	}
	if req.CandleLimit < 0 || req.TradeLimit < 0 || req.SnapshotLimit < 0 {
		return fmt.Errorf("feature limits must be non-negative")
	}
	if err := validateCosts(req.Costs); err != nil {
		return err
	}
	if err := domainresearch.ValidateResultGatePolicy(req.ResultGates); err != nil {
		return err
	}
	return nil
}

func validateOutOfSampleStart(split time.Time, run domainresearch.Run) error {
	if split.IsZero() {
		return nil
	}
	split = split.UTC()
	if !split.After(run.WindowStart.UTC()) || !split.Before(run.WindowEnd.UTC()) {
		return fmt.Errorf("out_of_sample_start must be after window_start and before window_end")
	}
	return nil
}

func (s *Service) backtestRuleSeries(ctx context.Context, run domainresearch.Run, spec domainhypothesis.Hypothesis, series []stateSeries, req BacktestRequest, executionVersion string) ([]domainresearch.RegimeTrade, BacktestSkipped, error) {
	featureLookback := req.FeatureLookback
	if featureLookback == 0 {
		featureLookback = defaultRuleEvaluationFeatureLookback
	}
	runtime := req.Runtime
	if !req.UseRuntimeState {
		runtime = appfeatures.RuntimeState{WebSocketConnected: true, OrderbookValid: true}
	}

	var trades []domainresearch.RegimeTrade
	var skipped BacktestSkipped
	for _, item := range series {
		duration, err := marketdata.IntervalDuration(item.Interval)
		if err != nil {
			return nil, BacktestSkipped{}, err
		}
		candles, err := s.backtestCandles(ctx, run, item, duration, req.HoldingPeriodCandles, req.CloseWithinWindow)
		if err != nil {
			return nil, BacktestSkipped{}, err
		}
		candleByOpen := map[time.Time]int{}
		for index, candle := range candles {
			candleByOpen[candle.OpenTime.UTC()] = index
		}

		var previous domainhypothesis.FeatureSnapshot
		nextAvailableEntry := time.Time{}
		for _, state := range item.States {
			if err := ctx.Err(); err != nil {
				return nil, BacktestSkipped{}, err
			}
			if req.CloseWithinWindow && state.CloseTime.Add(time.Duration(req.HoldingPeriodCandles)*duration).After(run.WindowEnd) {
				skipped.WindowBoundary++
				continue
			}
			if allowed, _ := hypothesisAllowsRegime(spec, state); !allowed {
				skipped.RegimeBlocked++
				continue
			}

			features, err := s.featureAssembler.Compute(ctx, appfeatures.ComputeRequest{
				Exchange:      run.Exchange,
				Category:      run.Category,
				Symbol:        item.Symbol,
				Interval:      item.Interval,
				Start:         state.CloseTime.Add(-featureLookback),
				End:           state.CloseTime,
				ObservedAt:    state.CloseTime,
				CandleLimit:   req.CandleLimit,
				TradeLimit:    req.TradeLimit,
				SnapshotLimit: req.SnapshotLimit,
				Runtime:       runtime,
			})
			if err != nil {
				return nil, BacktestSkipped{}, fmt.Errorf("compute backtest features %s %s %s: %w", item.Symbol, item.Interval, state.CloseTime.Format(time.RFC3339), err)
			}
			current := hypothesisFeatureSnapshot(features)
			evaluation, err := domainhypothesis.EvaluateSignals(spec, current, previous)
			if err != nil {
				return nil, BacktestSkipped{}, fmt.Errorf("evaluate backtest signals %s %s %s: %w", item.Symbol, item.Interval, state.CloseTime.Format(time.RFC3339), err)
			}
			previous = current
			if !evaluation.Passed {
				if evaluation.SkippedRules > 0 {
					skipped.FeatureIncomplete++
				}
				continue
			}

			direction, ok := backtestDirection(spec.Direction, state.Regime)
			if !ok {
				skipped.NoDirection++
				continue
			}
			entryTime := state.CloseTime.UTC()
			if !nextAvailableEntry.IsZero() && entryTime.Before(nextAvailableEntry) {
				skipped.Overlapping++
				continue
			}
			entryIndex, ok := candleByOpen[entryTime]
			if !ok {
				skipped.NoFutureCandles++
				continue
			}
			exitIndex := entryIndex + req.HoldingPeriodCandles - 1
			if exitIndex >= len(candles) {
				skipped.NoFutureCandles++
				continue
			}
			entry := candles[entryIndex]
			exit := candles[exitIndex]
			input := domainbacktest.RoundTripInput{
				Direction:      direction,
				EntryTime:      entry.OpenTime,
				ExitTime:       exit.CloseTime,
				EntryMidPrice:  entry.Open,
				ExitMidPrice:   exit.Close,
				Quantity:       req.Quantity,
				EntryLiquidity: domainbacktest.LiquidityTaker,
				ExitLiquidity:  domainbacktest.LiquidityTaker,
				Costs:          req.Costs,
			}
			var trade domainbacktest.RoundTrip
			if executionVersion == domainbacktest.FixedExecutionVersion {
				trade, err = domainbacktest.EvaluateRoundTripFixed(ctx, input)
			} else {
				trade, err = domainbacktest.EvaluateRoundTrip(input)
			}
			if err != nil {
				return nil, BacktestSkipped{}, fmt.Errorf("evaluate backtest round trip %s %s %s: %w", item.Symbol, item.Interval, state.CloseTime.Format(time.RFC3339), err)
			}
			trades = append(trades, domainresearch.RegimeTrade{Trade: trade, EntryRegime: state.Regime})
			nextAvailableEntry = trade.Exit.Time
		}
	}
	return trades, skipped, nil
}

func (s *Service) backtestCandles(ctx context.Context, run domainresearch.Run, item stateSeries, duration time.Duration, holdingPeriodCandles int, bounded bool) ([]marketdata.Candle, error) {
	limit := item.Expected + holdingPeriodCandles + 2
	end := run.WindowEnd.Add(time.Duration(holdingPeriodCandles) * duration)
	if bounded {
		end = run.WindowEnd
	}
	candles, err := s.candles.ListCandles(ctx, marketdata.CandleQuery{
		Exchange: run.Exchange,
		Category: run.Category,
		Symbol:   item.Symbol,
		Interval: item.Interval,
		Start:    run.WindowStart,
		End:      end,
		Limit:    limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list backtest candles %s %s: %w", item.Symbol, item.Interval, err)
	}
	candles = slices.Clone(candles)
	slices.SortFunc(candles, func(left, right marketdata.Candle) int {
		return left.OpenTime.Compare(right.OpenTime)
	})
	if bounded {
		if err := validateBoundedCandles(run, item, candles, duration); err != nil {
			return nil, err
		}
	}
	return candles, nil
}

func backtestDirection(direction domainhypothesis.Direction, regime domainregime.Regime) (domainbacktest.Direction, bool) {
	switch domainhypothesis.Direction(strings.ToUpper(strings.TrimSpace(string(direction)))) {
	case domainhypothesis.DirectionLong:
		return domainbacktest.DirectionLong, true
	case domainhypothesis.DirectionShort:
		return domainbacktest.DirectionShort, true
	case domainhypothesis.DirectionBoth:
		if regime == domainregime.RegimeTrendDown {
			return domainbacktest.DirectionShort, true
		}
		if regime == domainregime.RegimeTrendUp || regime == domainregime.RegimeBreakoutSetup {
			return domainbacktest.DirectionLong, true
		}
	}
	return "", false
}

func summarizeBacktestSplit(initialEquity decimal.Decimal, trades []domainbacktest.RoundTrip, splitTime time.Time) (BacktestSplit, error) {
	if splitTime.IsZero() {
		return BacktestSplit{}, nil
	}
	summary, err := domainbacktest.SummarizeRoundTripsBySplit(initialEquity, trades, splitTime)
	if err != nil {
		return BacktestSplit{}, err
	}
	return BacktestSplit{
		Included:         true,
		SplitTime:        summary.SplitTime,
		InSample:         summary.InSample,
		OutOfSample:      summary.OutOfSample,
		PartitionVersion: summary.PartitionVersion,
		Purged:           summary.Purged,
	}, nil
}

func summarizeBacktestWalkForward(ctx context.Context, initialEquity decimal.Decimal, generation TradeGenerationResult, run domainresearch.Run, folds int, policy domainresearch.ResultGatePolicy) (BacktestWalkForward, error) {
	if folds == 0 {
		return BacktestWalkForward{}, nil
	}
	summary, err := domainbacktest.SummarizeRoundTripsByWalkForward(initialEquity, generation.Trades, domainbacktest.WalkForwardConfig{
		WindowStart: run.WindowStart,
		WindowEnd:   run.WindowEnd,
		Folds:       folds,
	})
	if err != nil {
		return BacktestWalkForward{}, err
	}

	result := BacktestWalkForward{
		Included: true,
		Summary:  summary,
	}
	for _, fold := range summary.Folds {
		result.Trades += fold.Summary.Trades
	}
	if !policy.Enabled {
		result.FailedFolds = len(summary.Folds)
		result.Reasons = append(result.Reasons, "walk_forward_gate_policy_disabled")
		return result, nil
	}

	foldPolicy := policy
	foldPolicy.RequireOutOfSample = false
	foldPolicy.RequireWalkForward = false
	foldTrades := make([][]domainresearch.RegimeTrade, len(summary.Folds))
	for _, sample := range generation.RegimeTrades {
		if err := ctx.Err(); err != nil {
			return BacktestWalkForward{}, err
		}
		index := sort.Search(len(summary.Folds), func(i int) bool { return sample.Trade.Entry.Time.Before(summary.Folds[i].End) })
		if index < len(summary.Folds) && !sample.Trade.Entry.Time.Before(summary.Folds[index].Start) && !sample.Trade.Exit.Time.After(summary.Folds[index].End) {
			foldTrades[index] = append(foldTrades[index], sample)
		}
	}
	for i, fold := range summary.Folds {
		metrics := backtestSummaryMetrics(generation.Coverage, fold.Summary)
		performance, err := domainresearch.SummarizeRegimePerformance(ctx, foldTrades[i])
		if err != nil {
			return BacktestWalkForward{}, err
		}
		metrics.RegimePerformance = &performance
		metrics.RegimeAnalysisIncluded = fold.Summary.Trades > 0
		result.RegimePerformance = append(result.RegimePerformance, performance)
		trades := make([]domainbacktest.RoundTrip, len(foldTrades[i]))
		for j, sample := range foldTrades[i] {
			trades[j] = sample.Trade
		}
		outliers, err := domainresearch.SummarizeOutlierRobustness(ctx, trades, time.Time{})
		if err != nil {
			return BacktestWalkForward{}, err
		}
		metrics.OutlierRobustness = &outliers
		result.OutlierRobustness = append(result.OutlierRobustness, outliers)
		evaluation, err := domainresearch.EvaluateMetricsGates(metrics, foldPolicy)
		if err != nil {
			return BacktestWalkForward{}, err
		}
		result.FoldGates = append(result.FoldGates, evaluation)
		if evaluation.Passed {
			result.PassedFolds++
			continue
		}
		result.FailedFolds++
		for _, reason := range evaluation.Reasons {
			result.Reasons = append(result.Reasons, fmt.Sprintf("walk_forward_fold:%d:%s", fold.Index, reason))
		}
	}
	result.Passed = len(summary.Folds) > 0 && result.FailedFolds == 0
	return result, nil
}

func (s *Service) recordBacktestResult(ctx context.Context, run domainresearch.Run, finalStatus domainresearch.Status, outcome domainresearch.Outcome, summary string, metrics domainresearch.Metrics, reasons []string) (domainresearch.Result, domainresearch.Run, domainresearch.RecordResultStats, error) {
	result, err := domainresearch.NewResult(domainresearch.ResultInput{
		RunID:       run.RunID,
		FinalStatus: finalStatus,
		Outcome:     outcome,
		Summary:     summary,
		Metrics:     metrics,
		Reasons:     reasons,
		RecordedAt:  s.clock.Now(),
	})
	if err != nil {
		return domainresearch.Result{}, domainresearch.Run{}, domainresearch.RecordResultStats{}, err
	}
	finalRun, err := domainresearch.FinalizeRun(run, result)
	if err != nil {
		return domainresearch.Result{}, domainresearch.Run{}, domainresearch.RecordResultStats{}, err
	}
	stats, err := s.results.RecordResult(ctx, finalRun, result)
	if err != nil {
		return domainresearch.Result{}, domainresearch.Run{}, domainresearch.RecordResultStats{}, fmt.Errorf("record backtest result %q: %w", finalRun.RunID, err)
	}
	return result, finalRun, stats, nil
}

func backtestMetrics(coverage RegimeCoverage, summary domainbacktest.Summary, split BacktestSplit, walkForward BacktestWalkForward, skipped BacktestSkipped) domainresearch.Metrics {
	metrics := backtestSummaryMetrics(coverage, summary)
	metrics.FeatureEvaluationFailures = skipped.FeatureIncomplete
	if split.Included {
		metrics.TemporalPartitionVersion = split.PartitionVersion
		metrics.OutOfSample = true
		metrics.InSampleTrades = split.InSample.Trades
		metrics.InSampleNetPnL = split.InSample.NetPnL.String()
		metrics.InSampleFees = split.InSample.TotalFees.String()
		metrics.InSampleProfitFactor = split.InSample.ProfitFactor.String()
		metrics.InSampleProfitFactorDefined = split.InSample.ProfitFactorDefined
		metrics.InSampleMaxDrawdownPct = decimalPct(split.InSample.MaxDrawdown)
		metrics.OutOfSampleTrades = split.OutOfSample.Trades
		metrics.OutOfSampleNetPnL = split.OutOfSample.NetPnL.String()
		metrics.OutOfSampleFees = split.OutOfSample.TotalFees.String()
		if split.Purged != nil {
			metrics.PurgedSplitTrades = split.Purged.Trades
			metrics.PurgedSplitNetPnL = split.Purged.NetPnL.String()
			metrics.PurgedSplitFees = split.Purged.TotalFees.String()
		}
		metrics.OutOfSampleProfitFactor = split.OutOfSample.ProfitFactor.String()
		metrics.OutOfSampleProfitFactorDefined = split.OutOfSample.ProfitFactorDefined
		metrics.OutOfSampleMaxDrawdownPct = decimalPct(split.OutOfSample.MaxDrawdown)
	}
	if walkForward.Included {
		metrics.TemporalPartitionVersion = walkForward.Summary.PartitionVersion
		metrics.WalkForward = walkForward.Passed
		metrics.WalkForwardFolds = len(walkForward.Summary.Folds)
		metrics.WalkForwardPassedFolds = walkForward.PassedFolds
		metrics.WalkForwardFailedFolds = walkForward.FailedFolds
		metrics.WalkForwardTrades = walkForward.Trades
		net, fees := decimal.Zero, decimal.Zero
		for _, f := range walkForward.Summary.Folds {
			net = net.Add(f.Summary.NetPnL)
			fees = fees.Add(f.Summary.TotalFees)
		}
		metrics.WalkForwardNetPnL = net.String()
		metrics.WalkForwardFees = fees.String()
		if p := walkForward.Summary.Purged; p != nil {
			metrics.WalkForwardPurgedTrades = p.Trades
			metrics.WalkForwardPurgedNetPnL = p.NetPnL.String()
			metrics.WalkForwardPurgedFees = p.TotalFees.String()
		}
	}
	return metrics
}

func backtestSummaryMetrics(coverage RegimeCoverage, summary domainbacktest.Summary) domainresearch.Metrics {
	return domainresearch.Metrics{
		Trades:               summary.Trades,
		RegimeStates:         coverage.Observed,
		ExpectedRegimeStates: coverage.Expected,
		MissingRegimeStates:  coverage.Missing,
		RegimeCoveragePct:    coverage.Percent,
		FeesIncluded:         summary.Trades > 0,
		SpreadIncluded:       summary.Trades > 0,
		SlippageIncluded:     summary.Trades > 0,
		GrossProfit:          summary.GrossProfit.String(),
		GrossLoss:            summary.GrossLoss.String(),
		TotalFees:            summary.TotalFees.String(),
		NetPnL:               summary.NetPnL.String(),
		Expectancy:           summary.Expectancy.String(),
		ProfitFactor:         summary.ProfitFactor.String(),
		ProfitFactorDefined:  summary.ProfitFactorDefined,
		WinRatePct:           decimalPct(summary.WinRate),
		MaxDrawdownPct:       decimalPct(summary.MaxDrawdown),
		InitialEquity:        summary.InitialEquity.String(),
		FinalEquity:          summary.FinalEquity.String(),
	}
}

func decimalPct(value decimal.Decimal) float64 {
	percent, _ := value.Mul(decimal.NewFromInt(100)).Float64()
	return percent
}
