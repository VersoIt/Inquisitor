package backtest

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

const TradeActivityVersion = "closed-trade-activity-v1"

type TradeActivity struct {
	Version                       string           `json:"version"`
	Start                         time.Time        `json:"start"`
	End                           time.Time        `json:"end"`
	Trades                        int              `json:"trades"`
	Wins                          int              `json:"wins"`
	Losses                        int              `json:"losses"`
	Breakeven                     int              `json:"breakeven"`
	InitialEquity                 decimal.Decimal  `json:"initial_equity"`
	NetPnL                        decimal.Decimal  `json:"net_pnl"`
	GrossProfit                   decimal.Decimal  `json:"gross_profit"`
	GrossLoss                     decimal.Decimal  `json:"gross_loss"`
	TotalFees                     decimal.Decimal  `json:"total_fees"`
	GrossPnL                      decimal.Decimal  `json:"gross_pnl"`
	GrossVsNetDifference          decimal.Decimal  `json:"gross_vs_net_difference"`
	NetReturnPct                  decimal.Decimal  `json:"net_return_pct"`
	AverageWinQuote               *decimal.Decimal `json:"average_win_quote,omitempty"`
	AverageLossQuote              *decimal.Decimal `json:"average_loss_quote,omitempty"`
	BestTradeNetPnL               *decimal.Decimal `json:"best_trade_net_pnl,omitempty"`
	WorstTradeNetPnL              *decimal.Decimal `json:"worst_trade_net_pnl,omitempty"`
	ExposureNS                    int64            `json:"exposure_ns"`
	ExposurePct                   decimal.Decimal  `json:"exposure_pct"`
	MinTradeDurationNS            int64            `json:"min_trade_duration_ns"`
	MaxTradeDurationNS            int64            `json:"max_trade_duration_ns"`
	AverageTradeDurationNS        *decimal.Decimal `json:"average_trade_duration_ns,omitempty"`
	MaxLosingStreak               int              `json:"max_losing_streak"`
	MaxRealizedDrawdownDurationNS int64            `json:"max_realized_drawdown_duration_ns"`
	UnrecoveredDrawdown           bool             `json:"unrecovered_drawdown"`
}

// AnalyzeTradeActivity describes one non-overlapping closed-trade tape. Drawdown
// duration is measured from the last recorded realized-equity peak, not marks
// inside a position; an unfinished episode extends to the declared period end.
func AnalyzeTradeActivity(ctx context.Context, equity decimal.Decimal, start, end time.Time, trades []RoundTrip) (TradeActivity, error) {
	if err := ctx.Err(); err != nil {
		return TradeActivity{}, err
	}
	span := end.Sub(start)
	if start.IsZero() || end.IsZero() || span <= 0 || !start.Add(span).Equal(end) || len(trades) > MaxTemporalPartitionTrades {
		return TradeActivity{}, fmt.Errorf("trade activity requires bounded period and tape")
	}
	if err := activityNumericBounds(equity); err != nil {
		return TradeActivity{}, err
	}
	if !equity.IsPositive() {
		return TradeActivity{}, fmt.Errorf("trade activity initial equity must be positive")
	}
	a := TradeActivity{Version: TradeActivityVersion, Start: start.UTC(), End: end.UTC(), Trades: len(trades), InitialEquity: equity}
	peak, balance, peakAt, previousExit, streak := equity, equity, start, start, 0
	for i, t := range trades {
		if err := ctx.Err(); err != nil {
			return TradeActivity{}, err
		}
		if err := ValidateRoundTripOutcome(t); err != nil {
			return TradeActivity{}, fmt.Errorf("activity trade[%d]: %w", i, err)
		}
		if t.Entry.Time.Before(previousExit) || !t.Exit.Time.After(t.Entry.Time) || t.Exit.Time.After(end) {
			return TradeActivity{}, fmt.Errorf("trade activity requires ordered, non-overlapping, contained trades")
		}
		previousExit = t.Exit.Time
		duration := t.Exit.Time.Sub(t.Entry.Time)
		if !t.Entry.Time.Add(duration).Equal(t.Exit.Time) {
			return TradeActivity{}, fmt.Errorf("trade activity duration overflow")
		}
		a.ExposureNS += int64(duration)
		if i == 0 || int64(duration) < a.MinTradeDurationNS {
			a.MinTradeDurationNS = int64(duration)
		}
		if int64(duration) > a.MaxTradeDurationNS {
			a.MaxTradeDurationNS = int64(duration)
		}
		a.NetPnL, a.GrossPnL, a.TotalFees = a.NetPnL.Add(t.NetPnL), a.GrossPnL.Add(t.GrossPnL), a.TotalFees.Add(t.Fees)
		if i == 0 || t.NetPnL.GreaterThan(*a.BestTradeNetPnL) {
			v := t.NetPnL
			a.BestTradeNetPnL = &v
		}
		if i == 0 || t.NetPnL.LessThan(*a.WorstTradeNetPnL) {
			v := t.NetPnL
			a.WorstTradeNetPnL = &v
		}
		switch t.NetPnL.Sign() {
		case 1:
			a.Wins++
			a.GrossProfit = a.GrossProfit.Add(t.NetPnL)
			streak = 0
		case -1:
			a.Losses++
			a.GrossLoss = a.GrossLoss.Sub(t.NetPnL)
			streak++
			if streak > a.MaxLosingStreak {
				a.MaxLosingStreak = streak
			}
		default:
			a.Breakeven++
			streak = 0
		}
		balance = balance.Add(t.NetPnL)
		if balance.LessThan(peak) || a.UnrecoveredDrawdown {
			duration := int64(t.Exit.Time.Sub(peakAt))
			if duration > a.MaxRealizedDrawdownDurationNS {
				a.MaxRealizedDrawdownDurationNS = duration
			}
		}
		a.UnrecoveredDrawdown = balance.LessThan(peak)
		if !a.UnrecoveredDrawdown {
			peak, peakAt = balance, t.Exit.Time
		}
	}
	if a.UnrecoveredDrawdown {
		duration := int64(end.Sub(peakAt))
		if duration > a.MaxRealizedDrawdownDurationNS {
			a.MaxRealizedDrawdownDurationNS = duration
		}
	}
	a.GrossVsNetDifference = a.GrossPnL.Sub(a.NetPnL)
	a.NetReturnPct = a.NetPnL.Mul(decimal.NewFromInt(100)).DivRound(equity, 32)
	a.ExposurePct = decimal.NewFromInt(a.ExposureNS).Mul(decimal.NewFromInt(100)).DivRound(decimal.NewFromInt(int64(span)), 32)
	if a.Trades > 0 {
		v := decimal.NewFromInt(a.ExposureNS).DivRound(decimal.NewFromInt(int64(a.Trades)), 32)
		a.AverageTradeDurationNS = &v
	}
	if a.Wins > 0 {
		v := a.GrossProfit.DivRound(decimal.NewFromInt(int64(a.Wins)), 32)
		a.AverageWinQuote = &v
	}
	if a.Losses > 0 {
		v := a.GrossLoss.DivRound(decimal.NewFromInt(int64(a.Losses)), 32)
		a.AverageLossQuote = &v
	}
	if err := ValidateTradeActivity(a); err != nil {
		return TradeActivity{}, err
	}
	if err := ctx.Err(); err != nil {
		return TradeActivity{}, err
	}
	return a, nil
}

func activityNumericBounds(values ...decimal.Decimal) error {
	for _, v := range values {
		if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
			return fmt.Errorf("trade activity numeric bounds exceeded")
		}
	}
	return nil
}

func ValidateTradeActivity(a TradeActivity) error {
	span := a.End.Sub(a.Start)
	if a.Version != TradeActivityVersion || a.Start.IsZero() || a.End.IsZero() || span <= 0 || !a.Start.Add(span).Equal(a.End) || a.Trades < 0 || a.Trades > MaxTemporalPartitionTrades || a.Wins < 0 || a.Losses < 0 || a.Breakeven < 0 || a.Wins > a.Trades || a.Losses > a.Trades || a.Breakeven > a.Trades || a.Wins+a.Losses+a.Breakeven != a.Trades {
		return fmt.Errorf("invalid trade activity scope/counts")
	}
	if err := activityNumericBounds(a.InitialEquity, a.NetPnL, a.GrossProfit, a.GrossLoss, a.TotalFees, a.GrossPnL, a.GrossVsNetDifference, a.NetReturnPct, a.ExposurePct); err != nil {
		return err
	}
	for _, v := range []*decimal.Decimal{a.AverageWinQuote, a.AverageLossQuote, a.BestTradeNetPnL, a.WorstTradeNetPnL, a.AverageTradeDurationNS} {
		if v != nil {
			if err := activityNumericBounds(*v); err != nil {
				return err
			}
		}
	}
	if !a.InitialEquity.IsPositive() || a.GrossProfit.IsNegative() || a.GrossLoss.IsNegative() || a.TotalFees.IsNegative() || !a.NetPnL.Equal(a.GrossProfit.Sub(a.GrossLoss)) || !a.GrossVsNetDifference.Equal(a.TotalFees) || !a.GrossPnL.Equal(a.NetPnL.Add(a.TotalFees)) || !a.NetReturnPct.Equal(a.NetPnL.Mul(decimal.NewFromInt(100)).DivRound(a.InitialEquity, 32)) {
		return fmt.Errorf("trade activity money does not reconcile")
	}
	if (a.Wins > 0) != a.GrossProfit.IsPositive() || (a.Losses > 0) != a.GrossLoss.IsPositive() {
		return fmt.Errorf("trade activity winning/losing money is invalid")
	}
	if a.ExposureNS < 0 || a.ExposureNS > int64(span) || a.MinTradeDurationNS < 0 || a.MaxTradeDurationNS < a.MinTradeDurationNS || a.MaxTradeDurationNS > int64(span) || a.MaxLosingStreak < 0 || a.MaxLosingStreak > a.Losses || (a.MaxLosingStreak > 0) != (a.Losses > 0) || a.MaxRealizedDrawdownDurationNS < 0 || a.MaxRealizedDrawdownDurationNS > int64(span) || (a.Losses > 0) != (a.MaxRealizedDrawdownDurationNS > 0) || a.UnrecoveredDrawdown && a.Losses == 0 || a.NetPnL.IsNegative() && !a.UnrecoveredDrawdown {
		return fmt.Errorf("invalid trade activity duration/streak")
	}
	if !a.ExposurePct.Equal(decimal.NewFromInt(a.ExposureNS).Mul(decimal.NewFromInt(100)).DivRound(decimal.NewFromInt(int64(span)), 32)) {
		return fmt.Errorf("trade activity exposure percentage mismatch")
	}
	count := decimal.NewFromInt(int64(a.Trades))
	if a.Trades == 0 {
		if a.BestTradeNetPnL != nil || a.WorstTradeNetPnL != nil || a.ExposureNS != 0 || a.MinTradeDurationNS != 0 || a.MaxTradeDurationNS != 0 || a.AverageTradeDurationNS != nil || !a.TotalFees.IsZero() {
			return fmt.Errorf("empty trade activity contains observations")
		}
	} else {
		if a.MinTradeDurationNS <= 0 || a.BestTradeNetPnL == nil || a.WorstTradeNetPnL == nil || a.AverageTradeDurationNS == nil {
			return fmt.Errorf("trade activity observations missing")
		}
		others := decimal.NewFromInt(int64(a.Trades - 1))
		min, max, total := decimal.NewFromInt(a.MinTradeDurationNS), decimal.NewFromInt(a.MaxTradeDurationNS), decimal.NewFromInt(a.ExposureNS)
		if !a.AverageTradeDurationNS.Equal(total.DivRound(count, 32)) || min.Mul(others).Add(max).GreaterThan(total) || max.Mul(others).Add(min).LessThan(total) {
			return fmt.Errorf("trade activity durations do not reconcile")
		}
		best, worst := *a.BestTradeNetPnL, *a.WorstTradeNetPnL
		if best.LessThan(worst) || best.Add(worst.Mul(others)).GreaterThan(a.NetPnL) || worst.Add(best.Mul(others)).LessThan(a.NetPnL) || (a.Wins > 0) != best.IsPositive() || (a.Losses > 0) != worst.IsNegative() || best.IsPositive() && best.GreaterThan(a.GrossProfit) || worst.IsNegative() && worst.Abs().GreaterThan(a.GrossLoss) || a.Breakeven > 0 && (best.IsNegative() || worst.IsPositive()) {
			return fmt.Errorf("trade activity extrema do not reconcile")
		}
	}
	for _, v := range []struct {
		n   int
		sum decimal.Decimal
		avg *decimal.Decimal
	}{{a.Wins, a.GrossProfit, a.AverageWinQuote}, {a.Losses, a.GrossLoss, a.AverageLossQuote}} {
		if v.n == 0 {
			if v.avg != nil {
				return fmt.Errorf("undefined activity average must be omitted")
			}
		} else if v.avg == nil || !v.avg.Equal(v.sum.DivRound(decimal.NewFromInt(int64(v.n)), 32)) {
			return fmt.Errorf("trade activity average does not reconcile")
		}
	}
	if a.Wins > 0 && a.BestTradeNetPnL.Mul(decimal.NewFromInt(int64(a.Wins))).LessThan(a.GrossProfit) || a.Losses > 0 && a.WorstTradeNetPnL.Abs().Mul(decimal.NewFromInt(int64(a.Losses))).LessThan(a.GrossLoss) {
		return fmt.Errorf("trade activity average exceeds best/worst outcome")
	}
	return nil
}

func CloneTradeActivity(a *TradeActivity) *TradeActivity {
	if a == nil {
		return nil
	}
	copy := *a
	clone := func(v *decimal.Decimal) *decimal.Decimal {
		if v == nil {
			return nil
		}
		x := *v
		return &x
	}
	copy.AverageWinQuote, copy.AverageLossQuote = clone(a.AverageWinQuote), clone(a.AverageLossQuote)
	copy.BestTradeNetPnL, copy.WorstTradeNetPnL = clone(a.BestTradeNetPnL), clone(a.WorstTradeNetPnL)
	copy.AverageTradeDurationNS = clone(a.AverageTradeDurationNS)
	return &copy
}
