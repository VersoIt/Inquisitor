package research_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func stableHoldingFixture(t *testing.T) holdingFixture {
	t.Helper()
	f := newHoldingFixture(t)
	f.run.WindowStart = f.run.WindowEnd.Add(-9 * time.Minute)
	f.runs.runs[0] = f.run
	f.req.TrainBars, f.req.TestBars, f.req.Holdings = 3, 3, []int{1, 2, 3}
	f.req.StabilityPolicy = &research.HoldingStabilityPolicy{Version: research.HoldingStabilityPolicyVersion, MinWindows: 2, MinNeighborRetentionPct: "50", MaxSelectionChangeBPS: 0}
	f.regimes.statesByKey["BTCUSDT|1"] = nil
	f.candles.candles = nil
	// Each independent three-bar train has H1=5, H2=10, H3=5 net. Features
	// remain explicit synthetic inputs; this is not production-edge evidence.
	for i := 0; i < 9; i++ {
		prices := [][2]string{{"100", "100"}, {"100", "110"}, {"110", "105"}}[i%3]
		entry := f.run.WindowStart.Add(time.Duration(i) * time.Minute)
		f.regimes.statesByKey["BTCUSDT|1"] = append(f.regimes.statesByKey["BTCUSDT|1"], testRuleRegimeState(entry, regime.RegimeTrendUp, 80))
		c := testBacktestCandle(entry, prices[0], prices[1])
		c.High, c.Low = decimal.Max(c.Open, c.Close).Add(decimal.NewFromInt(1)), decimal.Min(c.Open, c.Close).Sub(decimal.NewFromInt(1))
		f.candles.candles = append(f.candles.candles, c)
	}
	return f
}

func TestHoldingReviewCombinesDeclaredStabilityAndExistingTestGates(t *testing.T) {
	for _, stage := range []string{"pass", "retention_failure", "missing_policy", "disabled_tests", "missing_R"} {
		t.Run(stage, func(t *testing.T) {
			f := stableHoldingFixture(t)
			want := research.HoldingChecksPassed
			switch stage {
			case "retention_failure":
				f.req.StabilityPolicy.MinNeighborRetentionPct = "50.000000000000000001"
				want = research.HoldingChecksFailed
			case "missing_policy":
				f.req.StabilityPolicy = nil
				want = research.HoldingInconclusive
			case "disabled_tests":
				f.req.TestGates.Enabled = false
				want = research.HoldingInconclusive
			case "missing_R":
				f.req.TestGates.ExpectancyUnit = research.ExpectancyUnitR
				want = research.HoldingInconclusive
			}
			got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil || got.Validation == nil || got.Validation.Status != want {
				t.Fatal(got, err)
			}
			if stage == "pass" || stage == "retention_failure" || stage == "missing_policy" {
				if !got.AllTestGatesPassed {
					t.Fatal("stability changed legacy test-gate meaning")
				}
			}
			if len(f.candles.queries) != 8 || got.PaperTradingAllowed || got.LiveTradingAllowed || f.recorder.result.RunID != "" {
				t.Fatal("review performed extra replays or changed authority")
			}
			if stage == "disabled_tests" || stage == "missing_R" {
				if got.Validation.Stability == nil || got.Validation.Stability.Status != research.HoldingChecksPassed {
					t.Fatal("incomplete test evidence changed train stability")
				}
			}
			if stage == "pass" {
				if got.Windows[0].SelectedHolding != 2 || got.Windows[1].SelectedHolding != 2 || got.Validation.Stability == nil || got.Validation.Stability.Status != research.HoldingChecksPassed {
					t.Fatal("wrong stable fixture", got.Validation)
				}
				f.req.StabilityPolicy.MinWindows = 99
				if got.Settings.StabilityPolicy.MinWindows != 2 || got.Validation.Stability.Policy.MinWindows != 2 {
					t.Fatal("policy aliases mutable caller input")
				}
			}
		})
	}
}

func TestChangingStabilityPolicyChangesFingerprintNotSelectionOrLedgers(t *testing.T) {
	f := stableHoldingFixture(t)
	first, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	f.req.StabilityPolicy.MinNeighborRetentionPct = "60"
	second, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	if first.SettingsSHA256 == second.SettingsSHA256 || first.Validation.Status != research.HoldingChecksPassed || second.Validation.Status != research.HoldingChecksFailed {
		t.Fatal("threshold change unbound to evidence")
	}
	if !reflect.DeepEqual(first.Windows, second.Windows) || !reflect.DeepEqual(first.ParameterStability, second.ParameterStability) {
		t.Fatal("stability thresholds retuned candidate selection or test replay")
	}
	// Mutate only the last unseen test. Both earlier/later train windows stay
	// identical; only test outcomes and the combined review may change.
	for i := 6; i < 9; i++ {
		c := &f.candles.candles[i]
		c.Close = decimal.NewFromInt(1)
		c.Low = decimal.RequireFromString("0.01")
	}
	changed, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second.Validation.Stability, changed.Validation.Stability) || !reflect.DeepEqual(second.ParameterStability, changed.ParameterStability) || second.Windows[1].Test.LedgerSHA256 == changed.Windows[1].Test.LedgerSHA256 {
		t.Fatal("unseen test outcomes leaked into train stability")
	}
}

func TestMissingStabilityPolicyPreservesLegacySettingsHashAndDoesNotInventReview(t *testing.T) {
	f := newHoldingFixture(t)
	got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	type legacySettings struct {
		RunID                                  string
		TrainBars, TestBars, MinTrainTrades    int
		Holdings                               []int
		InitialEquity, Quantity                decimal.Decimal
		Costs                                  backtest.CostModel
		FeatureLookback                        time.Duration
		CandleLimit, TradeLimit, SnapshotLimit int
		TestGates                              research.ResultGatePolicy
	}
	s := got.Settings
	legacy := legacySettings{s.RunID, s.TrainBars, s.TestBars, s.MinTrainTrades, s.Holdings, s.InitialEquity, s.Quantity, s.Costs, s.FeatureLookback, s.CandleLimit, s.TradeLimit, s.SnapshotLimit, s.TestGates}
	hash, err := research.ExperimentHash(struct {
		Version  string
		Run      research.Run
		Settings legacySettings
	}{research.HoldingWalkForwardVersion, got.SourceRun, legacy})
	if err != nil || hash != got.SettingsSHA256 || got.Validation == nil || got.Validation.Status != research.HoldingInconclusive {
		t.Fatal("legacy hash changed or missing policy passed", hash, err)
	}
	var old app.HoldingWalkForwardResult
	if err := json.Unmarshal([]byte(`{"Version":"train-net-holding-walk-forward-v1"}`), &old); err != nil || old.Validation != nil || old.Settings.StabilityPolicy != nil {
		t.Fatal("legacy JSON invented new checks", err)
	}
	f.req.StabilityPolicy = &research.HoldingStabilityPolicy{}
	f.candles.queries = nil
	f.features.calls = 0
	invalid, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err == nil || !reflect.DeepEqual(invalid, app.HoldingWalkForwardResult{}) || len(f.candles.queries) != 0 || f.features.calls != 0 {
		t.Fatal("invalid policy reached market reads", err)
	}
}
