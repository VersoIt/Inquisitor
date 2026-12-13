package backtest_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func benchmarkBars(prices ...int64) []backtest.BenchmarkBar {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	bars := make([]backtest.BenchmarkBar, len(prices)-1)
	for i := range bars {
		bars[i] = backtest.BenchmarkBar{Start: at, End: at.Add(time.Minute), Open: decimal.NewFromInt(prices[i]), Close: decimal.NewFromInt(prices[i+1])}
		at = bars[i].End
	}
	return bars
}

func benchmarkTrade(t *testing.T, bars []backtest.BenchmarkBar, dir backtest.Direction, q decimal.Decimal, costs backtest.CostModel) backtest.RoundTrip {
	t.Helper()
	last := bars[len(bars)-1]
	trade, err := backtest.EvaluateRoundTripFixed(context.Background(), backtest.RoundTripInput{
		Direction: dir, EntryTime: bars[0].Start, ExitTime: last.End, EntryMidPrice: bars[0].Open, ExitMidPrice: last.Close, Quantity: q, Costs: costs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return trade
}

func TestBenchmarkClosesCaptureInterimRiskAndFlatPeriods(t *testing.T) {
	q := decimal.NewFromInt(1)
	costs := backtest.CostModel{SlippageConservativeFactor: q}
	bars := benchmarkBars(100, 120, 90, 110)
	long := func(b []backtest.BenchmarkBar) backtest.RoundTrip {
		return benchmarkTrade(t, b, backtest.DirectionLong, q, costs)
	}
	short := func(b []backtest.BenchmarkBar) backtest.RoundTrip {
		return benchmarkTrade(t, b, backtest.DirectionShort, q, costs)
	}
	for _, tc := range []struct {
		name                   string
		trades                 []backtest.RoundTrip
		net, dd, excess, ddGap string
	}{
		{"flat", nil, "0", "0", "-10", "-25"},
		{"held_long", []backtest.RoundTrip{long(bars)}, "10", "25", "0", "0"},
		{"held_short", []backtest.RoundTrip{short(bars)}, "-10", "20", "-20", "-5"},
		{"idle_middle", []backtest.RoundTrip{long(bars[:1]), long(bars[2:])}, "40", "0", "30", "-25"},
		{"adjacent", []backtest.RoundTrip{long(bars[:1]), short(bars[1:2]), long(bars[2:])}, "70", "0", "60", "-25"},
		{"delayed", []backtest.RoundTrip{long(bars[1:])}, "-10", "30", "-20", "5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := backtest.CompareBuyAndHold(context.Background(), decimal.NewFromInt(100), q, costs, bars, tc.trades)
			if err != nil {
				t.Fatal(err)
			}
			if got.Version != backtest.BenchmarkVersion || got.Bars != 3 || !got.Start.Equal(bars[0].Start) || !got.End.Equal(bars[2].End) || got.BuyAndHold.Trades != 1 || got.BuyAndHold.NetReturnPct.String() != "10" || got.BuyAndHold.MaxDrawdownPct.String() != "25" {
				t.Fatal("wrong passive path", got)
			}
			if got.Strategy.Trades != len(tc.trades) || got.Strategy.NetPnL.String() != tc.net || got.Strategy.NetReturnPct.String() != tc.net || got.Strategy.MaxDrawdownPct.String() != tc.dd || got.ExcessReturnPP.String() != tc.excess || got.DrawdownDifferencePP.String() != tc.ddGap {
				t.Fatal("wrong strategy comparison", got)
			}
		})
	}
}

func TestBenchmarkAttributesBothSidesButOnlyChargesActualExits(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	q := decimal.NewFromInt(2)
	costs, err := backtest.NewCostModel(0, 100, 100, 25, 2)
	if err != nil {
		t.Fatal(err)
	}
	bars := benchmarkBars(100, 100, 100, 100)
	trades := []backtest.RoundTrip{benchmarkTrade(t, bars[:2], backtest.DirectionShort, q, costs), benchmarkTrade(t, bars[2:], backtest.DirectionLong, q, costs)}
	for _, precision := range []int{0, 3, 64} {
		decimal.DivisionPrecision = precision
		got, err := backtest.CompareBuyAndHold(context.Background(), decimal.NewFromInt(300), q, costs, bars, trades)
		if err != nil {
			t.Fatal(err)
		}
		// Each round trip: two units at 100, 0.5% half-spread + 0.5% slip per side,
		// 1% fee on 198 + 202. The intermediate close is not an extra exit.
		for _, p := range []backtest.BenchmarkPath{got.Strategy, got.BuyAndHold} {
			n := decimal.NewFromInt(int64(p.Trades))
			if !p.MidPnL.IsZero() || !p.TotalFees.Equal(n.Mul(decimal.NewFromInt(4))) || !p.TotalSpread.Equal(n.Mul(q)) || !p.TotalSlippage.Equal(n.Mul(q)) || !p.NetPnL.Equal(n.Mul(decimal.NewFromInt(-8))) {
				t.Fatal("friction double-counted or lost", p)
			}
		}
		if got.Strategy.Trades != 2 || got.BuyAndHold.Trades != 1 || got.Strategy.MaxDrawdownPct.String() != "5.33333333333333333333333333333333" || got.BuyAndHold.NetReturnPct.String() != "-2.66666666666666666666666666666667" || decimal.DivisionPrecision != precision {
			t.Fatal(got)
		}
	}
}

func TestBenchmarkFailsWithoutPartialComparison(t *testing.T) {
	q := decimal.NewFromInt(1)
	costs := backtest.CostModel{SlippageConservativeFactor: q}
	for _, stage := range []string{"empty", "gap", "width", "negative", "unsafe", "mismatch", "mid", "overlap", "shortened", "late", "wrong_qty", "wrong_cost", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			bars := benchmarkBars(100, 120, 90, 110)
			trades := []backtest.RoundTrip{benchmarkTrade(t, bars, backtest.DirectionLong, q, costs)}
			qty, c := q, costs
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var check context.Context = ctx
			switch stage {
			case "empty":
				bars = nil
			case "gap":
				bars[1].Start = bars[1].Start.Add(time.Second)
			case "width":
				bars[2].End = bars[2].End.Add(time.Second)
			case "negative":
				bars[1].Close = decimal.NewFromInt(-1)
			case "unsafe":
				bars[1].Open = decimal.New(1, math.MaxInt32)
			case "mismatch":
				bars[2].Close = decimal.NewFromInt(111)
			case "mid":
				trades[0].Entry.MidPrice = decimal.NewFromInt(99)
			case "overlap":
				trades = append(trades, benchmarkTrade(t, bars[1:], backtest.DirectionShort, q, costs))
			case "shortened":
				trades[0].Exit.Time = bars[2].End.Add(-time.Second)
			case "late":
				trades[0].Entry.Time = bars[0].Start.Add(time.Second)
			case "wrong_qty":
				qty = decimal.NewFromInt(2)
			case "wrong_cost":
				c.TakerFeeBPS = q
			case "cancel":
				check = &cancelSummaryContext{Context: ctx, cancel: cancel, cancelAt: 5}
			}
			got, err := backtest.CompareBuyAndHold(check, decimal.NewFromInt(100), qty, c, bars, trades)
			if err == nil || !reflect.DeepEqual(got, backtest.BenchmarkComparison{}) || stage == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(stage, got, err)
			}
		})
	}
}
