package paper

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

const RiskStressVersion = "paper-closed-stop-risk-stress-v1"

type RiskStressLedger struct {
	Account   AccountLedger
	Positions []OpenPosition
}

type RiskStressReader interface {
	LoadPaperRiskStressLedger(context.Context, AccountLedgerQuery) (RiskStressLedger, error)
}

type RiskStressReport struct {
	Version, ValidationID                                 string
	Revision                                              int64
	AsOf, FirstEntry, LastExit                            time.Time
	Trades                                                int
	InitialEquity, ObservedNetPnL, ObservedFees, MeanNetR decimal.Decimal
	RemovedBestCloseID                                    string `json:",omitempty"`
	Scenarios                                             []RiskScenario
	Limitations                                           []string
}

type RiskScenario struct {
	PriceRiskPct              decimal.Decimal
	ObservedCosts, DoubleFees StressPath
	WithoutBest               *StressPath `json:",omitempty"`
}

type StressPath struct {
	Trades                                          int
	EndingEquity, NetPnL, ReturnPct, MaxDrawdownPct decimal.Decimal
	Exhausted                                       bool
	ExhaustedAtCloseID                              string `json:",omitempty"`
}

type stressTrade struct {
	closeID              string
	pnl, fees, priceRisk decimal.Decimal
}

// CompareRiskStress replays the same realized trade order, not the strategy.
// No path is a policy, an entry authorization, or a profitability forecast.
func CompareRiskStress(ctx context.Context, ledger RiskStressLedger, asOf time.Time) (RiskStressReport, error) {
	if err := ctx.Err(); err != nil {
		return RiskStressReport{}, err
	}
	a := ledger.Account
	snapshot, err := BuildAccountSnapshot(a, asOf)
	if err != nil {
		return RiskStressReport{}, err
	}
	n := a.Inventory
	if n.PendingTickets != 0 || n.UnopenedFills != 0 || n.ActivePositions != 0 || n.Closes != n.Events || n.LegacyTrades != 0 {
		return RiskStressReport{}, fmt.Errorf("risk stress requires settled inventory: pending tickets=%d, unopened fills=%d, active positions=%d, unaccounted closes=%d, legacy trades=%d",
			n.PendingTickets, n.UnopenedFills, n.ActivePositions, n.Closes-n.Events, n.LegacyTrades)
	}
	if len(ledger.Positions) != len(a.Events) {
		return RiskStressReport{}, fmt.Errorf("risk stress requires one original position per equity event")
	}
	if len(a.Events) == 0 {
		return RiskStressReport{}, fmt.Errorf("risk stress requires at least one settled PAPER trade")
	}
	report := RiskStressReport{
		Version: RiskStressVersion, ValidationID: a.Validation.ValidationID, Revision: a.Revision, AsOf: asOf.UTC(),
		InitialEquity: a.Validation.InitialBalance, ObservedNetPnL: snapshot.RealizedEquity.Sub(a.Validation.InitialBalance), Trades: len(a.Events),
		Limitations: []string{
			"offline sensitivity only; not an executable profile, prediction or authorization",
			"fixed share of pre-trade equity allocated to original stop distance; losses can exceed that share",
			"same non-overlapping trades and prices; continuous quantities, no lot rounding, liquidity, leverage or risk-gate replay",
			"drawdown at realized closes only; double fees leaves spread and slippage unchanged",
			"without-best omits the largest positive net R once, not the largest currency profit",
		},
	}
	trades, best, err := stressTrades(ctx, ledger, &report)
	if err != nil {
		return RiskStressReport{}, err
	}
	// Fractions are explicit stress assumptions, independent of runtime config.
	for _, units := range []int64{625, 1250, 2500, 5000, 10000} {
		pct := decimal.New(units, -4)
		fraction := pct.Shift(-2)
		scenario := RiskScenario{PriceRiskPct: pct}
		scenario.ObservedCosts, err = stressPath(ctx, trades, report.InitialEquity, fraction, false, -1)
		if err != nil {
			return RiskStressReport{}, err
		}
		scenario.DoubleFees, err = stressPath(ctx, trades, report.InitialEquity, fraction, true, -1)
		if err != nil {
			return RiskStressReport{}, err
		}
		if best >= 0 && len(trades) > 1 {
			without, err := stressPath(ctx, trades, report.InitialEquity, fraction, false, best)
			if err != nil {
				return RiskStressReport{}, err
			}
			scenario.WithoutBest = &without
		}
		report.Scenarios = append(report.Scenarios, scenario)
	}
	return report, nil
}

func stressTrades(ctx context.Context, ledger RiskStressLedger, report *RiskStressReport) ([]stressTrade, int, error) {
	positions := make(map[string]*OpenPosition, len(ledger.Positions))
	fills := make(map[string]bool, len(ledger.Positions))
	tickets := make(map[string]bool, len(ledger.Positions))
	for i := range ledger.Positions {
		if err := ctx.Err(); err != nil {
			return nil, -1, err
		}
		p := &ledger.Positions[i]
		if err := ValidateOpenPosition(*p); err != nil {
			return nil, -1, err
		}
		if positions[p.PositionID] != nil || fills[p.FillID] || tickets[p.TicketID] || p.ValidationID != report.ValidationID || p.RecordedAt.After(report.AsOf) {
			return nil, -1, fmt.Errorf("duplicate, future or foreign PAPER position")
		}
		positions[p.PositionID] = p
		fills[p.FillID], tickets[p.TicketID] = true, true
	}
	closes := make(map[string]*PositionClose, len(ledger.Account.Closes))
	for i := range ledger.Account.Closes {
		c := &ledger.Account.Closes[i]
		closes[c.CloseID] = c
	}
	var sum decimal.Decimal
	trades := make([]stressTrade, 0, report.Trades)
	best := -1
	for i, e := range orderEquityEvents(ledger.Account.Events) {
		if err := ctx.Err(); err != nil {
			return nil, -1, err
		}
		c := closes[e.CloseID]
		p := positions[e.PositionID]
		if c == nil || p == nil || p.PositionID != c.PositionID || p.FillID != c.EntryFillID || p.TicketID != c.TicketID ||
			p.DecisionID != c.DecisionID || p.IntentID != c.IntentID || p.Exchange != c.Exchange || p.Category != c.Category ||
			p.Symbol != c.Symbol || p.Interval != c.Interval || p.Side != c.Side || !p.OpenedAt.Equal(c.OpenedAt) ||
			!p.Quantity.Equal(c.Quantity) || !p.EntryPrice.Equal(c.EntryPrice) || !p.EntryFee.Equal(c.EntryFee) || p.RecordedAt.After(c.RecordedAt) {
			return nil, -1, fmt.Errorf("position does not match settled trade at sequence %d", e.Sequence)
		}
		if i == 0 {
			report.FirstEntry = p.OpenedAt.UTC()
		} else if p.OpenedAt.Before(report.LastExit) || !e.EquityBefore.IsPositive() {
			return nil, -1, fmt.Errorf("overlapping trades or nonpositive pre-entry balance at sequence %d", e.Sequence)
		}
		report.LastExit = c.ClosedAt.UTC()
		report.ObservedFees = report.ObservedFees.Add(c.Fees)
		trade := stressTrade{c.CloseID, c.NetPnL, c.Fees, p.OpenRisk}
		trades = append(trades, trade)
		sum = sum.Add(stressFloor(trade.pnl, trade.priceRisk))
		if trade.pnl.IsPositive() && (best < 0 || trade.pnl.Mul(trades[best].priceRisk).GreaterThan(trades[best].pnl.Mul(trade.priceRisk))) {
			best = i
		}
	}
	if best >= 0 && len(trades) > 1 {
		report.RemovedBestCloseID = trades[best].closeID
	}
	report.MeanNetR = stressFloor(sum, decimal.NewFromInt(int64(len(trades))))
	return trades, best, nil
}

// Keep compounding bounded and deterministic. Floor signed values to 32
// places, including negative repeating fractions; round drawdown upward.
func stressFloor(n, d decimal.Decimal) decimal.Decimal {
	q, r := n.QuoRem(d, 32)
	if r.IsNegative() {
		q = q.Sub(decimal.New(1, -32))
	}
	return q
}

func stressPath(ctx context.Context, trades []stressTrade, initial, fraction decimal.Decimal, doubleFees bool, skip int) (StressPath, error) {
	path := StressPath{EndingEquity: initial}
	peak := initial
	for i, t := range trades {
		if err := ctx.Err(); err != nil {
			return StressPath{}, err
		}
		if i == skip {
			continue
		}
		pnl := t.pnl
		if doubleFees {
			pnl = pnl.Sub(t.fees)
		}
		change := stressFloor(path.EndingEquity.Mul(fraction).Mul(pnl), t.priceRisk)
		path.EndingEquity = path.EndingEquity.Add(change)
		if path.EndingEquity.Coefficient().BitLen() > 2048 {
			return StressPath{}, fmt.Errorf("risk stress equity exceeds numeric bound")
		}
		path.Trades++
		peak = decimal.Max(peak, path.EndingEquity)
		lossPct := stressFloor(path.EndingEquity.Sub(peak).Shift(2), peak).Neg()
		path.MaxDrawdownPct = decimal.Max(path.MaxDrawdownPct, lossPct)
		if !path.EndingEquity.IsPositive() {
			path.Exhausted = true
			path.ExhaustedAtCloseID = t.closeID
			break
		}
	}
	path.NetPnL = path.EndingEquity.Sub(initial)
	path.ReturnPct = stressFloor(path.NetPnL.Shift(2), initial)
	return path, nil
}
