package research

import "github.com/VersoIt/Inquisitor/internal/backtest"

func validateOutcomeTrade(t backtest.RoundTrip) error {
	return backtest.ValidateRoundTripOutcome(t)
}
