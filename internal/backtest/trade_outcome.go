package backtest

import (
	"fmt"

	"github.com/shopspring/decimal"
)

// ValidateRoundTripOutcome reconciles recorded money, not a particular fill model.
func ValidateRoundTripOutcome(t RoundTrip) error {
	for _, v := range []decimal.Decimal{t.Entry.ExecutedPrice, t.Exit.ExecutedPrice, t.Entry.Quantity, t.Exit.Quantity, t.Entry.Fee, t.Exit.Fee, t.GrossPnL, t.NetPnL, t.Fees} {
		if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
			return fmt.Errorf("trade numeric bounds exceeded")
		}
	}
	if err := ValidateRoundTrip(t); err != nil {
		return err
	}
	if t.Entry.Time.IsZero() || t.Exit.Time.IsZero() || t.Exit.Time.Before(t.Entry.Time) {
		return fmt.Errorf("trade has invalid entry/exit chronology")
	}
	gross := t.Exit.ExecutedPrice.Sub(t.Entry.ExecutedPrice).Mul(t.Entry.Quantity)
	if t.Direction == DirectionShort {
		gross = gross.Neg()
	}
	if t.Entry.Fee.IsNegative() || t.Exit.Fee.IsNegative() || !t.Fees.Equal(t.Entry.Fee.Add(t.Exit.Fee)) || !t.GrossPnL.Equal(gross) {
		return fmt.Errorf("trade outcome does not reconcile with executed prices and fees")
	}
	return nil
}
