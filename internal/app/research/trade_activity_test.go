package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func TestHoldingActivityIncludesEmptySamplesAndIsRecomputedForCapturedRows(t *testing.T) {
	for _, empty := range []bool{false, true} {
		f := capturedHoldingFixture(t)
		if empty {
			f.regimes.statesByKey["BTCUSDT|1"] = nil
		}
		r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err != nil {
			t.Fatal(err)
		}
		proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
		wantSamples := 6
		if empty {
			wantSamples = 4
		}
		if err != nil || proof.ActivitySamples != wantSamples || r.PaperTradingAllowed || r.LiveTradingAllowed {
			t.Fatal(proof, err)
		}
		for _, w := range r.Windows {
			for _, c := range w.Training {
				a := c.Sample.Metrics.TradeActivity
				if a == nil || !a.Start.Equal(w.Window.TrainStart) || !a.End.Equal(w.Window.TrainEnd) {
					t.Fatal("train activity scope missing", a)
				}
			}
		}
	}
}

func TestHoldingActivityRejectsCoherentlyRehashedAggregateClaims(t *testing.T) {
	for _, field := range []string{"duration", "drawdown", "extrema"} {
		t.Run(field, func(t *testing.T) {
			f := capturedHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			a := r.Windows[0].Training[0].Sample.Metrics.TradeActivity
			switch field {
			case "duration":
				quarter := int64(30 * time.Second)
				a.ExposureNS, a.MinTradeDurationNS, a.MaxTradeDurationNS = 2*quarter, quarter, quarter
				a.ExposurePct = decimal.NewFromInt(50)
				mean := decimal.NewFromInt(quarter)
				a.AverageTradeDurationNS = &mean
			case "drawdown":
				a.MaxRealizedDrawdownDurationNS = int64(time.Minute)
			case "extrema":
				a = r.Windows[1].Training[0].Sample.Metrics.TradeActivity
				*a.BestTradeNetPnL, *a.WorstTradeNetPnL = decimal.RequireFromString("3.5"), decimal.RequireFromString("1.5")
			}
			if err := backtest.ValidateTradeActivity(*a); err != nil {
				t.Fatal("tamper was not internally consistent", err)
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "ledger trade activity claims mismatch") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("rehashed activity claim passed ledger reconstruction", proof, err)
			}
		})
	}
}

func TestHoldingActivityReconstructsLosingStreakRatherThanTrustingCounts(t *testing.T) {
	f := stableHoldingFixture(t)
	f.req.SummaryVersion, f.req.TrainLedgerVersion = backtest.FixedSummaryVersion, app.HoldingTrainLedgerVersion
	for i := range f.candles.candles {
		c := &f.candles.candles[i]
		c.Open, c.Close, c.High, c.Low = decimal.NewFromInt(100), decimal.NewFromInt(99), decimal.NewFromInt(101), decimal.NewFromInt(98)
		if i%3 == 1 {
			c.Close = c.Open
		}
	}
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	a := r.Windows[0].Training[0].Sample.Metrics.TradeActivity
	if a.MaxLosingStreak != 1 || a.Losses != 2 || a.Breakeven != 1 {
		t.Fatal("streak fixture changed", a)
	}
	a.MaxLosingStreak = 2
	if err := backtest.ValidateTradeActivity(*a); err != nil {
		t.Fatal(err)
	}
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err == nil || !strings.Contains(err.Error(), "ledger trade activity claims mismatch") {
		t.Fatal("outcome counts were mistaken for the losing sequence", err)
	}
}
