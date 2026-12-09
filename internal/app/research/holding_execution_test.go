package research_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func exactHoldingFixture(t *testing.T) holdingFixture {
	t.Helper()
	f := capturedHoldingFixture(t)
	f.req.ExecutionVersion = backtest.FixedExecutionVersion
	f.req.Costs = backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(1), SlippageBPS: decimal.RequireFromString("0.25"), SlippageConservativeFactor: decimal.RequireFromString("1.5")}
	return f
}

func TestHoldingModeledExecutionReconstructsAllTradesWithoutExtraQueries(t *testing.T) {
	for _, stage := range []string{"normal", "empty", "all_losing", "tiny_costs"} {
		t.Run(stage, func(t *testing.T) {
			f := exactHoldingFixture(t)
			if stage == "empty" {
				f.regimes.statesByKey["BTCUSDT|1"] = nil
			}
			if stage == "all_losing" {
				for i := range f.candles.candles {
					c := &f.candles.candles[i]
					c.Open, c.Close, c.High, c.Low = decimal.NewFromInt(100), decimal.NewFromInt(99), decimal.NewFromInt(101), decimal.NewFromInt(98)
				}
			}
			if stage == "tiny_costs" {
				f.req.Costs.TakerFeeBPS = decimal.New(1, -18)
				f.req.Costs.SpreadBPS = decimal.New(1, -20)
				f.req.Costs.SlippageBPS = decimal.Zero
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			queries, features := len(f.candles.queries), f.features.calls
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err != nil || proof.ExecutionVersion != backtest.FixedExecutionVersion || proof.ExecutionTrades != proof.TrainTrades+proof.TestTrades || proof.TrainSummaries != 4 || queries != len(f.candles.queries) || features != f.features.calls || r.PaperTradingAllowed || r.LiveTradingAllowed || f.recorder.result.RunID != "" {
				t.Fatal(proof, err)
			}
			if stage == "normal" && proof.ExecutionTrades != 9 {
				t.Fatal("fixture did not exercise all train/test rows", proof)
			}
			if stage == "empty" && proof.ExecutionTrades != 0 {
				t.Fatal("empty report invented fills")
			}
			if stage == "all_losing" && (proof.TestTrades != 0 || proof.ExecutionTrades == 0) {
				t.Fatal("unselected training was not reconstructed", proof)
			}
		})
	}
}

func TestHoldingModeledExecutionRejectsRehashedNonAccountingFields(t *testing.T) {
	for _, scope := range []string{"train", "test"} {
		for _, field := range []string{"entry_mid", "exit_mid", "entry_notional", "exit_notional", "entry_fee_bps", "exit_fee_bps", "entry_spread", "exit_spread", "entry_slippage", "exit_slippage", "return"} {
			t.Run(scope+"/"+field, func(t *testing.T) {
				f := exactHoldingFixture(t)
				r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
				if err != nil {
					t.Fatal(err)
				}
				row := &r.Windows[0].Training[0].Ledger.Rows[0].Trade
				if scope == "test" {
					row = &r.Windows[0].TestTrades[0].Trade
				}
				targets := map[string]*decimal.Decimal{"entry_mid": &row.Entry.MidPrice, "exit_mid": &row.Exit.MidPrice, "entry_notional": &row.Entry.Notional, "exit_notional": &row.Exit.Notional, "entry_fee_bps": &row.Entry.FeeBPS, "exit_fee_bps": &row.Exit.FeeBPS, "entry_spread": &row.Entry.SpreadBPS, "exit_spread": &row.Exit.SpreadBPS, "entry_slippage": &row.Entry.SlippageBPS, "exit_slippage": &row.Exit.SlippageBPS, "return": &row.Return}
				v := targets[field]
				*v = v.Add(decimal.NewFromInt(1))
				if scope == "train" {
					rehashCapturedTrain(t, &r.Windows[0].Training[0])
				} else {
					rehashCapturedTest(t, &r.Windows[0])
				}
				proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
				if err == nil || !strings.Contains(err.Error(), "modeled execution mismatch") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
					t.Fatal("rehashed fill-model contradiction passed", proof, err)
				}
			})
		}
	}
}

func TestHoldingModeledExecutionBindsFrozenCostModelAndVersion(t *testing.T) {
	for _, field := range []string{"fee", "spread", "slippage", "factor"} {
		t.Run(field, func(t *testing.T) {
			f := exactHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			targets := map[string]*decimal.Decimal{"fee": &r.Settings.Costs.TakerFeeBPS, "spread": &r.Settings.Costs.SpreadBPS, "slippage": &r.Settings.Costs.SlippageBPS, "factor": &r.Settings.Costs.SlippageConservativeFactor}
			v := targets[field]
			*v = v.Add(decimal.NewFromInt(1))
			r.SettingsSHA256, err = research.ExperimentHash(struct {
				Version  string
				Run      research.Run
				Settings app.HoldingWalkForwardRequest
			}{research.HoldingWalkForwardVersion, r.SourceRun, r.Settings})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "modeled execution mismatch") {
				t.Fatal("changed frozen model agreed with old fills", err)
			}
		})
	}
	for _, stage := range []string{"unknown", "missing_summary", "missing_train"} {
		f := exactHoldingFixture(t)
		switch stage {
		case "unknown":
			f.req.ExecutionVersion = "future-v99"
		case "missing_summary":
			f.req.SummaryVersion = ""
		case "missing_train":
			f.req.TrainLedgerVersion = ""
		}
		got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err == nil || len(f.candles.queries) != 0 || f.features.calls != 0 || !reflect.DeepEqual(got, app.HoldingWalkForwardResult{}) {
			t.Fatal("unsupported model reached data reads", stage, err)
		}
	}
	f := exactHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	r.Settings.ExecutionVersion = ""
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatal("execution version not bound to settings", err)
	}
}

func TestHoldingModeledProducerAndVerifierIgnoreGlobalDivisionPrecision(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	var baseline string
	for _, precision := range []int{0, 3, 16, 64} {
		decimal.DivisionPrecision = precision
		f := exactHoldingFixture(t)
		r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err != nil {
			t.Fatal(precision, err)
		}
		proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
		if err != nil || proof.ExecutionTrades != 9 || decimal.DivisionPrecision != precision {
			t.Fatal(precision, proof, err)
		}
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if baseline != "" && baseline != string(raw) {
			t.Fatal("fake-source replay changed with global precision")
		}
		baseline = string(raw)
	}
}

func TestTradeGeneratorAttestsExecutionVersionAndRejectsUnsupportedModesBeforeReads(t *testing.T) {
	f := exactHoldingFixture(t)
	req := app.TradeGenerationRequest{Run: f.run, CloseWithinWindow: true, HoldingPeriodCandles: 1, Quantity: f.req.Quantity, Costs: f.req.Costs, ExecutionVersion: backtest.FixedExecutionVersion}
	got, err := f.service.GenerateRuleTrades(context.Background(), req)
	if err != nil || got.ExecutionVersion != backtest.FixedExecutionVersion || len(got.Trades) != 6 || got.BoundaryVersion != app.BoundedWindowVersion {
		t.Fatal("generator lost execution contract", got, err)
	}
	for _, stage := range []string{"unknown", "unsafe_quantity"} {
		f := exactHoldingFixture(t)
		req := req
		if stage == "unknown" {
			req.ExecutionVersion = "future-v99"
		} else {
			req.Quantity = decimal.New(1, 1000000000)
		}
		got, err := f.service.GenerateRuleTrades(context.Background(), req)
		if err == nil || len(f.candles.queries) != 0 || f.features.calls != 0 || !reflect.DeepEqual(got, app.TradeGenerationResult{}) {
			t.Fatal("unsafe generation reached data reads", stage, err)
		}
	}
}
