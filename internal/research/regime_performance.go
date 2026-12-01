package research

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/shopspring/decimal"
)

const RegimePerformanceVersion = "entry-regime-net-v1"

// RegimeTrade binds an outcome to the regime observed when its entry was chosen,
// not the regime at exit or a classification reconstructed from future prices.
type RegimeTrade struct {
	Trade       backtest.RoundTrip
	EntryRegime regime.Regime
}

type RegimePerformance struct {
	Version string         `json:"version"`
	Groups  []RegimeResult `json:"groups"`
}

type RegimeResult struct {
	Regime      regime.Regime `json:"regime"`
	Trades      int           `json:"trades"`
	Wins        int           `json:"wins"`
	Losses      int           `json:"losses"`
	Breakeven   int           `json:"breakeven"`
	GrossProfit string        `json:"gross_profit"`
	GrossLoss   string        `json:"gross_loss"`
	NetPnL      string        `json:"net_pnl"`
	TotalFees   string        `json:"total_fees"`
}

type RegimeStatistics struct {
	ExpectancyQuote     decimal.Decimal
	WinRatePct          decimal.Decimal
	ProfitFactor        decimal.Decimal
	ProfitFactorDefined bool
}

// Statistics uses explicit precision, independent of global decimal settings.
// GrossProfit/GrossLoss classify net-after-cost trades, as in backtest.Summary.
func (g RegimeResult) Statistics() (RegimeStatistics, error) {
	money, err := regimeResultMoney(g)
	if err != nil {
		return RegimeStatistics{}, err
	}
	count := decimal.NewFromInt(int64(g.Trades))
	s := RegimeStatistics{
		ExpectancyQuote:     money.net.DivRound(count, 32),
		WinRatePct:          decimal.NewFromInt(int64(g.Wins)).Mul(decimal.NewFromInt(100)).DivRound(count, 32),
		ProfitFactorDefined: money.loss.IsPositive(),
	}
	if s.ProfitFactorDefined {
		s.ProfitFactor = money.profit.DivRound(money.loss, 32)
	}
	return s, nil
}

type regimeMoney struct{ net, fees, profit, loss decimal.Decimal }

func SummarizeRegimePerformance(ctx context.Context, trades []RegimeTrade) (RegimePerformance, error) {
	if err := ctx.Err(); err != nil {
		return RegimePerformance{}, err
	}
	if len(trades) > backtest.MaxTemporalPartitionTrades {
		return RegimePerformance{}, fmt.Errorf("regime performance trade count exceeds safety limit")
	}
	type accumulator struct {
		result RegimeResult
		money  regimeMoney
	}
	groups := make(map[regime.Regime]*accumulator)
	for i, sample := range trades {
		if err := ctx.Err(); err != nil {
			return RegimePerformance{}, err
		}
		if !regime.KnownRegime(sample.EntryRegime) {
			return RegimePerformance{}, fmt.Errorf("trade[%d] requires a known entry regime", i)
		}
		t := sample.Trade
		// Check scale before arithmetic or String, which could otherwise allocate
		// arbitrarily large numbers for a malicious decimal exponent.
		for _, v := range []decimal.Decimal{t.Entry.ExecutedPrice, t.Exit.ExecutedPrice, t.Entry.Quantity, t.Exit.Quantity, t.GrossPnL, t.NetPnL, t.Fees} {
			if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
				return RegimePerformance{}, fmt.Errorf("trade[%d] numeric bounds exceeded", i)
			}
		}
		if err := backtest.ValidateRoundTrip(t); err != nil {
			return RegimePerformance{}, fmt.Errorf("trade[%d]: %w", i, err)
		}
		if t.Entry.Time.IsZero() || t.Exit.Time.IsZero() || t.Exit.Time.Before(t.Entry.Time) {
			return RegimePerformance{}, fmt.Errorf("trade[%d] has invalid entry/exit chronology", i)
		}
		g := groups[sample.EntryRegime]
		if g == nil {
			g = &accumulator{result: RegimeResult{Regime: sample.EntryRegime}}
			groups[sample.EntryRegime] = g
		}
		g.result.Trades++
		g.money.net = g.money.net.Add(t.NetPnL)
		g.money.fees = g.money.fees.Add(t.Fees)
		switch t.NetPnL.Sign() {
		case 1:
			g.result.Wins++
			g.money.profit = g.money.profit.Add(t.NetPnL)
		case -1:
			g.result.Losses++
			g.money.loss = g.money.loss.Add(t.NetPnL.Abs())
		default:
			g.result.Breakeven++
		}
	}
	if err := ctx.Err(); err != nil {
		return RegimePerformance{}, err
	}
	result := RegimePerformance{Version: RegimePerformanceVersion, Groups: make([]RegimeResult, 0, len(groups))}
	for _, g := range groups {
		g.result.NetPnL, g.result.TotalFees = g.money.net.String(), g.money.fees.String()
		g.result.GrossProfit, g.result.GrossLoss = g.money.profit.String(), g.money.loss.String()
		result.Groups = append(result.Groups, g.result)
	}
	slices.SortFunc(result.Groups, func(a, b RegimeResult) int {
		return cmp.Compare(a.Regime, b.Regime)
	})
	return result, nil
}

func regimeResultMoney(g RegimeResult) (regimeMoney, error) {
	if !regime.KnownRegime(g.Regime) || g.Trades <= 0 || g.Trades > backtest.MaxTemporalPartitionTrades || !balancedTemporalCounts(g.Trades, g.Wins, g.Losses, g.Breakeven) {
		return regimeMoney{}, fmt.Errorf("regime trade/outcome counts or regime are invalid")
	}
	var m regimeMoney
	for i, item := range []struct {
		raw    string
		target *decimal.Decimal
	}{
		{g.NetPnL, &m.net}, {g.TotalFees, &m.fees}, {g.GrossProfit, &m.profit}, {g.GrossLoss, &m.loss},
	} {
		v, err := fixedPointMetricDecimal("regime money", item.raw)
		if err != nil || i > 0 && v.IsNegative() {
			return regimeMoney{}, fmt.Errorf("regime monetary accounting is incomplete or invalid")
		}
		*item.target = v
	}
	if !m.net.Equal(m.profit.Sub(m.loss)) || (g.Wins > 0) != m.profit.IsPositive() || (g.Losses > 0) != m.loss.IsPositive() {
		return regimeMoney{}, fmt.Errorf("regime winning/losing outcomes do not reconcile with PnL")
	}
	return m, nil
}

func cloneRegimePerformance(p *RegimePerformance) *RegimePerformance {
	if p == nil {
		return nil
	}
	return &RegimePerformance{Version: p.Version, Groups: slices.Clone(p.Groups)}
}

func hasRegimePerformance(m Metrics) bool {
	return m.Trades > 0 && m.RegimeAnalysisIncluded && m.RegimePerformance != nil && m.RegimePerformance.Version == RegimePerformanceVersion && len(m.RegimePerformance.Groups) > 0
}

func validateRegimePerformance(m Metrics) []string {
	p := m.RegimePerformance
	if p == nil {
		return nil // Legacy evidence remains readable, not authoritative.
	}
	if p.Version != RegimePerformanceVersion || len(p.Groups) > 7 || m.Trades < 0 || m.Trades > backtest.MaxTemporalPartitionTrades {
		return []string{"unsupported regime performance version or group count"}
	}
	remaining := m.Trades
	var previous regime.Regime
	net, fees, profit, loss := decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
	for _, g := range p.Groups {
		if !regime.KnownRegime(g.Regime) || g.Regime <= previous {
			return []string{"regime groups must be known, unique and canonically sorted"}
		}
		previous = g.Regime
		if g.Trades > remaining {
			return []string{"regime trade/outcome counts do not reconcile"}
		}
		money, err := regimeResultMoney(g)
		if err != nil {
			return []string{err.Error()}
		}
		remaining -= g.Trades
		net, fees, profit, loss = net.Add(money.net), fees.Add(money.fees), profit.Add(money.profit), loss.Add(money.loss)
	}
	if remaining != 0 {
		return []string{"regime groups must cover every evaluated trade"}
	}
	for i, raw := range []string{m.NetPnL, m.TotalFees, m.GrossProfit, m.GrossLoss} {
		v, err := fixedPointMetricDecimal("complete ledger money", raw)
		if err != nil || !v.Equal([]decimal.Decimal{net, fees, profit, loss}[i]) {
			return []string{"regime money does not reconcile with complete ledger"}
		}
	}
	return nil
}
