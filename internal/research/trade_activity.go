package research

import (
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
)

// Legacy simulations may close a planned holding after the run cutoff. Their
// activity period must expose that extension, never silently clip the trade.
func ValidateTradeActivityPeriod(start, end time.Time, m Metrics) error {
	if a := m.TradeActivity; a != nil && (!a.Start.Equal(start) || a.End.Before(end)) {
		return fmt.Errorf("trade activity period does not cover the research run")
	}
	return nil
}

func validateTradeActivityMetrics(m Metrics) []string {
	a := m.TradeActivity
	if a == nil {
		return nil
	}
	if err := backtest.ValidateTradeActivity(*a); err != nil {
		return []string{err.Error()}
	}
	if a.Trades != m.Trades {
		return []string{"trade activity count differs from metrics"}
	}
	for _, value := range []struct {
		name, raw string
		expected  string
	}{
		{"initial equity", m.InitialEquity, a.InitialEquity.String()},
		{"net PnL", m.NetPnL, a.NetPnL.String()},
		{"winning outcomes", m.GrossProfit, a.GrossProfit.String()},
		{"losing outcomes", m.GrossLoss, a.GrossLoss.String()},
		{"fees", m.TotalFees, a.TotalFees.String()},
		{"final equity", m.FinalEquity, a.InitialEquity.Add(a.NetPnL).String()},
	} {
		v, err := fixedPointMetricDecimal(value.name, value.raw)
		if err != nil || v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 || v.String() != value.expected {
			return []string{"trade activity money differs from metrics: " + value.name}
		}
	}
	return nil
}
