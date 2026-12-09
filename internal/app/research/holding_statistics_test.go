package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func TestHoldingFixedStatisticsVersionIsFrozenAndLegacyRemainsLimited(t *testing.T) {
	var legacyHash string
	for _, version := range []string{"", backtest.FixedSummaryVersion} {
		for _, empty := range []bool{false, true} {
			f := newHoldingFixture(t)
			f.req.SummaryVersion = version
			if empty {
				f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][:4]
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			wantSummaries := 0
			if version != "" {
				wantSummaries = 2 // Includes the genuinely empty selected test sample.
			}
			if err != nil || proof.SummaryVersion != version || r.Settings.SummaryVersion != version || proof.TestSummaries != wantSummaries || r.PaperTradingAllowed || r.LiveTradingAllowed {
				t.Fatal(proof, err)
			}
			if !empty {
				if version == "" {
					legacyHash = r.SettingsSHA256
				} else if r.SettingsSHA256 == legacyHash {
					t.Fatal("summary algorithm omitted from settings fingerprint")
				}
			}
			if version != "" {
				r.Settings.SummaryVersion = ""
				if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "fingerprint") {
					t.Fatal("summary version could be silently stripped", err)
				}
			}
		}
	}
	f := newHoldingFixture(t)
	f.req.SummaryVersion = "future-summary-v99"
	got, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err == nil || !strings.Contains(err.Error(), "unsupported holding summary version") || !reflect.DeepEqual(got, app.HoldingWalkForwardResult{}) || len(f.candles.queries) != 0 || f.features.calls != 0 {
		t.Fatal("unknown algorithm reached market reads", got, err)
	}
}

func TestHoldingFixedStatisticsRejectCoherentlyProjectedAndRehashedClaims(t *testing.T) {
	for _, field := range []string{"expectancy", "profit_factor", "win_rate", "drawdown"} {
		t.Run(field, func(t *testing.T) {
			f := newHoldingFixture(t)
			f.req.SummaryVersion = backtest.FixedSummaryVersion
			f.req.TestGates.Enabled = false
			costs, err := backtest.NewCostModel(2, 10, 2, 1, 1)
			if err != nil {
				t.Fatal(err)
			}
			f.req.Costs = costs
			// The final test has one win and one loss, with defined PF/drawdown.
			f.candles.candles[5].Close = decimal.NewFromInt(97)
			f.candles.candles[5].Low = decimal.NewFromInt(96)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err != nil {
				t.Fatal("untampered report failed", err)
			}
			w := r.Windows[1].Test
			if w.Summary.Wins != 1 || w.Summary.Losses != 1 || !w.Summary.ProfitFactorDefined {
				t.Fatal("mixed fixture not exercised")
			}
			if !w.Summary.TotalFees.IsPositive() {
				t.Fatal("cost-bearing statistics fixture has no fees")
			}
			switch field {
			case "expectancy":
				w.Summary.Expectancy = decimal.RequireFromString("0.7")
				w.Metrics.Expectancy = "0.7"
			case "profit_factor":
				w.Summary.ProfitFactor = decimal.NewFromInt(2)
				w.Metrics.ProfitFactor = "2"
			case "win_rate":
				w.Summary.WinRate = decimal.RequireFromString("0.6")
				w.Metrics.WinRatePct = 60
			case "drawdown":
				w.Summary.MaxDrawdown = decimal.RequireFromString("0.123")
				w.Metrics.MaxDrawdownPct = 12.3
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "fixed summary statistics mismatch") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("coherent forged statistics passed", proof, err)
			}
		})
	}
}

func TestHoldingFixedStatisticsVerificationIgnoresCurrentGlobalDivisionPrecision(t *testing.T) {
	f := newHoldingFixture(t)
	f.req.SummaryVersion = backtest.FixedSummaryVersion
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	d := reviewDiagnostic(t, r)
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	for _, precision := range []int{0, 3, 64} {
		decimal.DivisionPrecision = precision
		proof, err := app.VerifyHoldingReviewConsistency(context.Background(), d)
		if err != nil || proof.TestSummaries != 2 || decimal.DivisionPrecision != precision {
			t.Fatal(precision, proof, err)
		}
	}
}
