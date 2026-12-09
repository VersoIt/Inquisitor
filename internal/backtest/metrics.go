package backtest

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type Summary struct {
	Trades    int
	Wins      int
	Losses    int
	Breakeven int

	GrossProfit decimal.Decimal
	GrossLoss   decimal.Decimal
	TotalFees   decimal.Decimal
	NetPnL      decimal.Decimal
	Expectancy  decimal.Decimal

	ProfitFactor        decimal.Decimal
	ProfitFactorDefined bool
	WinRate             decimal.Decimal
	MaxDrawdown         decimal.Decimal
	InitialEquity       decimal.Decimal
	FinalEquity         decimal.Decimal
}

type SplitSummary struct {
	SplitTime        time.Time
	InSample         Summary
	OutOfSample      Summary
	PartitionVersion string   `json:",omitempty"`
	Purged           *Summary `json:",omitempty"`
}

type WalkForwardConfig struct {
	WindowStart time.Time
	WindowEnd   time.Time
	Folds       int
}

type WalkForwardSummary struct {
	WindowStart      time.Time
	WindowEnd        time.Time
	Folds            []WalkForwardFold
	PartitionVersion string   `json:",omitempty"`
	Purged           *Summary `json:",omitempty"`
}

type WalkForwardFold struct {
	Index   int
	Start   time.Time
	End     time.Time
	Summary Summary
	Purged  *Summary `json:",omitempty"`
}

const TemporalPartitionVersion = "closed-by-cutoff-v1"
const MaxWalkForwardFolds = 10000
const MaxTemporalPartitionTrades = 100000

func validateTemporalTrade(t RoundTrip) error {
	if err := ValidateRoundTrip(t); err != nil {
		return err
	}
	if t.Entry.Time.IsZero() || t.Exit.Time.IsZero() || t.Exit.Time.Before(t.Entry.Time) {
		return errors.New("temporal partition requires known entry_time/exit_time and nonnegative holding time")
	}
	return nil
}

func optionalPurgedSummary(equity decimal.Decimal, trades []RoundTrip) (*Summary, error) {
	if len(trades) == 0 {
		return nil, nil
	}
	s, err := SummarizeRoundTrips(equity, trades)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func SummarizeRoundTrips(initialEquity decimal.Decimal, trades []RoundTrip) (Summary, error) {
	return summarizeRoundTrips(context.Background(), initialEquity, trades, func(n, d decimal.Decimal) decimal.Decimal { return n.Div(d) })
}

func summarizeRoundTrips(ctx context.Context, initialEquity decimal.Decimal, trades []RoundTrip, divide func(decimal.Decimal, decimal.Decimal) decimal.Decimal) (Summary, error) {
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	if initialEquity.LessThanOrEqual(decimal.Zero) {
		return Summary{}, errors.New("backtest summary validation failed: initial_equity must be positive")
	}

	summary := Summary{
		Trades:        len(trades),
		InitialEquity: initialEquity,
		FinalEquity:   initialEquity,
	}
	peak := initialEquity
	for index, trade := range trades {
		if err := ctx.Err(); err != nil {
			return Summary{}, err
		}
		if err := ValidateRoundTrip(trade); err != nil {
			return Summary{}, errors.New("backtest summary validation failed: trade[" + decimal.NewFromInt(int64(index)).String() + "] " + err.Error())
		}

		summary.TotalFees = summary.TotalFees.Add(trade.Fees)
		summary.NetPnL = summary.NetPnL.Add(trade.NetPnL)
		switch {
		case trade.NetPnL.GreaterThan(decimal.Zero):
			summary.Wins++
			summary.GrossProfit = summary.GrossProfit.Add(trade.NetPnL)
		case trade.NetPnL.LessThan(decimal.Zero):
			summary.Losses++
			summary.GrossLoss = summary.GrossLoss.Add(trade.NetPnL.Abs())
		default:
			summary.Breakeven++
		}

		summary.FinalEquity = summary.FinalEquity.Add(trade.NetPnL)
		if summary.FinalEquity.GreaterThan(peak) {
			peak = summary.FinalEquity
		}
		if peak.GreaterThan(decimal.Zero) {
			drawdown := divide(peak.Sub(summary.FinalEquity), peak)
			if drawdown.GreaterThan(summary.MaxDrawdown) {
				summary.MaxDrawdown = drawdown
			}
		}
	}

	if summary.Trades > 0 {
		tradeCount := decimal.NewFromInt(int64(summary.Trades))
		summary.Expectancy = divide(summary.NetPnL, tradeCount)
		summary.WinRate = divide(decimal.NewFromInt(int64(summary.Wins)), tradeCount)
	}
	if summary.GrossLoss.GreaterThan(decimal.Zero) {
		summary.ProfitFactor = divide(summary.GrossProfit, summary.GrossLoss)
		summary.ProfitFactorDefined = true
	}
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	return summary, nil
}

func SummarizeRoundTripsBySplit(initialEquity decimal.Decimal, trades []RoundTrip, splitTime time.Time) (SplitSummary, error) {
	if splitTime.IsZero() {
		return SplitSummary{}, errors.New("backtest split summary validation failed: split_time is required")
	}
	if initialEquity.LessThanOrEqual(decimal.Zero) {
		return SplitSummary{}, errors.New("backtest split summary validation failed: initial_equity must be positive")
	}
	if len(trades) > MaxTemporalPartitionTrades {
		return SplitSummary{}, errors.New("temporal trade count exceeds safety limit")
	}

	var inSample []RoundTrip
	var outOfSample []RoundTrip
	var purged []RoundTrip
	for index, trade := range trades {
		if err := validateTemporalTrade(trade); err != nil {
			return SplitSummary{}, errors.New("backtest split summary validation failed: trade[" + decimal.NewFromInt(int64(index)).String() + "] " + err.Error())
		}
		if trade.Entry.Time.Before(splitTime.UTC()) {
			// An outcome closing exactly at the cutoff is already known there.
			if trade.Exit.Time.After(splitTime.UTC()) {
				purged = append(purged, trade)
				continue
			}
			inSample = append(inSample, trade)
			continue
		}
		outOfSample = append(outOfSample, trade)
	}

	inSampleSummary, err := SummarizeRoundTrips(initialEquity, inSample)
	if err != nil {
		return SplitSummary{}, err
	}
	outOfSampleSummary, err := SummarizeRoundTrips(initialEquity, outOfSample)
	if err != nil {
		return SplitSummary{}, err
	}
	purgedSummary, err := optionalPurgedSummary(initialEquity, purged)
	if err != nil {
		return SplitSummary{}, err
	}
	return SplitSummary{
		SplitTime:        splitTime.UTC(),
		InSample:         inSampleSummary,
		OutOfSample:      outOfSampleSummary,
		PartitionVersion: TemporalPartitionVersion,
		Purged:           purgedSummary,
	}, nil
}

func SummarizeRoundTripsByWalkForward(initialEquity decimal.Decimal, trades []RoundTrip, cfg WalkForwardConfig) (WalkForwardSummary, error) {
	if initialEquity.LessThanOrEqual(decimal.Zero) {
		return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: initial_equity must be positive")
	}
	if cfg.WindowStart.IsZero() {
		return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: window_start is required")
	}
	if cfg.WindowEnd.IsZero() {
		return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: window_end is required")
	}
	windowStart := cfg.WindowStart.UTC()
	windowEnd := cfg.WindowEnd.UTC()
	if !windowEnd.After(windowStart) {
		return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: window_end must be after window_start")
	}
	if cfg.Folds < 2 {
		return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: folds must be at least 2")
	}
	duration := windowEnd.Sub(windowStart)
	if !windowStart.Add(duration).Equal(windowEnd) || cfg.Folds > MaxWalkForwardFolds || int64(cfg.Folds) > int64(duration) || len(trades) > MaxTemporalPartitionTrades {
		return WalkForwardSummary{}, errors.New("walk-forward duration, folds or trade count exceed supported bounds")
	}

	foldTrades := make([][]RoundTrip, cfg.Folds)
	foldPurged := make([][]RoundTrip, cfg.Folds)
	folds := make([]WalkForwardFold, cfg.Folds)
	for i := range folds {
		start, end := walkForwardFoldBounds(windowStart, windowEnd, cfg.Folds, i)
		folds[i] = WalkForwardFold{Index: i + 1, Start: start, End: end}
	}
	var purged []RoundTrip
	for index, trade := range trades {
		if err := validateTemporalTrade(trade); err != nil {
			return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: trade[" + decimal.NewFromInt(int64(index)).String() + "] " + err.Error())
		}
		entry := trade.Entry.Time.UTC()
		if entry.Before(windowStart) || !entry.Before(windowEnd) {
			return WalkForwardSummary{}, errors.New("backtest walk-forward validation failed: trade[" + decimal.NewFromInt(int64(index)).String() + "] entry_time must be within walk-forward window")
		}
		foldIndex := sort.Search(len(folds), func(i int) bool { return entry.Before(folds[i].End) })
		if trade.Exit.Time.After(folds[foldIndex].End) {
			foldPurged[foldIndex] = append(foldPurged[foldIndex], trade)
			purged = append(purged, trade)
			continue
		}
		foldTrades[foldIndex] = append(foldTrades[foldIndex], trade)
	}

	for index := 0; index < cfg.Folds; index++ {
		summary, err := SummarizeRoundTrips(initialEquity, foldTrades[index])
		if err != nil {
			return WalkForwardSummary{}, err
		}
		folds[index].Summary = summary
		folds[index].Purged, err = optionalPurgedSummary(initialEquity, foldPurged[index])
		if err != nil {
			return WalkForwardSummary{}, err
		}
	}
	purgedSummary, err := optionalPurgedSummary(initialEquity, purged)
	if err != nil {
		return WalkForwardSummary{}, err
	}
	return WalkForwardSummary{
		WindowStart:      windowStart,
		WindowEnd:        windowEnd,
		Folds:            folds,
		PartitionVersion: TemporalPartitionVersion,
		Purged:           purgedSummary,
	}, nil
}

func ValidateRoundTrip(trade RoundTrip) error {
	var problems []string
	if !KnownDirection(trade.Direction) {
		problems = append(problems, "direction must be LONG or SHORT")
	}
	if trade.Entry.ExecutedPrice.LessThanOrEqual(decimal.Zero) {
		problems = append(problems, "entry.executed_price must be positive")
	}
	if trade.Exit.ExecutedPrice.LessThanOrEqual(decimal.Zero) {
		problems = append(problems, "exit.executed_price must be positive")
	}
	if trade.Entry.Quantity.LessThanOrEqual(decimal.Zero) {
		problems = append(problems, "entry.quantity must be positive")
	}
	if trade.Exit.Quantity.LessThanOrEqual(decimal.Zero) {
		problems = append(problems, "exit.quantity must be positive")
	}
	if !trade.Entry.Quantity.Equal(trade.Exit.Quantity) {
		problems = append(problems, "entry and exit quantity must match")
	}
	if trade.Fees.IsNegative() {
		problems = append(problems, "fees must be greater than or equal to zero")
	}
	if !trade.NetPnL.Equal(trade.GrossPnL.Sub(trade.Fees)) {
		problems = append(problems, "net_pnl must equal gross_pnl minus fees")
	}
	if len(problems) > 0 {
		return errors.New("round trip validation failed: " + strings.Join(problems, "; "))
	}
	return nil
}

func walkForwardFoldBounds(windowStart, windowEnd time.Time, folds int, index int) (time.Time, time.Time) {
	duration := windowEnd.Sub(windowStart)
	// Quotient/remainder avoids overflowing duration*index for long windows.
	width, remainder := duration/time.Duration(folds), duration%time.Duration(folds)
	offset := func(i int) time.Duration {
		return width*time.Duration(i) + (remainder*time.Duration(i))/time.Duration(folds)
	}
	start := windowStart.Add(offset(index))
	end := windowStart.Add(offset(index + 1))
	if index == folds-1 {
		end = windowEnd
	}
	return start, end
}
