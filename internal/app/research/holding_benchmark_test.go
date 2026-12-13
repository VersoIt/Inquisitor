package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func TestHoldingBenchmarkIsTestOnlyAndDoesNotChangeSelectionOrSourceReads(t *testing.T) {
	for _, tc := range []struct {
		name            string
		states, windows int
	}{
		{"normal", 6, 2}, {"no_test_trades", 2, 1}, {"skipped", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := archivedHoldingFixture(t)
			f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][:tc.states]
			legacy, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			reads, features := len(f.candles.queries), f.features.calls
			f.req.BenchmarkVersion = backtest.BenchmarkVersion
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			if r.SettingsSHA256 == legacy.SettingsSHA256 || !reflect.DeepEqual(r.Validation, legacy.Validation) || !reflect.DeepEqual(r.ParameterStability, legacy.ParameterStability) || len(f.candles.queries) != 2*reads || f.features.calls != 2*features || r.PaperTradingAllowed || r.LiveTradingAllowed || f.recorder.result.RunID != "" {
				t.Fatal("benchmark affected selection, reads, review or permissions")
			}
			for i, w := range r.Windows {
				b := w.TestBenchmark
				w.TestBenchmark = nil
				if !reflect.DeepEqual(w, legacy.Windows[i]) {
					t.Fatal("benchmark changed underlying evaluation", i)
				}
				if w.Test == nil {
					if b != nil {
						t.Fatal("skipped test has invented benchmark")
					}
					continue
				}
				if b == nil || b.Bars != 2 || !b.Start.Equal(w.Window.TestStart) || !b.End.Equal(w.Window.TestEnd) || b.BuyAndHold.Trades != 1 || !b.Strategy.NetPnL.Equal(w.Test.Summary.NetPnL) || !b.BuyAndHold.MidPnL.Equal(decimal.NewFromInt(int64(3+2*i))) {
					t.Fatal("benchmark period mismatch", b)
				}
				if tc.states == 2 && (b.Strategy.Trades != 0 || !b.Strategy.NetReturnPct.IsZero()) {
					t.Fatal("missing coverage invented trades", b)
				}
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err != nil || proof.BenchmarkVersion != backtest.BenchmarkVersion || proof.BenchmarkWindows != tc.windows {
				t.Fatal(proof, err)
			}
			old, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, legacy))
			if err != nil || old.BenchmarkVersion != "" || old.BenchmarkWindows != 0 {
				t.Fatal("legacy claims invented", old, err)
			}
		})
	}
}

func TestHoldingBenchmarkRejectsContradictoryRehashedEvidence(t *testing.T) {
	for _, stage := range []string{"missing", "drawdown", "mid_costs", "wrong_window", "extra_legacy", "skipped", "interim_close"} {
		t.Run(stage, func(t *testing.T) {
			f := archivedHoldingFixture(t)
			if stage != "extra_legacy" {
				f.req.BenchmarkVersion = backtest.BenchmarkVersion
			}
			if stage == "skipped" {
				f.regimes.statesByKey["BTCUSDT|1"] = nil
			}
			if stage == "interim_close" {
				f.regimes.statesByKey["BTCUSDT|1"] = f.regimes.statesByKey["BTCUSDT|1"][:4]
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			w := &r.Windows[0]
			switch stage {
			case "missing":
				w.TestBenchmark = nil
			case "drawdown":
				w.TestBenchmark.Strategy.MaxDrawdownPct = decimal.NewFromInt(2)
				w.TestBenchmark.DrawdownDifferencePP = w.TestBenchmark.Strategy.MaxDrawdownPct.Sub(w.TestBenchmark.BuyAndHold.MaxDrawdownPct)
			case "mid_costs":
				p := &w.TestBenchmark.Strategy
				p.TotalSlippage, p.TotalSpread = p.TotalSpread, p.TotalSlippage
			case "wrong_window":
				w.TestBenchmark = r.Windows[1].TestBenchmark
			case "extra_legacy", "skipped":
				w.TestBenchmark = &backtest.BenchmarkComparison{}
			case "interim_close":
				// No test trades in the last window. This close changes neither
				// trade references nor final buy-and-hold PnL, only the equity path.
				c := &r.CandleArchive.Candles[4]
				c.Close, c.Low = decimal.NewFromInt(80), decimal.NewFromInt(79)
				archive, err := research.NewHoldingCandleArchive(context.Background(), r.SourceRun, r.CandleArchive.Candles)
				if err != nil {
					t.Fatal(err)
				}
				r.CandleArchive = &archive
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "benchmark mismatch") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("invalid benchmark accepted or failed for wrong reason", proof, err)
			}
		})
	}
}

func TestHoldingBenchmarkRequiresFrozenExecutionCandlesBeforeReads(t *testing.T) {
	for _, stage := range []string{"missing_archive", "unsupported"} {
		t.Run(stage, func(t *testing.T) {
			f := archivedHoldingFixture(t)
			f.req.BenchmarkVersion = backtest.BenchmarkVersion
			if stage == "missing_archive" {
				f.req.CandleArchiveVersion = ""
			} else {
				f.req.BenchmarkVersion = "future"
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err == nil || !reflect.DeepEqual(r, app.HoldingWalkForwardResult{}) || len(f.candles.queries) != 0 {
				t.Fatal("invalid contract reached market data", err)
			}
		})
	}
}
