package risk

import (
	"fmt"

	"github.com/shopspring/decimal"
)

const EntryCostReserveV1 = "entry-cost-reserve-v1"

type EntryCostPolicy struct {
	Version string
	FeeBPS  decimal.Decimal
}

// EntryCostSizing is candidate-sizing evidence, not an approved order. MaxLoss
// in a decision remains reference stop loss; ReservedLoss includes entry costs.
type EntryCostSizing struct {
	Version                                                   string
	Budget, StopDistance, PriceImpactPerUnit, EntryFeePerUnit decimal.Decimal
	LossPerUnit, QuantityStep, Quantity, ReservedLoss         decimal.Decimal
	MinEntryPrice, MaxEntryPrice, AdverseEntryPrice           decimal.Decimal
}

func validateEntryCostPolicy(p Policy) error {
	if p.EntryCosts == nil {
		return nil
	}
	c := p.EntryCosts
	impact := p.MaxSpreadBPS.Mul(decimal.New(5, -1)).Add(p.MaxSlippageBPS)
	if p.AllowedMode != ModePaper || c.Version != EntryCostReserveV1 || c.FeeBPS.IsNegative() || c.FeeBPS.GreaterThanOrEqual(decimal.NewFromInt(10000)) || impact.GreaterThanOrEqual(decimal.NewFromInt(10000)) {
		return fmt.Errorf("entry cost reserve requires versioned PAPER policy, nonnegative fee below 10000bps and price impact below 10000bps")
	}
	return nil
}

func calculateEntryCostSizing(intent TradeIntent, step, budget, distance decimal.Decimal, p Policy) (EntryCostSizing, error) {
	impact := intent.EntryPrice.Mul(p.MaxSpreadBPS.Mul(decimal.New(5, -1)).Add(p.MaxSlippageBPS).Shift(-4))
	low, high := intent.EntryPrice.Sub(impact), intent.EntryPrice.Add(impact)
	adverse := high
	if intent.Side == SideShort {
		adverse = low
	}
	if !low.IsPositive() || (intent.Side == SideLong && intent.TakeProfit.IsPositive() && adverse.GreaterThanOrEqual(intent.TakeProfit)) ||
		(intent.Side == SideShort && intent.TakeProfit.IsPositive() && adverse.LessThanOrEqual(intent.TakeProfit)) {
		return EntryCostSizing{}, fmt.Errorf("modeled entry crosses protective prices")
	}
	// Both directions reserve the fee at the upper envelope. This deliberately
	// over-reserves the short's lower-price adverse fill, avoiding optimistic fees.
	fee := high.Mul(p.EntryCosts.FeeBPS.Shift(-4))
	perUnit := distance.Add(impact).Add(fee)
	// Divide in whole step units without Div's global rounding precision: a
	// near-boundary quotient must never round up into an extra tradable lot.
	units, _ := budget.QuoRem(perUnit.Mul(step), 0)
	quantity := units.Mul(step)
	return EntryCostSizing{Version: EntryCostReserveV1, Budget: budget, StopDistance: distance, PriceImpactPerUnit: impact, EntryFeePerUnit: fee,
		LossPerUnit: perUnit, QuantityStep: step, Quantity: quantity, ReservedLoss: quantity.Mul(perUnit), MinEntryPrice: low, MaxEntryPrice: high, AdverseEntryPrice: adverse}, nil
}

func validateEntryCostSizing(s EntryCostSizing) error {
	if s.Version != EntryCostReserveV1 || !s.Budget.IsPositive() || !s.StopDistance.IsPositive() || s.PriceImpactPerUnit.IsNegative() || s.EntryFeePerUnit.IsNegative() || !s.QuantityStep.IsPositive() || s.Quantity.IsNegative() || !s.MinEntryPrice.IsPositive() || s.MaxEntryPrice.LessThan(s.MinEntryPrice) || s.AdverseEntryPrice.LessThan(s.MinEntryPrice) || s.AdverseEntryPrice.GreaterThan(s.MaxEntryPrice) {
		return fmt.Errorf("invalid entry cost sizing evidence")
	}
	if !s.LossPerUnit.Equal(s.StopDistance.Add(s.PriceImpactPerUnit).Add(s.EntryFeePerUnit)) || !s.ReservedLoss.Equal(s.Quantity.Mul(s.LossPerUnit)) || !aligned(s.Quantity, s.QuantityStep) || s.ReservedLoss.GreaterThan(s.Budget) || s.Quantity.Add(s.QuantityStep).Mul(s.LossPerUnit).LessThanOrEqual(s.Budget) {
		return fmt.Errorf("entry cost sizing evidence has inconsistent math or nonmaximal safe quantity")
	}
	if !s.MaxEntryPrice.Sub(s.MinEntryPrice).Equal(s.PriceImpactPerUnit.Mul(decimal.NewFromInt(2))) || !s.AdverseEntryPrice.Equal(s.MinEntryPrice) && !s.AdverseEntryPrice.Equal(s.MaxEntryPrice) {
		return fmt.Errorf("entry cost price envelope is inconsistent")
	}
	return nil
}
