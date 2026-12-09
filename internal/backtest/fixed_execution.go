package backtest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const FixedExecutionVersion = "exact-bps-fixed-return-execution-v1"

func boundedExecutionValues(values ...decimal.Decimal) error {
	for _, v := range values {
		if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
			return fmt.Errorf("fixed execution numeric bounds exceeded")
		}
	}
	return nil
}

// ValidateFixedCostModel checks impact exactly, without global division precision.
func ValidateFixedCostModel(c CostModel) error {
	if err := boundedExecutionValues(c.MakerFeeBPS, c.TakerFeeBPS, c.SpreadBPS, c.SlippageBPS, c.SlippageConservativeFactor); err != nil {
		return err
	}
	if c.MakerFeeBPS.IsNegative() || c.TakerFeeBPS.IsNegative() || c.SpreadBPS.IsNegative() || c.SlippageBPS.IsNegative() || !c.SlippageConservativeFactor.IsPositive() {
		return fmt.Errorf("fixed execution requires nonnegative costs and positive slippage factor")
	}
	spread := c.SpreadBPS.Mul(decimal.New(5, -1))
	slippage := c.SlippageBPS.Mul(c.SlippageConservativeFactor)
	if err := boundedExecutionValues(spread, slippage); err != nil {
		return err
	}
	impact := spread.Add(slippage)
	if impact.GreaterThanOrEqual(decimal.NewFromInt(bpsDenominator)) {
		return fmt.Errorf("fixed execution combined impact must be less than 10000 bps")
	}
	return nil
}

// EvaluateRoundTripFixed keeps price/notional/fee/PnL arithmetic exact. Only
// return is rounded (32 places, nearest with ties away from zero). This is a
// deterministic model over supplied mids, not evidence that these fills occurred.
func EvaluateRoundTripFixed(ctx context.Context, in RoundTripInput) (RoundTrip, error) {
	if err := ctx.Err(); err != nil {
		return RoundTrip{}, err
	}
	if err := boundedExecutionValues(in.EntryMidPrice, in.ExitMidPrice, in.Quantity); err != nil {
		return RoundTrip{}, err
	}
	in.Direction = Direction(strings.ToUpper(strings.TrimSpace(string(in.Direction))))
	in.EntryLiquidity, in.ExitLiquidity = normalizeLiquidity(in.EntryLiquidity), normalizeLiquidity(in.ExitLiquidity)
	if in.EntryLiquidity == "" {
		in.EntryLiquidity = LiquidityTaker
	}
	if in.ExitLiquidity == "" {
		in.ExitLiquidity = LiquidityTaker
	}
	if err := validateRoundTripInput(in, ValidateFixedCostModel); err != nil {
		return RoundTrip{}, err
	}
	entry := fixedExecutableFill(in.Direction, in.EntryTime, in.EntryMidPrice, in.Quantity, in.EntryLiquidity, in.Costs, true)
	exit := fixedExecutableFill(in.Direction, in.ExitTime, in.ExitMidPrice, in.Quantity, in.ExitLiquidity, in.Costs, false)
	gross := grossPnL(in.Direction, entry.ExecutedPrice, exit.ExecutedPrice, in.Quantity)
	fees := entry.Fee.Add(exit.Fee)
	net := gross.Sub(fees)
	result := RoundTrip{Direction: in.Direction, Entry: entry, Exit: exit, GrossPnL: gross, Fees: fees, NetPnL: net, Return: net.DivRound(entry.Notional, 32)}
	for _, f := range []Fill{entry, exit} {
		if err := boundedExecutionValues(f.ExecutedPrice, f.Notional, f.Fee, f.FeeBPS, f.SpreadBPS, f.SlippageBPS); err != nil {
			return RoundTrip{}, err
		}
	}
	if err := boundedExecutionValues(result.GrossPnL, result.Fees, result.NetPnL, result.Return); err != nil {
		return RoundTrip{}, err
	}
	if err := ctx.Err(); err != nil {
		return RoundTrip{}, err
	}
	return result, nil
}

func fixedExecutableFill(direction Direction, at time.Time, mid, quantity decimal.Decimal, liquidity LiquidityRole, c CostModel, entry bool) Fill {
	spread := c.SpreadBPS.Mul(decimal.New(5, -1))
	slippage := c.SlippageBPS.Mul(c.SlippageConservativeFactor)
	impact := spread.Add(slippage).Shift(-4)
	ratio := decimal.NewFromInt(1).Add(impact)
	if direction == DirectionLong && !entry || direction == DirectionShort && entry {
		ratio = decimal.NewFromInt(1).Sub(impact)
	}
	price := mid.Mul(ratio)
	notional := price.Mul(quantity)
	feeBPS := feeBPSForLiquidity(c, liquidity)
	return Fill{
		Time: at.UTC(), MidPrice: mid, ExecutedPrice: price, Quantity: quantity,
		Notional: notional, Fee: notional.Mul(feeBPS).Shift(-4), FeeBPS: feeBPS,
		SpreadBPS: spread, SlippageBPS: slippage,
	}
}
