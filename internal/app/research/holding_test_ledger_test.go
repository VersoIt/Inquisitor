package research_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func rehashCapturedTest(t *testing.T, w *app.HoldingWindowResult) {
	t.Helper()
	h := sha256.New()
	_, _ = h.Write([]byte(research.HoldingWalkForwardVersion + "\n" + app.BoundedWindowVersion + "\n"))
	for _, row := range w.TestTrades {
		if err := json.NewEncoder(h).Encode(row); err != nil {
			t.Fatal(err)
		}
	}
	w.Test.LedgerSHA256 = hex.EncodeToString(h.Sum(nil))
}

func TestCapturedTestLedgerReconcilesGeneratedTradesCostsAndCutoffs(t *testing.T) {
	for _, costs := range []bool{false, true} {
		f := newHoldingFixture(t)
		if costs {
			var err error
			f.req.Costs, err = backtest.NewCostModel(2, 10, 2, 1, 1)
			if err != nil {
				t.Fatal(err)
			}
		}
		r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for i := range r.Windows {
			w := &r.Windows[i]
			count += len(w.TestTrades)
			old := w.Test.LedgerSHA256
			rehashCapturedTest(t, w)
			if old != w.Test.LedgerSHA256 {
				t.Fatal("producer ledger hash contract changed")
			}
		}
		proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
		if err != nil || proof.TestTrades != count || count != 3 || proof.Version != "holding-review-consistency-v8" || proof.SummaryVersion != "" || proof.TestSummaries != 0 || proof.ExecutionVersion != "" || proof.ExecutionTrades != 0 || proof.ActivitySamples != 2 {
			t.Fatal(proof, err)
		}
		if !r.Windows[0].TestTrades[0].Trade.Exit.Time.Equal(r.Windows[0].Window.TestEnd) {
			t.Fatal("cutoff fixture not exercised")
		}
		if costs && !r.Windows[0].Test.Summary.TotalFees.IsPositive() {
			t.Fatal("fee fixture has no fees")
		}
	}
}

func TestCapturedTestLedgerAcceptsLossesBreakevenAndEmptyTest(t *testing.T) {
	for _, tc := range []struct {
		name             string
		closes           []string
		wins, losses, be int
		net              string
	}{
		{"losses", []string{"96", "95"}, 0, 2, 0, "-9"},
		{"breakeven", []string{"100", "100"}, 0, 0, 2, "0"},
		{"mixed_zero_net", []string{"104", "96"}, 1, 1, 0, "0"},
		{"empty", nil, 0, 0, 0, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHoldingFixture(t)
			if tc.closes == nil {
				f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][:4]
			} else {
				for i, raw := range tc.closes {
					c := &f.candles.candles[4+i]
					c.Close = decimal.RequireFromString(raw)
					c.High = decimal.Max(c.Open, c.Close).Add(decimal.NewFromInt(1))
					c.Low = decimal.Min(c.Open, c.Close).Sub(decimal.NewFromInt(1))
				}
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			w := r.Windows[1]
			if w.SelectedHolding != 1 || w.Test == nil {
				t.Fatal("fixture did not select a test sample")
			}
			s := w.Test.Summary
			if s.Wins != tc.wins || s.Losses != tc.losses || s.Breakeven != tc.be || s.NetPnL.String() != tc.net || s.Trades != len(tc.closes) {
				t.Fatal("fixture outcomes differ", s)
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err != nil || proof.TestTrades != 1+len(tc.closes) {
				t.Fatal(proof, err)
			}
		})
	}
}

func TestCapturedTestLedgerRejectsRehashedTradeAndSummaryContradictions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*app.HoldingWalkForwardResult)
	}{
		{"missing_rows", func(r *app.HoldingWalkForwardResult) { r.Windows[0].TestTrades = nil }},
		{"outside_window", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].TestTrades[0].Trade
			row.Entry.Time = r.Windows[0].Window.TestEnd
			row.Exit.Time = row.Entry.Time.Add(2 * time.Minute)
		}},
		{"unaligned_entry", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].TestTrades[0].Trade
			row.Entry.Time = row.Entry.Time.Add(time.Second)
			row.Exit.Time = row.Exit.Time.Add(time.Second)
		}},
		{"wrong_horizon", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].TestTrades[0].Trade.Exit.Time = r.Windows[0].TestTrades[0].Trade.Entry.Time.Add(time.Minute)
		}},
		{"reordered", func(r *app.HoldingWalkForwardResult) {
			w := &r.Windows[1]
			w.TestTrades[0], w.TestTrades[1] = w.TestTrades[1], w.TestTrades[0]
		}},
		{"overlap", func(r *app.HoldingWalkForwardResult) { r.Windows[1].TestTrades[1] = r.Windows[1].TestTrades[0] }},
		{"quantity", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].TestTrades[0].Trade
			row.Entry.Quantity = decimal.NewFromInt(2)
			row.Exit.Quantity = decimal.NewFromInt(2)
		}},
		{"executed_pnl", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].TestTrades[0].Trade
			row.Exit.ExecutedPrice = row.Exit.ExecutedPrice.Add(decimal.NewFromInt(1))
		}},
		{"fees", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].TestTrades[0].Trade.Entry.Fee = decimal.NewFromInt(1)
		}},
		{"net_pnl", func(r *app.HoldingWalkForwardResult) {
			r.Windows[0].TestTrades[0].Trade.NetPnL = decimal.NewFromInt(999)
		}},
		{"self_consistent_trade_wrong_summary", func(r *app.HoldingWalkForwardResult) {
			row := &r.Windows[0].TestTrades[0].Trade
			row.Exit.ExecutedPrice = row.Exit.ExecutedPrice.Add(decimal.NewFromInt(1))
			row.GrossPnL = row.GrossPnL.Add(decimal.NewFromInt(1))
			row.NetPnL = row.NetPnL.Add(decimal.NewFromInt(1))
		}},
		{"unknown_regime", func(r *app.HoldingWalkForwardResult) { r.Windows[0].TestTrades[0].EntryRegime = "UNKNOWN" }},
		{"regime_attribution", func(r *app.HoldingWalkForwardResult) { r.Windows[0].TestTrades[0].EntryRegime = regime.RegimeRange }},
		{"outlier", func(r *app.HoldingWalkForwardResult) {
			s := &r.Windows[1].Test.Metrics.OutlierRobustness.Full
			s.BestNetPnL = "4.5"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(&r)
			for i := range r.Windows {
				rehashCapturedTest(t, &r.Windows[i])
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "test ledger") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("forged test ledger verified", proof, err)
			}
		})
	}
}

func TestCapturedTestLedgerHashBindsFieldsOutsideMoneyChecks(t *testing.T) {
	f := newHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	r.Windows[0].TestTrades[0].Trade.Entry.MidPrice = decimal.NewFromInt(777)
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatal("changed row escaped ledger hash", err)
	}
}
