package research_test

import (
	"context"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
)

func TestConfiguredBacktestDoesNotInventRForFixedHorizonTrades(t *testing.T) {
	at := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	h := singleMarketHypothesisRecord(t, at.Add(-time.Hour))
	run := ruleEvaluationRun(t, at, h)
	states := &fakeRegimeRepository{statesByKey: map[string][]regime.State{"BTCUSDT|1": {
		testRuleRegimeState(at.Add(-3*time.Minute), regime.RegimeTrendUp, 80), testRuleRegimeState(at.Add(-2*time.Minute), regime.RegimeTrendUp, 80), testRuleRegimeState(at.Add(-time.Minute), regime.RegimeTrendUp, 80),
	}}}
	candles := &fakeCandleRepository{candles: []marketdata.Candle{testBacktestCandle(at.Add(-3*time.Minute), "100", "101"), testBacktestCandle(at.Add(-2*time.Minute), "100", "102"), testBacktestCandle(at.Add(-time.Minute), "100", "103")}}
	recorder := &fakeResultRecorder{stats: research.RecordResultStats{RunUpdated: 1, ResultInserted: 1}}
	s := testBacktestService(at, h, run, recorder, states, &fakeFeatureAssembler{featureSet: ruleFeatureSet("101", "100")}, candles)
	req := validBacktestRequest(t, run.RunID)
	var err error
	req.ResultGates, err = (config.Config{Research: config.ResearchConfig{MinTrades: 1, MinExpectancyR: 0.05, MaxDrawdownPct: 100, RequireOutOfSample: true, RequireWalkForward: true, RequireRegimeAnalysis: true}}).ResearchResultGatePolicy()
	if err != nil {
		t.Fatal(err)
	}
	req.OutOfSampleStart = at.Add(-2 * time.Minute)
	req.WalkForwardFolds = 3
	got, err := s.BacktestRules(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Result.Outcome != research.OutcomeInconclusive || got.Gates.Passed || got.Result.Metrics.ExpectancyR != "" || got.Result.Metrics.RiskNormalizedTrades != 0 || got.Result.Metrics.Expectancy == "" || got.Result.Metrics.Trades != 3 {
		t.Fatalf("fixed-horizon trades fabricated R or became candidate %+v", got)
	}
	if !containsReason(got.Result.Reasons, "validation_incomplete:expectancy_r") {
		t.Fatal("R absence was not explained", got.Result.Reasons)
	}
}
