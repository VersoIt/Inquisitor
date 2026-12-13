package edge_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/shopspring/decimal"
)

var now = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
var policy = edge.Policy{Days: 30, MinTrades: 2, MinProfitFactor: decimal.NewFromInt(1), MaxDrawdownPct: decimal.NewFromInt(10)}
var baseline = edge.Baseline{Trades: 100, ProfitFactor: decimal.New(15, -1), WinRatePct: decimal.NewFromInt(60), ExpectancyQuote: decimal.NewFromInt(2), MaxDrawdownPct: decimal.NewFromInt(8)}

func TestRollingPerformanceBoundariesAndDeltas(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	for _, precision := range []int{0, 3, 64} {
		decimal.DivisionPrecision = precision
		p := policy
		p.Days = 14
		var cs []edge.Close
		for _, c := range []struct {
			days int
			pnl  int64
		}{{91, 50}, {90, 10}, {30, 40}, {7, -20}, {1, 10}, {0, -10}} {
			cs = append(cs, edge.Close{At: now.AddDate(0, 0, -c.days), NetPnL: decimal.NewFromInt(c.pnl)})
		}
		windows, err := edge.Evaluate(context.Background(), p, &baseline, decimal.NewFromInt(100), now.AddDate(0, 0, -100), now, cs)
		if err != nil || len(windows) != 4 {
			t.Fatal(windows, err)
		}
		for i, tc := range []struct {
			days, count int
			net, status string
		}{{7, 3, "-20", "WARNING"}, {30, 4, "20", "NO_ALERT"}, {90, 5, "30", "NO_ALERT"}, {14, 3, "-20", "WARNING"}} {
			w := windows[i]
			if w.Days != tc.days || w.Trades != tc.count || w.NetPnL.String() != tc.net || w.Status != tc.status || w.LosingStreak != 1 || w.MaxDrawdownPct.String() != "10" || w.DrawdownDeltaPP.String() != "2" {
				t.Fatal("wrong UTC window", w)
			}
		}
		w := windows[1]
		if w.ExpectancyDeltaQuote.String() != "3" || w.WinRateDeltaPP.String() != "-10" || w.ProfitFactorDelta.String() != "0.16666666666666666666666666666667" {
			t.Fatal("wrong baseline delta", w)
		}
	}
}

func TestRollingAlertsDoNotInventHealthyResults(t *testing.T) {
	for _, tc := range []struct {
		name           string
		returns        []string
		status, reason string
	}{
		{"no_trades", nil, "INSUFFICIENT_DATA", "sample_too_small"},
		{"no_losses", []string{"2", "4"}, "INSUFFICIENT_DATA", "profit_factor_undefined"},
		{"empty_baseline", []string{"1", "-1"}, "INSUFFICIENT_DATA", "baseline_insufficient"},
		{"short_history", []string{"1", "-1"}, "INSUFFICIENT_DATA", "partial_window"},
		{"threshold_equality", []string{"-10", "10"}, "NO_ALERT", ""},
		{"precise_floor", []string{"0.99999999999999999999999999999999999", "-1"}, "WARNING", "profit_factor_below_floor"},
		{"precise_loss", []string{"-10.00000000000000000000000000000000001", "11"}, "WARNING", "drawdown_above_limit"},
		{"small_but_adverse", []string{"-1"}, "WARNING", "profit_factor_below_floor"},
		{"breakeven", []string{"-1", "0"}, "WARNING", "profit_factor_below_floor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cs []edge.Close
			for _, n := range tc.returns {
				cs = append(cs, edge.Close{At: now, NetPnL: decimal.RequireFromString(n)})
			}
			b := &baseline
			if tc.name == "empty_baseline" {
				b = nil
			}
			start := now.AddDate(0, 0, -90)
			if tc.name == "short_history" {
				start = now
			}
			out, err := edge.Evaluate(context.Background(), policy, b, decimal.NewFromInt(100), start, now, cs)
			if err != nil || len(out) != 3 {
				t.Fatal(out, err)
			}
			w := out[1]
			if w.Status != tc.status || tc.reason != "" && !slices.Contains(w.Reasons, tc.reason) {
				t.Fatal(w)
			}
			if len(cs) == 0 && (w.ExpectancyQuote != nil || w.WinRatePct != nil || w.ProfitFactor != nil) || b == nil && w.WinRateDeltaPP != nil || tc.name == "breakeven" && w.LosingStreak != 0 {
				t.Fatal(w)
			}
		})
	}
}

func TestRollingRejectsInvalidLedgerAndPolicy(t *testing.T) {
	for _, stage := range []string{"future", "unordered", "before_start", "unsafe", "overdrawn", "policy", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			p := policy
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cs := []edge.Close{{At: now}, {At: now}}
			switch stage {
			case "future":
				cs[1].At = now.Add(time.Nanosecond)
			case "unordered":
				cs[1].At = now.Add(-time.Nanosecond)
			case "before_start":
				cs[0].At = now.AddDate(-1, 0, 0)
			case "unsafe":
				cs[0].NetPnL = decimal.New(1, math.MaxInt32)
			case "overdrawn":
				cs[0].NetPnL = decimal.NewFromInt(-101)
			case "policy":
				p.Days = 0
			case "cancel":
				cancel()
			}
			got, err := edge.Evaluate(ctx, p, &baseline, decimal.NewFromInt(100), now.AddDate(0, 0, -90), now, cs)
			if err == nil || got != nil || stage == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("partial result or wrong error", err)
			}
		})
	}
}
