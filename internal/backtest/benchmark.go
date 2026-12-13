package backtest

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

const BenchmarkVersion = "fixed-quantity-close-liquidation-v1"

type BenchmarkBar struct {
	Start, End  time.Time
	Open, Close decimal.Decimal
}

type BenchmarkPath struct {
	Trades                                        int
	MidPnL, TotalSpread, TotalSlippage, TotalFees decimal.Decimal
	NetPnL, NetReturnPct, MaxDrawdownPct          decimal.Decimal
}

type BenchmarkComparison struct {
	Version                              string
	Start, End                           time.Time
	Bars                                 int
	InitialEquity, Quantity              decimal.Decimal
	Strategy, BuyAndHold                 BenchmarkPath
	ExcessReturnPP, DrawdownDifferencePP decimal.Decimal
}

// CompareBuyAndHold marks both paths at every close using the same fixed taker
// model. Intermediate liquidation estimates are observations, never new trades.
func CompareBuyAndHold(ctx context.Context, equity, quantity decimal.Decimal, costs CostModel, bars []BenchmarkBar, trades []RoundTrip) (BenchmarkComparison, error) {
	if err := ctx.Err(); err != nil {
		return BenchmarkComparison{}, err
	}
	if len(bars) == 0 || len(bars) > MaxTemporalPartitionTrades || len(trades) > len(bars) || !equity.IsPositive() || !quantity.IsPositive() {
		return BenchmarkComparison{}, fmt.Errorf("benchmark requires bounded bars, positive equity and quantity")
	}
	if err := boundedExecutionValues(equity, quantity); err != nil {
		return BenchmarkComparison{}, err
	}
	if err := ValidateFixedCostModel(costs); err != nil {
		return BenchmarkComparison{}, err
	}
	start, end := bars[0].Start, bars[len(bars)-1].End
	width := bars[0].End.Sub(start)
	if start.IsZero() || width <= 0 || end.Sub(start) <= 0 || !start.Add(end.Sub(start)).Equal(end) {
		return BenchmarkComparison{}, fmt.Errorf("invalid benchmark time range")
	}
	hold, err := EvaluateRoundTripFixed(ctx, RoundTripInput{
		Direction: DirectionLong, EntryTime: start, ExitTime: end,
		EntryMidPrice: bars[0].Open, ExitMidPrice: bars[len(bars)-1].Close,
		Quantity: quantity, Costs: costs,
	})
	if err != nil {
		return BenchmarkComparison{}, err
	}
	passive, active := benchmarkCurve{peak: equity}, benchmarkCurve{peak: equity}
	next, at := 0, start
	var position *RoundTrip
	for i, bar := range bars {
		if err := ctx.Err(); err != nil {
			return BenchmarkComparison{}, err
		}
		if !bar.Start.Equal(at) || !bar.End.Equal(at.Add(width)) || !bar.Open.IsPositive() || !bar.Close.IsPositive() {
			return BenchmarkComparison{}, fmt.Errorf("invalid benchmark bar %d", i)
		}
		if err := boundedExecutionValues(bar.Open, bar.Close); err != nil {
			return BenchmarkComparison{}, err
		}
		if position == nil && next < len(trades) && trades[next].Entry.Time.Equal(at) {
			t := &trades[next]
			if err := ValidateRoundTripOutcome(*t); err != nil {
				return BenchmarkComparison{}, fmt.Errorf("benchmark trade %d: %w", next, err)
			}
			if err := boundedExecutionValues(t.Entry.MidPrice, t.Exit.MidPrice); err != nil {
				return BenchmarkComparison{}, err
			}
			if !t.Exit.Time.After(at) || t.Exit.Time.After(end) || !t.Entry.Quantity.Equal(quantity) {
				return BenchmarkComparison{}, fmt.Errorf("invalid benchmark trade %d scope", next)
			}
			position = t
		}
		if err := passive.observe(equity, quantity, costs, bar, &hold); err != nil {
			return BenchmarkComparison{}, err
		}
		if position != nil {
			if err := active.observe(equity, quantity, costs, bar, position); err != nil {
				return BenchmarkComparison{}, fmt.Errorf("benchmark trade %d: %w", next, err)
			}
			if position.Exit.Time.Equal(bar.End) {
				next++
				position = nil
			}
		}
		at = bar.End
	}
	if next != len(trades) {
		return BenchmarkComparison{}, fmt.Errorf("benchmark requires ordered non-overlapping trades on bar boundaries")
	}
	if err := ctx.Err(); err != nil {
		return BenchmarkComparison{}, err
	}
	s, b := active.path, passive.path
	out := BenchmarkComparison{
		Version: BenchmarkVersion, Start: start.UTC(), End: end.UTC(), Bars: len(bars), InitialEquity: equity, Quantity: quantity,
		Strategy: s, BuyAndHold: b, ExcessReturnPP: s.NetReturnPct.Sub(b.NetReturnPct), DrawdownDifferencePP: s.MaxDrawdownPct.Sub(b.MaxDrawdownPct),
	}
	if err := boundedExecutionValues(out.ExcessReturnPP, out.DrawdownDifferencePP); err != nil {
		return BenchmarkComparison{}, err
	}
	return out, nil
}

type benchmarkCurve struct {
	path  BenchmarkPath
	peak  decimal.Decimal
	entry Fill
}

func (c *benchmarkCurve) observe(equity, quantity decimal.Decimal, costs CostModel, bar BenchmarkBar, t *RoundTrip) error {
	if t.Entry.Time.Equal(bar.Start) {
		c.entry = fixedExecutableFill(t.Direction, bar.Start, bar.Open, quantity, LiquidityTaker, costs, true)
		if !bar.Open.Equal(t.Entry.MidPrice) || !c.entry.ExecutedPrice.Equal(t.Entry.ExecutedPrice) || !c.entry.Fee.Equal(t.Entry.Fee) {
			return fmt.Errorf("entry differs from fixed model")
		}
	}
	exit := fixedExecutableFill(t.Direction, bar.End, bar.Close, quantity, LiquidityTaker, costs, false)
	net := grossPnL(t.Direction, c.entry.ExecutedPrice, exit.ExecutedPrice, quantity).Sub(c.entry.Fee).Sub(exit.Fee)
	balance := equity.Add(c.path.NetPnL).Add(net)
	if err := boundedExecutionValues(exit.ExecutedPrice, exit.Fee, net, balance); err != nil {
		return err
	}
	if balance.GreaterThan(c.peak) {
		c.peak = balance
	} else {
		dd := benchmarkPct(c.peak.Sub(balance), c.peak)
		if dd.GreaterThan(c.path.MaxDrawdownPct) {
			c.path.MaxDrawdownPct = dd
		}
	}
	if !t.Exit.Time.Equal(bar.End) {
		return nil
	}
	if !bar.Close.Equal(t.Exit.MidPrice) || !exit.ExecutedPrice.Equal(t.Exit.ExecutedPrice) || !exit.Fee.Equal(t.Exit.Fee) || !net.Equal(t.NetPnL) {
		return fmt.Errorf("exit differs from fixed model")
	}
	p := &c.path
	p.Trades++
	p.NetPnL = p.NetPnL.Add(net)
	p.NetReturnPct = benchmarkPct(p.NetPnL, equity)
	p.MidPnL = p.MidPnL.Add(grossPnL(t.Direction, c.entry.MidPrice, exit.MidPrice, quantity))
	p.TotalFees = p.TotalFees.Add(t.Fees)
	for _, f := range []Fill{c.entry, exit} {
		notional := f.MidPrice.Mul(quantity)
		p.TotalSlippage = p.TotalSlippage.Add(notional.Mul(f.SlippageBPS).Shift(-4))
		p.TotalSpread = p.TotalSpread.Add(notional.Mul(f.SpreadBPS).Shift(-4))
	}
	if !p.MidPnL.Sub(p.TotalSpread).Sub(p.TotalSlippage).Sub(p.TotalFees).Equal(p.NetPnL) {
		return fmt.Errorf("benchmark cost attribution mismatch")
	}
	return boundedExecutionValues(p.NetPnL, p.NetReturnPct, p.MaxDrawdownPct, p.MidPnL, p.TotalSpread, p.TotalSlippage, p.TotalFees)
}

func benchmarkPct(amount, base decimal.Decimal) decimal.Decimal {
	return amount.Mul(decimal.NewFromInt(100)).DivRound(base, 32)
}
