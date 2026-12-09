package backtest_test

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func fixedExecutionInput() backtest.RoundTripInput {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.FixedZone("test", 3*3600))
	return backtest.RoundTripInput{Direction: backtest.DirectionLong, EntryTime: at, ExitTime: at.Add(time.Minute), EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.NewFromInt(110), Quantity: decimal.NewFromInt(1), Costs: backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(10), SlippageBPS: decimal.NewFromInt(5), SlippageConservativeFactor: decimal.NewFromInt(1)}}
}

func TestFixedExecutionGoldenModelsAreIndependentOfGlobalPrecision(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	for _, tc := range []struct {
		name                          string
		change                        func(*backtest.RoundTripInput)
		entry, exit, gross, fees, net string
	}{
		{"long_taker", func(*backtest.RoundTripInput) {}, "100.1", "109.89", "9.79", "0.104995", "9.685005"},
		{"short_taker", func(in *backtest.RoundTripInput) {
			in.Direction = backtest.DirectionShort
			in.ExitMidPrice = decimal.NewFromInt(90)
			in.Quantity = decimal.NewFromInt(2)
		}, "99.9", "90.09", "19.62", "0.18999", "19.43001"},
		{"mixed_fees", func(in *backtest.RoundTripInput) {
			in.EntryLiquidity = backtest.LiquidityMaker
			in.ExitMidPrice = decimal.NewFromInt(100)
		}, "100.1", "99.9", "-0.2", "0.06997", "-0.26997"},
		{"all_maker", func(in *backtest.RoundTripInput) {
			in.EntryLiquidity, in.ExitLiquidity = backtest.LiquidityMaker, backtest.LiquidityMaker
		}, "100.1", "109.89", "9.79", "0.041998", "9.748002"},
		{"fractional_costs", func(in *backtest.RoundTripInput) {
			in.Costs.TakerFeeBPS = decimal.RequireFromString("0.01")
			in.Costs.SpreadBPS = decimal.NewFromInt(1)
			in.Costs.SlippageBPS = decimal.RequireFromString("0.25")
			in.Costs.SlippageConservativeFactor = decimal.RequireFromString("1.5")
			in.Quantity = decimal.RequireFromString("0.2")
		}, "100.00875", "109.990375", "1.996325", "0.000041999825", "1.996283000175"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var baseline string
			for _, precision := range []int{0, 3, 16, 64} {
				decimal.DivisionPrecision = precision
				in := fixedExecutionInput()
				tc.change(&in)
				got, err := backtest.EvaluateRoundTripFixed(context.Background(), in)
				if err != nil {
					t.Fatal(precision, err)
				}
				for _, v := range []struct {
					got  decimal.Decimal
					want string
				}{{got.Entry.ExecutedPrice, tc.entry}, {got.Exit.ExecutedPrice, tc.exit}, {got.GrossPnL, tc.gross}, {got.Fees, tc.fees}, {got.NetPnL, tc.net}} {
					if !v.got.Equal(decimal.RequireFromString(v.want)) {
						t.Fatal("golden outcome mismatch", v.got, v.want)
					}
				}
				assertFixedFillRationals(t, got.Entry, in.EntryLiquidity, in.Costs)
				assertFixedFillRationals(t, got.Exit, in.ExitLiquidity, in.Costs)
				net, _ := new(big.Rat).SetString(tc.net)
				notional, _ := new(big.Rat).SetString(got.Entry.Notional.String())
				wantReturn := new(big.Rat).Quo(net, notional).FloatString(32)
				if !got.Return.Equal(decimal.RequireFromString(wantReturn)) {
					t.Fatal("return rounding mismatch", got.Return, wantReturn)
				}
				if got.Entry.Time.Location() != time.UTC || got.Exit.Time.Location() != time.UTC || !got.Entry.Time.Equal(in.EntryTime) || !got.Exit.Time.Equal(in.ExitTime) {
					t.Fatal("fill timestamps changed")
				}
				encoded, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				if baseline != "" && baseline != string(encoded) {
					t.Fatal("global precision changed modeled execution")
				}
				baseline = string(encoded)
				if decimal.DivisionPrecision != precision {
					t.Fatal("model modified global precision")
				}
			}
		})
	}
}

func assertFixedFillRationals(t *testing.T, f backtest.Fill, liquidity backtest.LiquidityRole, c backtest.CostModel) {
	t.Helper()
	rat := func(d decimal.Decimal) *big.Rat {
		r, ok := new(big.Rat).SetString(d.String())
		if !ok {
			t.Fatal("bad rational", d)
		}
		return r
	}
	feeBPS := c.TakerFeeBPS
	if liquidity == backtest.LiquidityMaker {
		feeBPS = c.MakerFeeBPS
	}
	spread := new(big.Rat).Quo(rat(c.SpreadBPS), big.NewRat(2, 1))
	slip := new(big.Rat).Mul(rat(c.SlippageBPS), rat(c.SlippageConservativeFactor))
	notional := new(big.Rat).Mul(rat(f.ExecutedPrice), rat(f.Quantity))
	fee := new(big.Rat).Quo(new(big.Rat).Mul(notional, rat(feeBPS)), big.NewRat(10000, 1))
	for _, v := range []struct {
		got  decimal.Decimal
		want *big.Rat
	}{{f.FeeBPS, rat(feeBPS)}, {f.SpreadBPS, spread}, {f.SlippageBPS, slip}, {f.Notional, notional}, {f.Fee, fee}} {
		if rat(v.got).Cmp(v.want) != 0 {
			t.Fatal("exact fill mismatch", v.got, v.want)
		}
	}
}

func TestFixedExecutionRejectsUnsafeInputWithNoPartialTrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*backtest.RoundTripInput)
	}{
		{"direction", func(in *backtest.RoundTripInput) { in.Direction = "UNKNOWN" }},
		{"liquidity", func(in *backtest.RoundTripInput) { in.ExitLiquidity = "UNKNOWN" }},
		{"zero_time", func(in *backtest.RoundTripInput) { in.EntryTime = time.Time{} }},
		{"equal_time", func(in *backtest.RoundTripInput) { in.ExitTime = in.EntryTime }},
		{"zero_mid", func(in *backtest.RoundTripInput) { in.EntryMidPrice = decimal.Zero }},
		{"negative_quantity", func(in *backtest.RoundTripInput) { in.Quantity = decimal.NewFromInt(-1) }},
		{"zero_quantity", func(in *backtest.RoundTripInput) { in.Quantity = decimal.Zero }},
		{"negative_fee", func(in *backtest.RoundTripInput) { in.Costs.MakerFeeBPS = decimal.NewFromInt(-1) }},
		{"negative_taker_fee", func(in *backtest.RoundTripInput) { in.Costs.TakerFeeBPS = decimal.NewFromInt(-1) }},
		{"negative_spread", func(in *backtest.RoundTripInput) { in.Costs.SpreadBPS = decimal.NewFromInt(-1) }},
		{"negative_slippage", func(in *backtest.RoundTripInput) { in.Costs.SlippageBPS = decimal.NewFromInt(-1) }},
		{"zero_factor", func(in *backtest.RoundTripInput) { in.Costs.SlippageConservativeFactor = decimal.Zero }},
		{"negative_factor", func(in *backtest.RoundTripInput) { in.Costs.SlippageConservativeFactor = decimal.NewFromInt(-1) }},
		{"impact_limit", func(in *backtest.RoundTripInput) { in.Costs.SpreadBPS = decimal.NewFromInt(19990) }},
		{"price_scale", func(in *backtest.RoundTripInput) { in.EntryMidPrice = decimal.New(1, 1000000000) }},
		{"cost_scale", func(in *backtest.RoundTripInput) { in.Costs.TakerFeeBPS = decimal.New(1, -1000000000) }},
		{"component_scale", func(in *backtest.RoundTripInput) { in.Costs.SpreadBPS = decimal.New(1, -128) }},
		{"coefficient", func(in *backtest.RoundTripInput) {
			in.Quantity = decimal.NewFromBigInt(new(big.Int).Lsh(big.NewInt(1), 2048), 0)
		}},
		{"output_scale", func(in *backtest.RoundTripInput) { in.Quantity = decimal.New(1, -128) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := fixedExecutionInput()
			tc.change(&in)
			got, err := backtest.EvaluateRoundTripFixed(context.Background(), in)
			if err == nil || !reflect.DeepEqual(got, backtest.RoundTrip{}) {
				t.Fatal("unsafe input produced a trade", got, err)
			}
		})
	}
	for _, cancelAt := range []int{1, 2} {
		base, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx := &cancelSummaryContext{Context: base, cancel: cancel, cancelAt: cancelAt}
		got, err := backtest.EvaluateRoundTripFixed(ctx, fixedExecutionInput())
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, backtest.RoundTrip{}) {
			t.Fatal("cancellation produced partial trade", got, err)
		}
	}
}

func TestFixedExecutionReturnRoundsHalfAwayFromZero(t *testing.T) {
	for _, value := range []struct{ delta, want string }{
		{"0.000000000000000000000000000000005", "0.00000000000000000000000000000001"},
		{"-0.000000000000000000000000000000005", "-0.00000000000000000000000000000001"},
	} {
		in := fixedExecutionInput()
		in.EntryMidPrice = decimal.NewFromInt(1)
		in.ExitMidPrice = in.EntryMidPrice.Add(decimal.RequireFromString(value.delta))
		in.Costs = backtest.CostModel{SlippageConservativeFactor: decimal.NewFromInt(1)}
		got, err := backtest.EvaluateRoundTripFixed(context.Background(), in)
		if err != nil || !got.NetPnL.Equal(decimal.RequireFromString(value.delta)) || !got.Return.Equal(decimal.RequireFromString(value.want)) {
			t.Fatal("return rounding or money changed", got, err)
		}
	}
}

func TestFixedExecutionPreservesTinyCostsAndExactImpactBoundary(t *testing.T) {
	old := decimal.DivisionPrecision
	t.Cleanup(func() { decimal.DivisionPrecision = old })
	decimal.DivisionPrecision = 0
	in := fixedExecutionInput()
	in.Costs = backtest.CostModel{SpreadBPS: decimal.RequireFromString("0.00000000000000000001"), TakerFeeBPS: decimal.RequireFromString("0.000000000000000001"), SlippageConservativeFactor: decimal.NewFromInt(1)}
	got, err := backtest.EvaluateRoundTripFixed(context.Background(), in)
	if err != nil || !got.Fees.IsPositive() || !got.Entry.ExecutedPrice.GreaterThan(in.EntryMidPrice) || !got.Exit.ExecutedPrice.LessThan(in.ExitMidPrice) {
		t.Fatal("tiny costs rounded away", got, err)
	}
	in.Costs = backtest.CostModel{SpreadBPS: decimal.RequireFromString("19999.999999999999999999"), SlippageConservativeFactor: decimal.NewFromInt(1)}
	if _, err := backtest.EvaluateRoundTripFixed(context.Background(), in); err != nil {
		t.Fatal("valid exact boundary rejected", err)
	}
	in.Costs.SpreadBPS = decimal.NewFromInt(20000)
	if _, err := backtest.EvaluateRoundTripFixed(context.Background(), in); err == nil {
		t.Fatal("100% impact accepted")
	}
}
