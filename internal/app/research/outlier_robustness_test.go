package research_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
)

func TestBacktestPersistsAndRejectsOOSSingleTradeDependency(t *testing.T) {
	for _, tc := range []struct {
		name      string
		exits     []string
		oneOOS    bool
		remaining string
		outcome   research.Outcome
	}{
		{"independent positive remainder", []string{"103", "102", "99"}, false, "1", research.OutcomeCandidate},
		{"training gains cannot conceal OOS dependence", []string{"110", "95", "96"}, false, "-9", research.OutcomeRejected},
		{"zero is not a pass", []string{"102", "101", "99"}, false, "0", research.OutcomeRejected},
		{"one OOS winner", []string{"110", "100", "100"}, true, "0", research.OutcomeRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			h := singleMarketHypothesisRecord(t, at.Add(-time.Hour))
			run := ruleEvaluationRun(t, at, h)
			run.WindowStart = at.Add(-6 * time.Minute)
			var states []regime.State
			var candles []marketdata.Candle
			exits := append([]string{"110", "110", "110"}, tc.exits...)
			for i, exit := range exits {
				entryAt := run.WindowStart.Add(time.Duration(i) * time.Minute)
				r := regime.RegimeTrendUp
				if tc.oneOOS && i > 3 {
					r = regime.RegimeNoTrade
				}
				states = append(states, testRuleRegimeState(entryAt, r, 80))
				candles = append(candles, testBacktestCandle(entryAt, "100", exit))
			}
			recorder := &fakeResultRecorder{stats: research.RecordResultStats{RunUpdated: 1, ResultInserted: 1}}
			s := testBacktestService(at, h, run, recorder, &fakeRegimeRepository{statesByKey: map[string][]regime.State{"BTCUSDT|1": states}}, &fakeFeatureAssembler{featureSet: ruleFeatureSet("101", "100")}, &fakeCandleRepository{candles: candles})
			req := validBacktestRequest(t, run.RunID)
			req.OutOfSampleStart, req.WalkForwardFolds = at.Add(-3*time.Minute), 2
			req.ResultGates = research.ResultGatePolicy{Enabled: true, MinTrades: 1, RequireOutlierRobustness: true, RequireOutOfSample: true, RequireWalkForward: true, RequireRegimeAnalysis: true}
			got, err := s.BacktestRules(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			p := got.Result.Metrics.OutlierRobustness
			if p == nil || p.OutOfSample == nil || !reflect.DeepEqual(got.Result, recorder.result) {
				t.Fatal("diagnostic not persisted")
			}
			full, err := p.Full.WithoutBest()
			if err != nil || !full.NetPnL.IsPositive() {
				t.Fatal("fixture did not isolate OOS dependency", full, err)
			}
			oos, err := p.OutOfSample.WithoutBest()
			if err != nil || oos.NetPnL.String() != tc.remaining || got.Result.Outcome != tc.outcome {
				t.Fatal("OOS decision mismatch", oos, got.Result.Outcome, err)
			}
			if tc.outcome == research.OutcomeRejected && !containsReason(got.Result.Reasons, "gate_single_trade_dependency:out_of_sample") {
				t.Fatal("OOS refusal reason missing", got.Result.Reasons)
			}
			if len(got.WalkForward.OutlierRobustness) != 2 || !got.WalkForward.FoldGates[0].Passed || got.WalkForward.FoldGates[1].Passed != (tc.outcome == research.OutcomeCandidate) {
				t.Fatal("fold guard was disabled or used another window's trades")
			}
		})
	}
}
