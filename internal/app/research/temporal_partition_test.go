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

func TestBacktestPersistsCrossBoundaryTradeOutsideTrainAndFoldScores(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h := singleMarketHypothesisRecord(t, at.Add(-time.Hour))
	run := ruleEvaluationRun(t, at, h)
	run.WindowStart = at.Add(-4 * time.Minute)
	states := &fakeRegimeRepository{statesByKey: map[string][]regime.State{"BTCUSDT|1": {testRuleRegimeState(at.Add(-4*time.Minute), regime.RegimeTrendUp, 80), testRuleRegimeState(at.Add(-3*time.Minute), regime.RegimeTrendUp, 80), testRuleRegimeState(at.Add(-2*time.Minute), regime.RegimeTrendUp, 80), testRuleRegimeState(at.Add(-time.Minute), regime.RegimeTrendUp, 80)}}}
	candles := &fakeCandleRepository{candles: []marketdata.Candle{testBacktestCandle(at.Add(-4*time.Minute), "100", "101"), testBacktestCandle(at.Add(-3*time.Minute), "100", "110"), testBacktestCandle(at.Add(-2*time.Minute), "100", "101"), testBacktestCandle(at.Add(-time.Minute), "100", "101")}}
	recorder := &fakeResultRecorder{stats: research.RecordResultStats{RunUpdated: 1, ResultInserted: 1}}
	s := testBacktestService(at, h, run, recorder, states, &fakeFeatureAssembler{featureSet: ruleFeatureSet("101", "100")}, candles)
	req := validBacktestRequest(t, run.RunID)
	req.HoldingPeriodCandles = 2
	req.OutOfSampleStart = at.Add(-3 * time.Minute)
	req.WalkForwardFolds = 4
	got, err := s.BacktestRules(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Result.Metrics
	if p := m.OutlierRobustness; p == nil || p.Full.Trades != 2 || p.OutOfSample == nil || p.OutOfSample.Trades != 1 || p.OutOfSample.NetPnL != "1" {
		t.Fatal("outlier evidence moved a purged train trade into OOS")
	}
	if !reflect.DeepEqual(recorder.result, got.Result) || recorder.run.RunID != run.RunID {
		t.Fatal("recorded result differs from the returned partition report")
	}
	if m.Trades != 2 || m.NetPnL != "11" || m.InSampleTrades != 0 || m.OutOfSampleTrades != 1 || m.PurgedSplitTrades != 1 || m.PurgedSplitNetPnL != "10" || m.PurgedSplitFees != "0" || m.WalkForwardTrades != 0 || m.WalkForwardPurgedTrades != 2 || m.WalkForwardPurgedNetPnL != "11" {
		t.Fatalf("cross-boundary accounting %+v", m)
	}
	if got.Result.Outcome != research.OutcomeInconclusive || got.Split.Purged == nil || got.WalkForward.Summary.Purged == nil {
		t.Fatal("disabled gates or purged outcomes became candidate")
	}
	if err := research.ValidateResult(got.Result); err != nil {
		t.Fatal("persisted partition metrics are incoherent", err)
	}
	if !containsReason(got.Result.Reasons, "split_purged_trades:1") || !containsReason(got.Result.Reasons, "walk_forward_purged_trades:2") {
		t.Fatal("purge reason was hidden", got.Result.Reasons)
	}
}
