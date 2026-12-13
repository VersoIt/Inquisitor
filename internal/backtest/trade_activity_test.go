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

func activityTape(values ...string) (time.Time, time.Time, []backtest.RoundTrip) {
	at := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var trades []backtest.RoundTrip
	for i, raw := range values {
		net, fee := decimal.RequireFromString(raw), decimal.RequireFromString("0.1")
		gross := net.Add(fee)
		entry := at.Add(time.Duration(i * 2))
		trades = append(trades, backtest.RoundTrip{Direction: backtest.DirectionLong,
			Entry:    backtest.Fill{Time: entry, ExecutedPrice: decimal.NewFromInt(1000), Quantity: decimal.NewFromInt(1), Fee: fee},
			Exit:     backtest.Fill{Time: entry.Add(time.Nanosecond), ExecutedPrice: decimal.NewFromInt(1000).Add(gross), Quantity: decimal.NewFromInt(1)},
			GrossPnL: gross, Fees: fee, NetPnL: net})
	}
	return at, at.Add(12 * time.Nanosecond), trades
}

func TestTradeActivityGoldenTimelinesAndMoney(t *testing.T) {
	for _, tc := range []struct {
		name                                        string
		outcomes                                    []string
		wins, losses, breakeven, streak             int
		avgWin, avgLoss, best, worst, net, exposure string
		dd                                          int64
		unrecovered                                 bool
	}{
		{"empty", nil, 0, 0, 0, 0, "", "", "", "", "0", "0", 0, false},
		{"mixed_unrecovered", []string{"10", "-6", "-4", "0", "2"}, 2, 2, 1, 2, "6", "5", "10", "-6", "2", "41.66666666666666666666666666666667", 11, true},
		{"recovery_and_flat", []string{"-3", "1", "2", "0"}, 2, 1, 1, 1, "1.5", "3", "2", "-3", "0", "33.33333333333333333333333333333333", 5, false},
		{"breakeven_breaks_streak", []string{"-1", "0", "-1"}, 0, 2, 1, 1, "", "1", "0", "-1", "-2", "25", 12, true},
		{"negative_equity", []string{"-60", "-60"}, 0, 2, 0, 2, "", "60", "-60", "-60", "-120", "16.66666666666666666666666666666667", 12, true},
		{"all_wins", []string{"2", "4"}, 2, 0, 0, 0, "3", "", "4", "2", "6", "16.66666666666666666666666666666667", 0, false},
		{"zero_after_fees", []string{"0"}, 0, 0, 1, 0, "", "", "0", "0", "0", "8.33333333333333333333333333333333", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end, trades := activityTape(tc.outcomes...)
			got, err := backtest.AnalyzeTradeActivity(context.Background(), decimal.NewFromInt(100), start, end, trades)
			if err != nil {
				t.Fatal(err)
			}
			if got.Version != backtest.TradeActivityVersion || got.Trades != len(trades) || got.Wins != tc.wins || got.Losses != tc.losses || got.Breakeven != tc.breakeven || got.MaxLosingStreak != tc.streak || got.ExposureNS != int64(len(trades)) || got.MaxRealizedDrawdownDurationNS != tc.dd || got.UnrecoveredDrawdown != tc.unrecovered {
				t.Fatal("timeline mismatch", got)
			}
			for _, v := range []struct {
				got  *decimal.Decimal
				want string
			}{{got.AverageWinQuote, tc.avgWin}, {got.AverageLossQuote, tc.avgLoss}, {got.BestTradeNetPnL, tc.best}, {got.WorstTradeNetPnL, tc.worst}} {
				if v.want == "" {
					if v.got != nil {
						t.Fatal("undefined statistic invented", v.got)
					}
				} else if v.got == nil || !v.got.Equal(decimal.RequireFromString(v.want)) {
					t.Fatal("outcome statistic mismatch", v.got, v.want)
				}
			}
			if !got.NetPnL.Equal(decimal.RequireFromString(tc.net)) || !got.NetReturnPct.Equal(got.NetPnL) || !got.ExposurePct.Equal(decimal.RequireFromString(tc.exposure)) || !got.TotalFees.Equal(decimal.RequireFromString("0.1").Mul(decimal.NewFromInt(int64(len(trades))))) || !got.GrossVsNetDifference.Equal(got.TotalFees) || !got.GrossPnL.Equal(got.NetPnL.Add(got.TotalFees)) {
				t.Fatal("money/exposure mismatch", got)
			}
			if len(trades) > 0 && (got.MinTradeDurationNS != 1 || got.MaxTradeDurationNS != 1 || got.AverageTradeDurationNS.String() != "1") {
				t.Fatal("nanosecond duration lost", got)
			}
			if len(trades) == 0 && got.AverageTradeDurationNS != nil {
				t.Fatal("empty sample invented average duration")
			}
		})
	}
}

func TestTradeActivityDurationMeansRoundingAndGlobalPrecision(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	for _, precision := range []int{0, 3, 64} {
		decimal.DivisionPrecision = precision
		start, end, trades := activityTape("0.000000000000000000000000000000005", "1", "-1")
		trades[0].Exit.Time = start.Add(2 * time.Nanosecond)
		got, err := backtest.AnalyzeTradeActivity(context.Background(), decimal.NewFromInt(100), start, end, trades)
		if err != nil || got.ExposureNS != 4 || got.MinTradeDurationNS != 1 || got.MaxTradeDurationNS != 2 || got.AverageTradeDurationNS.String() != "1.33333333333333333333333333333333" || decimal.DivisionPrecision != precision {
			t.Fatal(precision, got, err)
		}
		_, _, tiny := activityTape("0.000000000000000000000000000000005")
		if _, err := backtest.AnalyzeTradeActivity(context.Background(), decimal.NewFromInt(100), start, end, tiny); err != nil {
			t.Fatal("rounded average was compared with exact extremum", err)
		}
	}
}

func TestTradeActivityRejectsInvalidTapeAndReturnsNoPartialValue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*decimal.Decimal, *time.Time, *time.Time, *[]backtest.RoundTrip)
	}{
		{"zero_equity", func(e *decimal.Decimal, _, _ *time.Time, _ *[]backtest.RoundTrip) { *e = decimal.Zero }},
		{"equity_scale", func(e *decimal.Decimal, _, _ *time.Time, _ *[]backtest.RoundTrip) { *e = decimal.New(1, math.MaxInt32) }},
		{"bad_period", func(_ *decimal.Decimal, start, end *time.Time, _ *[]backtest.RoundTrip) { *end = *start }},
		{"outside_period", func(_ *decimal.Decimal, start, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[0].Entry.Time = start.Add(-time.Nanosecond)
		}},
		{"zero_duration", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[0].Exit.Time = (*ts)[0].Entry.Time
		}},
		{"reordered", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[0], (*ts)[1] = (*ts)[1], (*ts)[0]
		}},
		{"overlap", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[1].Entry.Time = (*ts)[0].Entry.Time
		}},
		{"outcome", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[0].NetPnL = decimal.NewFromInt(99)
		}},
		{"fee_sum", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) { (*ts)[0].Entry.Fee = decimal.Zero }},
		{"numeric_scale", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			(*ts)[0].GrossPnL = decimal.New(1, math.MinInt32)
		}},
		{"too_many", func(_ *decimal.Decimal, _, _ *time.Time, ts *[]backtest.RoundTrip) {
			*ts = make([]backtest.RoundTrip, backtest.MaxTemporalPartitionTrades+1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equity := decimal.NewFromInt(100)
			start, end, trades := activityTape("2", "-1")
			tc.change(&equity, &start, &end, &trades)
			got, err := backtest.AnalyzeTradeActivity(context.Background(), equity, start, end, trades)
			if err == nil || !reflect.DeepEqual(got, backtest.TradeActivity{}) {
				t.Fatal("unsafe activity leaked", got, err)
			}
		})
	}
	for _, cancelAt := range []int{1, 3, 4} {
		base, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		start, end, trades := activityTape("2", "-1")
		got, err := backtest.AnalyzeTradeActivity(&cancelSummaryContext{Context: base, cancel: cancel, cancelAt: cancelAt}, decimal.NewFromInt(100), start, end, trades)
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, backtest.TradeActivity{}) {
			t.Fatal("canceled activity leaked", got, err)
		}
	}
}

func TestTradeActivityValidationAndCloneProtectPersistedEvidence(t *testing.T) {
	start, end, trades := activityTape("10", "-6", "-4", "0", "2")
	valid, err := backtest.AnalyzeTradeActivity(context.Background(), decimal.NewFromInt(100), start, end, trades)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*backtest.TradeActivity){
		func(a *backtest.TradeActivity) { a.Version = "future-v99" },
		func(a *backtest.TradeActivity) { a.ExposureNS = 13 },
		func(a *backtest.TradeActivity) { a.MaxTradeDurationNS = 9 },
		func(a *backtest.TradeActivity) { a.AverageWinQuote = nil },
		func(a *backtest.TradeActivity) { a.NetReturnPct = decimal.NewFromInt(999) },
		func(a *backtest.TradeActivity) { *a.BestTradeNetPnL = decimal.NewFromInt(5) },
		func(a *backtest.TradeActivity) { *a.WorstTradeNetPnL = decimal.NewFromInt(-2) },
		func(a *backtest.TradeActivity) { a.MaxLosingStreak = 3 },
		func(a *backtest.TradeActivity) { a.MaxRealizedDrawdownDurationNS = 13 },
		func(a *backtest.TradeActivity) { a.GrossPnL = decimal.NewFromInt(999) },
	} {
		copy := backtest.CloneTradeActivity(&valid)
		change(copy)
		if err := backtest.ValidateTradeActivity(*copy); err == nil {
			t.Fatal("invalid aggregate accepted", copy)
		}
		if err := backtest.ValidateTradeActivity(valid); err != nil {
			t.Fatal("cloned pointers alias original", err)
		}
	}
}
