package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
)

func TestBacktestPersistsEntryRegimeOutcomesRatherThanCoverageOrExitRegime(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		holding                          int
		partial, gates                   bool
		trades, rangeTrades, trendTrades int
		net, rangeNet, trendNet          string
	}{
		{"each entry classified", 1, false, false, 4, 2, 2, "11", "11", "0"},
		{"regime changes while holding", 2, false, false, 2, 1, 1, "9", "-1", "10"},
		{"partial coverage is separate", 1, true, false, 3, 1, 2, "1", "1", "0"},
		{"fold gates use attributed entries", 1, false, true, 4, 2, 2, "11", "11", "0"},
		{"purged trades cannot validate empty folds", 2, false, true, 2, 1, 1, "9", "-1", "10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			h := singleMarketHypothesisRecord(t, at.Add(-time.Hour))
			raw := []byte(strings.Replace(h.RawYAML, "    - TREND_UP", "    - TREND_UP\n    - RANGE", 1))
			spec, err := hypothesis.ParseYAML(raw)
			if err != nil {
				t.Fatal(err)
			}
			h, err = hypothesis.NewRecord(spec, h.SourcePath, raw, h.ImportedAt)
			if err != nil {
				t.Fatal(err)
			}
			run := ruleEvaluationRun(t, at, h)
			run.WindowStart = at.Add(-4 * time.Minute)
			states := []regime.State{
				testRuleRegimeState(at.Add(-4*time.Minute), regime.RegimeTrendUp, 80),
				testRuleRegimeState(at.Add(-3*time.Minute), regime.RegimeRange, 80),
				testRuleRegimeState(at.Add(-2*time.Minute), regime.RegimeRange, 80),
				testRuleRegimeState(at.Add(-time.Minute), regime.RegimeTrendUp, 80),
			}
			if tc.partial {
				states = append(states[:1:1], states[2:]...)
			}
			regimes := &fakeRegimeRepository{statesByKey: map[string][]regime.State{"BTCUSDT|1": states}}
			candles := &fakeCandleRepository{candles: []marketdata.Candle{
				testBacktestCandle(at.Add(-4*time.Minute), "100", "101"),
				testBacktestCandle(at.Add(-3*time.Minute), "100", "110"),
				testBacktestCandle(at.Add(-2*time.Minute), "100", "101"),
				testBacktestCandle(at.Add(-time.Minute), "100", "99"),
			}}
			recorder := &fakeResultRecorder{stats: research.RecordResultStats{RunUpdated: 1, ResultInserted: 1}}
			s := testBacktestService(at, h, run, recorder, regimes, &fakeFeatureAssembler{featureSet: ruleFeatureSet("101", "100")}, candles)
			req := validBacktestRequest(t, run.RunID)
			req.HoldingPeriodCandles, req.MinRegimeCoveragePct = tc.holding, 50
			req.OutOfSampleStart, req.WalkForwardFolds = at.Add(-3*time.Minute), 4
			req.ResultGates = research.ResultGatePolicy{Enabled: tc.gates, RequireRegimeAnalysis: true, RequireWalkForward: true, RequireOutOfSample: true, MinTrades: 1}
			got, err := s.BacktestRules(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			m := got.Result.Metrics
			if !m.RegimeAnalysisIncluded || m.Trades != tc.trades || m.NetPnL != tc.net || m.RegimePerformance == nil || len(m.RegimePerformance.Groups) != 2 {
				t.Fatalf("attributed metrics %+v", m)
			}
			groups := m.RegimePerformance.Groups
			if groups[0].Regime != regime.RegimeRange || groups[0].Trades != tc.rangeTrades || groups[0].NetPnL != tc.rangeNet || groups[1].Regime != regime.RegimeTrendUp || groups[1].Trades != tc.trendTrades || groups[1].NetPnL != tc.trendNet {
				t.Fatalf("entry attribution %+v", groups)
			}
			if tc.partial && m.MissingRegimeStates != 1 {
				t.Fatal("performance calculation hid coverage gap")
			}
			if tc.holding == 2 && (m.PurgedSplitTrades != 1 || m.WalkForwardPurgedTrades != 2) {
				t.Fatal("full-ledger regime accounting removed temporally purged trades")
			}
			wantOutcome := research.OutcomeInconclusive
			if tc.gates {
				wantOutcome = research.OutcomeCandidate
				if tc.holding == 2 {
					wantOutcome = research.OutcomeRejected
				}
				if len(got.WalkForward.RegimePerformance) != 4 || len(got.WalkForward.FoldGates) != 4 {
					t.Fatal("fold evidence missing")
				}
				for i, evaluation := range got.WalkForward.FoldGates {
					seen := false
					for _, check := range evaluation.Checks {
						if check.Name == "regime_analysis" {
							seen = true
							if check.Passed != (tc.holding == 1) {
								t.Fatal("fold gate accepted purged outcomes or rejected attributed entries")
							}
						}
					}
					if !seen {
						t.Fatal("regime gate was silently disabled for folds")
					}
					if tc.holding == 1 {
						groups := got.WalkForward.RegimePerformance[i].Groups
						if len(groups) != 1 || groups[0].Regime != states[i].Regime {
							t.Fatal("fold used another entry's regime")
						}
					}
				}
			}
			if !reflect.DeepEqual(recorder.result, got.Result) || got.Result.Outcome != wantOutcome {
				t.Fatal("attribution persistence or gate outcome mismatch", got.Result.Outcome)
			}
		})
	}
}
