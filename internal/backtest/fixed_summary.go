package backtest

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"
)

const FixedSummaryVersion = "fixed-32-half-away-summary-v1"

// SummarizeRoundTripsFixed uses exact monetary sums and 32-place, half-away-from-
// zero division. Drawdown follows the supplied realized-equity order, not marks
// inside a trade. Legacy SummarizeRoundTrips retains its global precision behavior.
func SummarizeRoundTripsFixed(ctx context.Context, equity decimal.Decimal, trades []RoundTrip) (Summary, error) {
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	if len(trades) > MaxTemporalPartitionTrades {
		return Summary{}, fmt.Errorf("fixed summary trade count exceeds safety limit")
	}
	bounded := func(v decimal.Decimal) bool {
		return v.Exponent() >= -128 && v.Exponent() <= 128 && v.Coefficient().BitLen() <= 2048
	}
	if !bounded(equity) {
		return Summary{}, fmt.Errorf("fixed summary equity numeric bounds exceeded")
	}
	for i, t := range trades {
		if err := ctx.Err(); err != nil {
			return Summary{}, err
		}
		// Bound every operand used by validation or summary arithmetic first.
		for _, v := range []decimal.Decimal{t.Entry.ExecutedPrice, t.Exit.ExecutedPrice, t.Entry.Quantity, t.Exit.Quantity, t.GrossPnL, t.NetPnL, t.Fees} {
			if !bounded(v) {
				return Summary{}, fmt.Errorf("fixed summary trade[%d] numeric bounds exceeded", i)
			}
		}
	}
	return summarizeRoundTrips(ctx, equity, trades, func(n, d decimal.Decimal) decimal.Decimal { return n.DivRound(d, 32) })
}
