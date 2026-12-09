package backtest_test

import (
	"context"
	"errors"
	"math/big"
	"reflect"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func summaryOutcomes(values ...string) []backtest.RoundTrip {
	var trades []backtest.RoundTrip
	for _, value := range values {
		net := decimal.RequireFromString(value)
		trades = append(trades, backtest.RoundTrip{Direction: backtest.DirectionLong,
			Entry:    backtest.Fill{ExecutedPrice: decimal.NewFromInt(10000), Quantity: decimal.NewFromInt(1)},
			Exit:     backtest.Fill{ExecutedPrice: decimal.NewFromInt(10000).Add(net), Quantity: decimal.NewFromInt(1)},
			GrossPnL: net, NetPnL: net})
	}
	return trades
}

func TestFixedSummaryGoldenStatisticsDoNotDependOnGlobalPrecision(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	for _, tc := range []struct {
		name, equity                               string
		outcomes                                   []string
		wins, losses, breakeven                    int
		net, profit, loss, expectancy, win, pf, dd string
		pfDefined                                  bool
	}{
		{"empty", "7", nil, 0, 0, 0, "0", "0", "0", "0", "0", "0", "0", false},
		{"mixed", "3", []string{"2", "-1", "0"}, 1, 1, 1, "1", "2", "1", "0.33333333333333333333333333333333", "0.33333333333333333333333333333333", "2", "0.2", true},
		{"recovery", "3", []string{"-1", "2", "-1"}, 1, 2, 0, "0", "2", "2", "0", "0.33333333333333333333333333333333", "1", "0.33333333333333333333333333333333", true},
		{"negative_equity", "1", []string{"-2"}, 0, 1, 0, "-2", "0", "2", "-2", "0", "0", "2", true},
		{"no_loss", "10", []string{"1", "1"}, 2, 0, 0, "2", "2", "0", "1", "1", "0", "0", false},
		{"positive_half", "3", []string{"0.000000000000000000000000000000005"}, 1, 0, 0, "0.000000000000000000000000000000005", "0.000000000000000000000000000000005", "0", "0.00000000000000000000000000000001", "1", "0", "0", false},
		{"negative_half", "3", []string{"-0.000000000000000000000000000000005"}, 0, 1, 0, "-0.000000000000000000000000000000005", "0", "0.000000000000000000000000000000005", "-0.00000000000000000000000000000001", "0", "0", "0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, precision := range []int{0, 3, 16, 64} {
				decimal.DivisionPrecision = precision
				equity := decimal.RequireFromString(tc.equity)
				got, err := backtest.SummarizeRoundTripsFixed(context.Background(), equity, summaryOutcomes(tc.outcomes...))
				if err != nil || got.Trades != len(tc.outcomes) || got.Wins != tc.wins || got.Losses != tc.losses || got.Breakeven != tc.breakeven || got.ProfitFactorDefined != tc.pfDefined {
					t.Fatal(precision, got, err)
				}
				for _, value := range []struct {
					label string
					got   decimal.Decimal
					want  string
				}{
					{"net", got.NetPnL, tc.net}, {"profit", got.GrossProfit, tc.profit}, {"loss", got.GrossLoss, tc.loss},
					{"expectancy", got.Expectancy, tc.expectancy}, {"win", got.WinRate, tc.win}, {"pf", got.ProfitFactor, tc.pf}, {"dd", got.MaxDrawdown, tc.dd}, {"fees", got.TotalFees, "0"},
				} {
					if !value.got.Equal(decimal.RequireFromString(value.want)) {
						t.Fatalf("precision=%d %s: got %s want %s", precision, value.label, value.got, value.want)
					}
				}
				if !got.InitialEquity.Equal(equity) || !got.FinalEquity.Equal(equity.Add(got.NetPnL)) || decimal.DivisionPrecision != precision {
					t.Fatal("equity mismatch or global precision modified")
				}
			}
		})
	}
	// Legacy callers retain the historical behavior rather than being silently upgraded.
	decimal.DivisionPrecision = 3
	legacy, err := backtest.SummarizeRoundTrips(decimal.NewFromInt(3), summaryOutcomes("2", "-1", "0"))
	if err != nil || legacy.Expectancy.String() != "0.333" || legacy.WinRate.String() != "0.333" {
		t.Fatal("legacy precision changed", legacy, err)
	}
}

type cancelSummaryContext struct {
	context.Context
	cancel          context.CancelFunc
	calls, cancelAt int
}

func (c *cancelSummaryContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func TestFixedSummaryRejectsUnsafeInputAndReturnsNoPartialResult(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*decimal.Decimal, *[]backtest.RoundTrip)
	}{
		{"zero_equity", func(e *decimal.Decimal, _ *[]backtest.RoundTrip) { *e = decimal.Zero }},
		{"negative_equity", func(e *decimal.Decimal, _ *[]backtest.RoundTrip) { *e = decimal.NewFromInt(-1) }},
		{"equity_scale", func(e *decimal.Decimal, _ *[]backtest.RoundTrip) { *e = decimal.New(1, 1000000000) }},
		{"trade_scale", func(_ *decimal.Decimal, ts *[]backtest.RoundTrip) { (*ts)[0].GrossPnL = decimal.New(1, -1000000000) }},
		{"trade_coefficient", func(_ *decimal.Decimal, ts *[]backtest.RoundTrip) {
			(*ts)[0].NetPnL = decimal.NewFromBigInt(new(big.Int).Lsh(big.NewInt(1), 2048), 0)
		}},
		{"invalid_money", func(_ *decimal.Decimal, ts *[]backtest.RoundTrip) { (*ts)[0].NetPnL = decimal.NewFromInt(999) }},
		{"invalid_quantity", func(_ *decimal.Decimal, ts *[]backtest.RoundTrip) { (*ts)[0].Exit.Quantity = decimal.Zero }},
		{"too_many", func(_ *decimal.Decimal, ts *[]backtest.RoundTrip) {
			*ts = make([]backtest.RoundTrip, backtest.MaxTemporalPartitionTrades+1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equity, trades := decimal.NewFromInt(100), summaryOutcomes("2", "-1", "0")
			tc.change(&equity, &trades)
			got, err := backtest.SummarizeRoundTripsFixed(context.Background(), equity, trades)
			if err == nil || !reflect.DeepEqual(got, backtest.Summary{}) {
				t.Fatal("unsafe input produced a summary", got, err)
			}
		})
	}
	for _, cancelAt := range []int{1, 3, 7, 9} {
		base, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx := &cancelSummaryContext{Context: base, cancel: cancel, cancelAt: cancelAt}
		got, err := backtest.SummarizeRoundTripsFixed(ctx, decimal.NewFromInt(100), summaryOutcomes("2", "-1", "0"))
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, backtest.Summary{}) {
			t.Fatal("cancellation returned a partial summary", got, err)
		}
	}
}

func TestFixedSummaryAcceptsNumericBoundaries(t *testing.T) {
	for _, equity := range []decimal.Decimal{decimal.New(1, -128), decimal.New(1, 128), decimal.NewFromBigInt(new(big.Int).Lsh(big.NewInt(1), 2047), 0)} {
		got, err := backtest.SummarizeRoundTripsFixed(context.Background(), equity, summaryOutcomes("0"))
		if err != nil || got.Trades != 1 || got.Breakeven != 1 || !got.InitialEquity.Equal(equity) || !got.FinalEquity.Equal(equity) || !got.MaxDrawdown.IsZero() {
			t.Fatal("valid numeric boundary rejected", got, err)
		}
	}
}
