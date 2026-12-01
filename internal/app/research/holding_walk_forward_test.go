package research_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	domainhypothesis "github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

type holdingFixture struct {
	service  *app.Service
	req      app.HoldingWalkForwardRequest
	run      research.Run
	runs     *fakeRunRepository
	recorder *fakeResultRecorder
	regimes  *fakeRegimeRepository
	candles  *fakeCandleRepository
	features *fakeFeatureAssembler
}

func newHoldingFixture(t *testing.T) holdingFixture {
	t.Helper()
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	h := singleMarketHypothesisRecord(t, at.Add(-time.Hour))
	run := ruleEvaluationRun(t, at, h)
	run.WindowStart, run.Status = at.Add(-6*time.Minute), research.StatusCompleted
	var states []regime.State
	var candles []marketdata.Candle
	for i, prices := range [][2]string{{"100", "90"}, {"110", "111"}, {"100", "102"}, {"100", "103"}, {"100", "104"}, {"100", "105"}} {
		entry := run.WindowStart.Add(time.Duration(i) * time.Minute)
		states = append(states, testRuleRegimeState(entry, regime.RegimeTrendUp, 80))
		c := testBacktestCandle(entry, prices[0], prices[1])
		c.High, c.Low = decimal.Max(c.Open, c.Close).Add(decimal.NewFromInt(1)), decimal.Min(c.Open, c.Close).Sub(decimal.NewFromInt(1))
		candles = append(candles, c)
	}
	costs, err := backtest.NewCostModel(0, 0, 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	f := holdingFixture{run: run, runs: &fakeRunRepository{runs: []research.Run{run}}, recorder: &fakeResultRecorder{}, regimes: &fakeRegimeRepository{statesByKey: map[string][]regime.State{"BTCUSDT|1": states}}, candles: &fakeCandleRepository{candles: candles}, features: &fakeFeatureAssembler{featureSet: ruleFeatureSet("101", "100")},
		req: app.HoldingWalkForwardRequest{RunID: run.RunID, TrainBars: 2, TestBars: 2, MinTrainTrades: 1, Holdings: []int{1, 2}, InitialEquity: decimal.NewFromInt(1000), Quantity: decimal.NewFromInt(1), Costs: costs, FeatureLookback: time.Hour, TestGates: research.ResultGatePolicy{Enabled: true, MinTrades: 1, MinExpectancy: decimal.RequireFromString("0.01"), RequireOutOfSample: true, RequireWalkForward: true, RequireRegimeAnalysis: true}}}
	// Use the actual source record rather than a precomputed result or approval.
	f.service = app.NewService(&fakeHypothesisRepository{records: []domainhypothesis.Record{h}}, f.runs, app.WithResultRecorder(f.recorder), app.WithRegimeRepository(f.regimes), app.WithCandleRepository(f.candles), app.WithFeatureAssembler(f.features))
	return f
}

func TestHoldingWalkForwardSelectsOnTrainThenResetsOnNextTest(t *testing.T) {
	f := newHoldingFixture(t)
	before := f.run
	got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Windows) != 2 || got.Windows[0].SelectedHolding != 2 || got.Windows[1].SelectedHolding != 1 || got.TestNetPnL.String() != "12" || !got.AllTestGatesPassed || got.PassedWindows != 2 {
		t.Fatal("train/test selection mismatch", got)
	}
	if len(got.Windows[0].TestTrades) != 1 || len(got.Windows[1].TestTrades) != 2 || got.Windows[0].Test.Summary.NetPnL.String() != "3" || got.Windows[1].Test.Summary.NetPnL.String() != "9" {
		t.Fatal("test replay mismatch")
	}
	for _, w := range got.Windows {
		if !w.Test.Summary.InitialEquity.Equal(f.req.InitialEquity) || len(w.Test.LedgerSHA256) != 64 || w.Test.Metrics.ExpectancyR != "" {
			t.Fatal("test equity/risk evidence invented")
		}
		for _, trade := range w.TestTrades {
			if trade.Trade.Entry.Time.Before(w.Window.TestStart) || !trade.Trade.Entry.Time.Before(w.Window.TestEnd) || trade.Trade.Exit.Time.After(w.Window.TestEnd) {
				t.Fatal("cross-boundary test outcome")
			}
		}
	}
	if got.PaperTradingAllowed || got.LiveTradingAllowed || got.AppliedTestGates.RequireOutOfSample || got.AppliedTestGates.RequireWalkForward || !got.Settings.TestGates.RequireOutOfSample || !got.AppliedTestGates.RequireRegimeAnalysis {
		t.Fatal("diagnostic claimed permission or changed unrelated gates")
	}
	if len(f.runs.runs) != 1 || !reflect.DeepEqual(f.runs.runs[0], before) || f.recorder.result.RunID != "" {
		t.Fatal("read-only evaluation rewrote source journals")
	}
	if len(f.candles.queries) != 6 {
		t.Fatal("unexpected candidate/test evaluations", len(f.candles.queries))
	}
	for i, q := range f.candles.queries {
		starts := []time.Time{before.WindowStart, before.WindowStart, before.WindowStart.Add(2 * time.Minute), before.WindowStart.Add(2 * time.Minute), before.WindowStart.Add(2 * time.Minute), before.WindowStart.Add(4 * time.Minute)}
		if !q.Start.Equal(starts[i]) || !q.End.Equal(q.Start.Add(2*time.Minute)) {
			t.Fatal("candidate read beyond its own window", q)
		}
	}
	f.req.Holdings[0] = 99
	if got.Plan.Holdings[0] != 1 || got.Settings.Holdings[0] != 1 {
		t.Fatal("report aliases caller's mutable plan")
	}
}

func TestHoldingSelectionCannotSeeChangedFutureOutcomes(t *testing.T) {
	for _, close := range []string{"50", "1000"} {
		t.Run(close, func(t *testing.T) {
			f := newHoldingFixture(t)
			baseline, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			for i := 2; i < len(f.candles.candles); i++ {
				c := &f.candles.candles[i]
				c.Close = decimal.RequireFromString(close)
				c.High, c.Low = decimal.Max(c.Open, c.Close).Add(decimal.NewFromInt(1)), decimal.Min(c.Open, c.Close).Sub(decimal.NewFromInt(1))
			}
			changed, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(baseline.Windows[0].Training, changed.Windows[0].Training) || baseline.Windows[0].SelectedHolding != changed.Windows[0].SelectedHolding || baseline.Windows[0].Test.LedgerSHA256 == changed.Windows[0].Test.LedgerSHA256 {
				t.Fatal("future outcomes affected train selection or failed to affect test")
			}
		})
	}
}

func TestHoldingWalkForwardSkipsTestWhenNoTrainCandidateQualifies(t *testing.T) {
	f := newHoldingFixture(t)
	for i := range f.candles.candles {
		c := &f.candles.candles[i]
		c.Open, c.Close, c.High, c.Low = decimal.NewFromInt(100), decimal.NewFromInt(99), decimal.NewFromInt(101), decimal.NewFromInt(98)
	}
	got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil || got.SkippedWindows != 2 || got.AllTestGatesPassed || len(f.candles.queries) != 4 {
		t.Fatal(got, err)
	}
	for _, w := range got.Windows {
		if w.Test != nil || w.SelectedHolding != 0 || w.Reason != "no_eligible_train_candidate" {
			t.Fatal("test was evaluated without a train selection")
		}
	}
}

func TestHoldingWalkForwardKeepsRAndOutlierGatesAndDisabledGatesVisible(t *testing.T) {
	for _, mode := range []string{"R", "outlier", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			f := newHoldingFixture(t)
			switch mode {
			case "R":
				f.req.TestGates.ExpectancyUnit = research.ExpectancyUnitR
			case "outlier":
				f.req.TestGates.RequireOutlierRobustness = true
			case "disabled":
				f.req.TestGates.Enabled = false
			}
			got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil || got.AllTestGatesPassed || got.PaperTradingAllowed || got.LiveTradingAllowed {
				t.Fatal(got, err)
			}
			if mode == "disabled" && got.UncheckedWindows != 2 {
				t.Fatal("disabled policy became a passing test")
			}
			if mode == "R" && (got.FailedWindows != 2 || !got.AppliedTestGates.MinExpectancy.Equal(f.req.TestGates.MinExpectancy)) {
				t.Fatal("missing R data waived")
			}
			if mode == "outlier" && got.FailedWindows != 1 {
				t.Fatal("one-trade test passed outlier guard")
			}
		})
	}
}

func TestHoldingWalkForwardDiscardsPartialResultsOnReadOrContextFailure(t *testing.T) {
	for _, stage := range []string{"regimes", "candles", "features", "canceled"} {
		t.Run(stage, func(t *testing.T) {
			f := newHoldingFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch stage {
			case "regimes":
				f.regimes.err = errors.New("read failed")
			case "candles":
				f.candles.err = errors.New("read failed")
			case "features":
				f.features.err = errors.New("read failed")
			case "canceled":
				cancel()
			}
			got, err := f.service.EvaluateHoldingWalkForward(ctx, f.req)
			if err == nil || !reflect.DeepEqual(got, app.HoldingWalkForwardResult{}) || f.recorder.result.RunID != "" {
				t.Fatal("partial evidence escaped", err)
			}
		})
	}
}

func TestHoldingWalkForwardRejectsUnsafeRequestsBeforeMarketReads(t *testing.T) {
	for _, change := range []func(*app.HoldingWalkForwardRequest){
		func(r *app.HoldingWalkForwardRequest) { r.RunID = "" },
		func(r *app.HoldingWalkForwardRequest) { r.Holdings = []int{1} },
		func(r *app.HoldingWalkForwardRequest) { r.Holdings = []int{2, 1} },
		func(r *app.HoldingWalkForwardRequest) { r.TrainBars = math.MaxInt },
		func(r *app.HoldingWalkForwardRequest) { r.Quantity = decimal.New(1, math.MaxInt32) },
		func(r *app.HoldingWalkForwardRequest) { r.InitialEquity = decimal.NewFromInt(0) },
		func(r *app.HoldingWalkForwardRequest) { r.FeatureLookback = -time.Second },
	} {
		f := newHoldingFixture(t)
		change(&f.req)
		if _, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req); err == nil || len(f.candles.queries) != 0 || f.features.calls != 0 {
			t.Fatal("unsafe request accessed market data", err)
		}
	}
}

type holdingFeatureFunc func(context.Context, appfeatures.ComputeRequest) (appfeatures.FeatureSet, error)

func (f holdingFeatureFunc) Compute(ctx context.Context, req appfeatures.ComputeRequest) (appfeatures.FeatureSet, error) {
	return f(ctx, req)
}

func TestHoldingWalkForwardDiscardsCompletedEarlierWindowsOnLateFailure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		f := newHoldingFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		assembler := holdingFeatureFunc(func(ctx context.Context, req appfeatures.ComputeRequest) (appfeatures.FeatureSet, error) {
			if f.features.calls == 8 {
				if canceled {
					cancel()
				} else {
					return appfeatures.FeatureSet{}, errors.New("last test read failed")
				}
			}
			return f.features.Compute(ctx, req)
		})
		h := singleMarketHypothesisRecord(t, f.run.PlannedAt.Add(-time.Hour))
		s := app.NewService(&fakeHypothesisRepository{records: []domainhypothesis.Record{h}}, f.runs, app.WithRegimeRepository(f.regimes), app.WithCandleRepository(f.candles), app.WithFeatureAssembler(assembler), app.WithResultRecorder(f.recorder))
		got, err := s.EvaluateHoldingWalkForward(ctx, f.req)
		cancel()
		if err == nil || !reflect.DeepEqual(got, app.HoldingWalkForwardResult{}) || len(f.candles.queries) != 6 || f.recorder.result.RunID != "" {
			t.Fatal("partial completed windows escaped", err)
		}
		if canceled && !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost", err)
		}
	}
}
