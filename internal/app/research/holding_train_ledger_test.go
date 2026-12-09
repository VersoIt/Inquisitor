package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/shopspring/decimal"
)

func capturedHoldingFixture(t *testing.T) holdingFixture {
	t.Helper()
	f := newHoldingFixture(t)
	f.req.SummaryVersion = backtest.FixedSummaryVersion
	f.req.TrainLedgerVersion = app.HoldingTrainLedgerVersion
	return f
}

func rehashCapturedTrain(t *testing.T, c *app.HoldingTrainingResult) {
	t.Helper()
	w := app.HoldingWindowResult{Test: &c.Sample, TestTrades: c.Ledger.Rows}
	rehashCapturedTest(t, &w)
}

func TestCapturedTrainLedgersIncludeAllCandidatesAndSkippedWindows(t *testing.T) {
	for _, stage := range []string{"normal", "costs", "all_losing", "empty", "incomplete_coverage", "disabled_incomplete_test"} {
		t.Run(stage, func(t *testing.T) {
			f := capturedHoldingFixture(t)
			switch stage {
			case "costs":
				var err error
				f.req.Costs, err = backtest.NewCostModel(2, 10, 2, 1, 1)
				if err != nil {
					t.Fatal(err)
				}
			case "all_losing":
				for i := range f.candles.candles {
					c := &f.candles.candles[i]
					c.Open, c.Close, c.High, c.Low = decimal.NewFromInt(100), decimal.NewFromInt(99), decimal.NewFromInt(101), decimal.NewFromInt(98)
				}
			case "empty":
				f.regimes.statesByKey["BTCUSDT|1"] = nil
			case "incomplete_coverage":
				f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][1:]
			case "disabled_incomplete_test":
				f.req.TestGates.Enabled = false
				f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][:4]
			}
			legacyRequest := f.req
			legacyRequest.TrainLedgerVersion = ""
			legacy, err := f.service.EvaluateHoldingWalkForward(context.Background(), legacyRequest)
			if err != nil {
				t.Fatal(err)
			}
			queries := len(f.candles.queries)
			features := f.features.calls
			f.candles.queries = nil
			f.features.calls = 0
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for i := range r.Windows {
				for j := range r.Windows[i].Training {
					c := &r.Windows[i].Training[j]
					if c.Ledger == nil || len(c.Ledger.Rows) != c.Sample.Summary.Trades {
						t.Fatal("train candidate ledger missing", i, j)
					}
					count += len(c.Ledger.Rows)
					original := c.Sample.LedgerSHA256
					rehashCapturedTrain(t, c)
					if original != c.Sample.LedgerSHA256 {
						t.Fatal("captured train hash changed")
					}
				}
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err != nil || proof.TrainTrades != count || proof.TrainSummaries != 4 || proof.TrainLedgerVersion != app.HoldingTrainLedgerVersion || len(f.candles.queries) != queries || f.features.calls != features || r.PaperTradingAllowed || r.LiveTradingAllowed || f.recorder.result.RunID != "" {
				t.Fatal("train capture/verification changed replay or authority", proof, err)
			}
			if !r.TestNetPnL.Equal(legacy.TestNetPnL) || r.AllTestGatesPassed != legacy.AllTestGatesPassed || !reflect.DeepEqual(r.ParameterStability, legacy.ParameterStability) || !reflect.DeepEqual(r.Validation, legacy.Validation) {
				t.Fatal("capturing train rows changed research decisions")
			}
			if stage == "normal" && (count != 6 || r.Windows[0].SelectedHolding != 2 || r.Windows[1].SelectedHolding != 1) {
				t.Fatal("selection or fixture changed")
			}
			if stage == "all_losing" || stage == "empty" {
				if r.SkippedWindows != 2 || proof.TestSummaries != 0 {
					t.Fatal("skipped training was not retained", proof)
				}
			}
			if stage == "empty" && count != 0 {
				t.Fatal("empty train invented trades")
			}
			if stage == "disabled_incomplete_test" && (r.Windows[1].Reason != "test_regime_coverage_incomplete" || r.UncheckedWindows != 2 || r.AllTestGatesPassed) {
				t.Fatal("disabled gates hid incomplete data")
			}
		})
	}
}

func TestCapturedTrainLedgerFingerprintBindsNonMonetaryFields(t *testing.T) {
	f := capturedHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	r.Windows[0].Training[0].Ledger.Rows[0].Trade.Entry.MidPrice = decimal.NewFromInt(777)
	proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
	if err == nil || !strings.Contains(err.Error(), "train holding 1 ledger: ledger fingerprint mismatch") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
		t.Fatal("train row change escaped fingerprint", proof, err)
	}
}

func TestCapturedTrainLedgerRejectsRehashedContradictionsIncludingUnselectedCandidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*app.HoldingWalkForwardResult)
	}{
		{"missing_winner", func(r *app.HoldingWalkForwardResult) { r.Windows[0].Training[1].Ledger = nil }},
		{"missing_loser", func(r *app.HoldingWalkForwardResult) { r.Windows[0].Training[0].Ledger = nil }},
		{"missing_rows", func(r *app.HoldingWalkForwardResult) { r.Windows[0].Training[0].Ledger.Rows = nil }},
		{"reordered", func(r *app.HoldingWalkForwardResult) {
			rows := r.Windows[0].Training[0].Ledger.Rows
			rows[0], rows[1] = rows[1], rows[0]
		}},
		{"overlap", func(r *app.HoldingWalkForwardResult) { rows := r.Windows[0].Training[0].Ledger.Rows; rows[1] = rows[0] }},
		{"future_exit", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].Training[1].Ledger.Rows[0].Trade.Exit.Time = r.Windows[0].Window.TrainEnd.Add(time.Minute)
		}},
		{"wrong_horizon", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].Training[1].Ledger.Rows[0].Trade
			row.Exit.Time = row.Entry.Time.Add(time.Minute)
		}},
		{"unaligned", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].Training[1].Ledger.Rows[0].Trade
			row.Entry.Time = row.Entry.Time.Add(time.Second)
			row.Exit.Time = row.Exit.Time.Add(time.Second)
		}},
		{"quantity", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].Training[0].Ledger.Rows[0].Trade
			row.Entry.Quantity = decimal.NewFromInt(2)
			row.Exit.Quantity = decimal.NewFromInt(2)
		}},
		{"fees", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].Training[0].Ledger.Rows[0].Trade.Entry.Fee = decimal.NewFromInt(1)
		}},
		{"coherent_trade_wrong_summary", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].Training[0].Ledger.Rows[0].Trade
			row.Exit.ExecutedPrice = row.Exit.ExecutedPrice.Add(decimal.NewFromInt(1))
			row.GrossPnL = row.GrossPnL.Add(decimal.NewFromInt(1))
			row.NetPnL = row.NetPnL.Add(decimal.NewFromInt(1))
		}},
		{"regime", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].Training[0].Ledger.Rows[0].EntryRegime = regime.RegimeRange
		}},
		{"expectancy", func(r *app.HoldingWalkForwardResult) {
			s := &r.Windows[0].Training[0].Sample
			s.Summary.Expectancy = decimal.RequireFromString("-4.6")
			s.Metrics.Expectancy = "-4.6"
		}},
		{"profit_factor", func(r *app.HoldingWalkForwardResult) {
			s := &r.Windows[0].Training[0].Sample
			s.Summary.ProfitFactor = decimal.RequireFromString("0.2")
			s.Metrics.ProfitFactor = "0.2"
		}},
		{"win_rate", func(r *app.HoldingWalkForwardResult) {
			s := &r.Windows[0].Training[0].Sample
			s.Summary.WinRate = decimal.RequireFromString("0.6")
			s.Metrics.WinRatePct = 60
		}},
		{"drawdown", func(r *app.HoldingWalkForwardResult) {
			s := &r.Windows[0].Training[0].Sample
			s.Summary.MaxDrawdown = decimal.RequireFromString("0.02")
			s.Metrics.MaxDrawdownPct = 2
		}},
		{"outlier", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].Training[0].Sample.Metrics.OutlierRobustness.Full.BestNetPnL = "0.5"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := capturedHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(&r)
			for i := range r.Windows {
				for j := range r.Windows[i].Training {
					c := &r.Windows[i].Training[j]
					if c.Ledger != nil {
						rehashCapturedTrain(t, c)
					}
				}
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "train holding") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("contradictory captured train ledger verified", proof, err)
			}
		})
	}
}

func TestCapturedTrainLedgerVersionCannotBeStrippedOrInvented(t *testing.T) {
	f := capturedHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	r.Settings.TrainLedgerVersion = ""
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatal("version not bound to settings", err)
	}
	for _, version := range []string{app.HoldingTrainLedgerVersion, "future-v99"} {
		f := newHoldingFixture(t)
		f.req.TrainLedgerVersion = version
		got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err == nil || len(f.candles.queries) != 0 || f.features.calls != 0 || !reflect.DeepEqual(got, app.HoldingWalkForwardResult{}) {
			t.Fatal("unsafe train request reached market reads", err)
		}
	}
	legacy := newHoldingFixture(t)
	unmarked, err := legacy.service.EvaluateHoldingWalkForward(context.Background(), legacy.req)
	if err != nil {
		t.Fatal(err)
	}
	unmarked.Windows[0].Training[0].Ledger = &app.HoldingTrainLedger{}
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, unmarked)); err == nil || !strings.Contains(err.Error(), "without frozen ledger version") {
		t.Fatal("unmarked train evidence accepted", err)
	}
}
