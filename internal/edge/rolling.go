// Package edge evaluates realized performance, never permissions to trade.
package edge

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

type Policy struct {
	Days            int             `json:"days"`
	MinTrades       int             `json:"min_trades"`
	MinProfitFactor decimal.Decimal `json:"min_profit_factor"`
	MaxDrawdownPct  decimal.Decimal `json:"max_drawdown_pct"`
}

type Close struct {
	At     time.Time
	NetPnL decimal.Decimal
}

type Baseline struct {
	Trades          int             `json:"trades"`
	ProfitFactor    decimal.Decimal `json:"profit_factor"`
	WinRatePct      decimal.Decimal `json:"win_rate_pct"`
	ExpectancyQuote decimal.Decimal `json:"expectancy_quote"`
	MaxDrawdownPct  decimal.Decimal `json:"max_drawdown_pct"`
}

type Window struct {
	Days                 int              `json:"days"`
	Start                time.Time        `json:"start"`
	Trades               int              `json:"trades"`
	NetPnL               decimal.Decimal  `json:"net_pnl"`
	ProfitFactor         *decimal.Decimal `json:"profit_factor"`
	WinRatePct           *decimal.Decimal `json:"win_rate_pct"`
	ExpectancyQuote      *decimal.Decimal `json:"expectancy_quote"`
	MaxDrawdownPct       decimal.Decimal  `json:"max_drawdown_pct"`
	LosingStreak         int              `json:"losing_streak"`
	ProfitFactorDelta    *decimal.Decimal `json:"profit_factor_delta"`
	ExpectancyDeltaQuote *decimal.Decimal `json:"expectancy_delta_quote"`
	WinRateDeltaPP       *decimal.Decimal `json:"win_rate_delta_pp"`
	DrawdownDeltaPP      *decimal.Decimal `json:"drawdown_delta_pp"`
	Status               string           `json:"status"`
	Reasons              []string         `json:"reasons"`
}

func bounded(values ...decimal.Decimal) bool {
	for _, v := range values {
		if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
			return false
		}
	}
	return true
}

func (p Policy) Validate() error {
	if p.Days < 1 || p.Days > 365 || p.MinTrades < 1 || !bounded(p.MinProfitFactor, p.MaxDrawdownPct) || !p.MinProfitFactor.IsPositive() || !p.MaxDrawdownPct.IsPositive() || p.MaxDrawdownPct.GreaterThan(decimal.NewFromInt(100)) {
		return fmt.Errorf("invalid rolling performance policy")
	}
	return nil
}

// Evaluate expects the full reconciled validation history, in ledger order.
// Every window starts at the last realized balance before its inclusive cutoff.
func Evaluate(ctx context.Context, policy Policy, base *Baseline, initial decimal.Decimal, started, asOf time.Time, closes []Close) ([]Window, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	if !bounded(initial) || !initial.IsPositive() || asOf.IsZero() || started.After(asOf) || len(closes) > 100000 {
		return nil, fmt.Errorf("invalid observation scope")
	}
	if base != nil && (base.Trades <= 0 || !bounded(base.ProfitFactor, base.ExpectancyQuote, base.WinRatePct, base.MaxDrawdownPct) || base.ProfitFactor.IsNegative() || base.MaxDrawdownPct.IsNegative() || base.WinRatePct.IsNegative() || base.WinRatePct.GreaterThan(decimal.NewFromInt(100))) {
		return nil, fmt.Errorf("invalid baseline")
	}
	prev := started
	for _, c := range closes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if started.IsZero() || c.At.Before(prev) || c.At.After(asOf) || !bounded(c.NetPnL) {
			return nil, fmt.Errorf("invalid close chronology or amount")
		}
		prev = c.At
	}
	periods := []int{7, 30, 90}
	if !slices.Contains(periods, policy.Days) {
		periods = append(periods, policy.Days)
	}
	var windows []Window
	for _, days := range periods {
		w, err := measure(ctx, days, policy, base, initial, started, asOf.UTC(), closes)
		if err != nil {
			return nil, err
		}
		windows = append(windows, w)
	}
	return windows, nil
}

func ptr(v decimal.Decimal) *decimal.Decimal { return &v }

func measure(ctx context.Context, days int, p Policy, b *Baseline, balance decimal.Decimal, started, asOf time.Time, closes []Close) (Window, error) {
	start := asOf.AddDate(0, 0, -days)
	w := Window{Days: days, Start: start, Status: "NO_ALERT", Reasons: []string{}}
	peak, profit, loss := balance, decimal.Zero, decimal.Zero
	wins := 0
	hundred := decimal.NewFromInt(100)
	breach := false
	for _, c := range closes {
		if err := ctx.Err(); err != nil {
			return Window{}, err
		}
		balance = balance.Add(c.NetPnL)
		if balance.IsNegative() {
			return Window{}, fmt.Errorf("negative paper equity")
		}
		if c.At.Before(start) {
			peak = balance
			continue
		}
		w.Trades++
		if c.NetPnL.IsNegative() {
			loss = loss.Sub(c.NetPnL)
			w.LosingStreak++
		} else {
			w.LosingStreak = 0
			if c.NetPnL.IsPositive() {
				wins++
				profit = profit.Add(c.NetPnL)
			}
		}
		if balance.GreaterThan(peak) {
			peak = balance
		}
		if !peak.IsPositive() {
			return Window{}, fmt.Errorf("nonpositive window starting balance")
		}
		fall := peak.Sub(balance).Mul(hundred)
		breach = breach || fall.GreaterThan(peak.Mul(p.MaxDrawdownPct))
		w.MaxDrawdownPct = decimal.Max(w.MaxDrawdownPct, fall.DivRound(peak, 32))
	}
	w.NetPnL = profit.Sub(loss)
	if w.Trades > 0 {
		n := decimal.NewFromInt(int64(w.Trades))
		w.ExpectancyQuote = ptr(w.NetPnL.DivRound(n, 32))
		w.WinRatePct = ptr(decimal.NewFromInt(int64(wins)).Mul(hundred).DivRound(n, 32))
		if loss.IsPositive() {
			w.ProfitFactor = ptr(profit.DivRound(loss, 32))
		}
		if b != nil {
			if w.ProfitFactor != nil {
				w.ProfitFactorDelta = ptr(w.ProfitFactor.Sub(b.ProfitFactor))
			}
			w.ExpectancyDeltaQuote = ptr(w.ExpectancyQuote.Sub(b.ExpectancyQuote))
			w.WinRateDeltaPP = ptr(w.WinRatePct.Sub(b.WinRatePct))
			w.DrawdownDeltaPP = ptr(w.MaxDrawdownPct.Sub(b.MaxDrawdownPct))
		}
	}
	if b == nil || b.Trades < p.MinTrades {
		w.Reasons = append(w.Reasons, "baseline_insufficient")
	}
	if started.IsZero() || started.After(start) {
		w.Reasons = append(w.Reasons, "partial_window")
	}
	if w.Trades < p.MinTrades {
		w.Reasons = append(w.Reasons, "sample_too_small")
	}
	if w.ProfitFactor == nil {
		w.Reasons = append(w.Reasons, "profit_factor_undefined")
	}
	if len(w.Reasons) > 0 {
		w.Status = "INSUFFICIENT_DATA"
	}
	if loss.IsPositive() && profit.LessThan(loss.Mul(p.MinProfitFactor)) {
		w.Status = "WARNING"
		w.Reasons = append(w.Reasons, "profit_factor_below_floor")
	}
	if breach {
		w.Status = "WARNING"
		w.Reasons = append(w.Reasons, "drawdown_above_limit")
	}
	if err := ctx.Err(); err != nil {
		return Window{}, err
	}
	return w, nil
}
