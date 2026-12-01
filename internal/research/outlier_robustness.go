package research

import (
	"context"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

const OutlierRobustnessVersion = "remove-best-net-v1"

type OutlierRobustness struct {
	Version     string         `json:"version"`
	Full        OutlierSample  `json:"full"`
	OutOfSample *OutlierSample `json:"out_of_sample,omitempty"`
}

type OutlierSample struct {
	Trades     int    `json:"trades"`
	NetPnL     string `json:"net_pnl"`
	TotalFees  string `json:"total_fees"`
	BestNetPnL string `json:"best_net_pnl,omitempty"`
	BestFees   string `json:"best_fees,omitempty"`
}

type OutlierRemainder struct {
	Trades            int
	NetPnL, TotalFees decimal.Decimal
}

// WithoutBest removes one complete net outcome, never deducting its fees twice.
// This is a fixed-ledger diagnostic, not a counterfactual execution replay.
func (s OutlierSample) WithoutBest() (OutlierRemainder, error) {
	if s.Trades < 0 || s.Trades > backtest.MaxTemporalPartitionTrades {
		return OutlierRemainder{}, fmt.Errorf("outlier trade count is outside supported bounds")
	}
	net, err := fixedPointMetricDecimal("outlier net PnL", s.NetPnL)
	if err != nil {
		return OutlierRemainder{}, err
	}
	fees, err := fixedPointMetricDecimal("outlier fees", s.TotalFees)
	if err != nil || fees.IsNegative() {
		return OutlierRemainder{}, fmt.Errorf("outlier total fees are invalid")
	}
	if s.Trades == 0 {
		if !net.IsZero() || !fees.IsZero() || s.BestNetPnL != "" || s.BestFees != "" {
			return OutlierRemainder{}, fmt.Errorf("empty outlier sample cannot carry money or a best trade")
		}
		return OutlierRemainder{}, nil
	}
	best, err := fixedPointMetricDecimal("best trade net PnL", s.BestNetPnL)
	if err != nil {
		return OutlierRemainder{}, err
	}
	bestFees, err := fixedPointMetricDecimal("best trade fees", s.BestFees)
	if err != nil || bestFees.IsNegative() || bestFees.GreaterThan(fees) {
		return OutlierRemainder{}, fmt.Errorf("best trade fees exceed sample fees or are invalid")
	}
	if best.Mul(decimal.NewFromInt(int64(s.Trades))).LessThan(net) || s.Trades == 1 && (!best.Equal(net) || !bestFees.Equal(fees)) {
		return OutlierRemainder{}, fmt.Errorf("best trade cannot reconcile with sample outcomes")
	}
	return OutlierRemainder{Trades: s.Trades - 1, NetPnL: net.Sub(best), TotalFees: fees.Sub(bestFees)}, nil
}

type outlierAccumulator struct {
	trades                    int
	net, fees, best, bestFees decimal.Decimal
}

func (a *outlierAccumulator) add(t backtest.RoundTrip) {
	// Equal net outcomes remove the higher-fee trade, making the monetary
	// diagnostic deterministic without inventing a missing trade identity.
	if a.trades == 0 || t.NetPnL.GreaterThan(a.best) || t.NetPnL.Equal(a.best) && t.Fees.GreaterThan(a.bestFees) {
		a.best, a.bestFees = t.NetPnL, t.Fees
	}
	a.trades++
	a.net, a.fees = a.net.Add(t.NetPnL), a.fees.Add(t.Fees)
}

func (a outlierAccumulator) sample() OutlierSample {
	s := OutlierSample{Trades: a.trades, NetPnL: a.net.String(), TotalFees: a.fees.String()}
	if a.trades > 0 {
		s.BestNetPnL, s.BestFees = a.best.String(), a.bestFees.String()
	}
	return s
}

func SummarizeOutlierRobustness(ctx context.Context, trades []backtest.RoundTrip, outOfSampleStart time.Time) (OutlierRobustness, error) {
	if err := ctx.Err(); err != nil {
		return OutlierRobustness{}, err
	}
	if len(trades) > backtest.MaxTemporalPartitionTrades {
		return OutlierRobustness{}, fmt.Errorf("outlier ledger exceeds safety limit")
	}
	var full, oos outlierAccumulator
	for i, t := range trades {
		if err := ctx.Err(); err != nil {
			return OutlierRobustness{}, err
		}
		if err := validateOutcomeTrade(t); err != nil {
			return OutlierRobustness{}, fmt.Errorf("outlier trade[%d]: %w", i, err)
		}
		full.add(t)
		if !outOfSampleStart.IsZero() && !t.Entry.Time.Before(outOfSampleStart) {
			oos.add(t)
		}
	}
	if err := ctx.Err(); err != nil {
		return OutlierRobustness{}, err
	}
	p := OutlierRobustness{Version: OutlierRobustnessVersion, Full: full.sample()}
	if !outOfSampleStart.IsZero() {
		s := oos.sample()
		p.OutOfSample = &s
	}
	return p, nil
}

func cloneOutlierRobustness(p *OutlierRobustness) *OutlierRobustness {
	if p == nil {
		return nil
	}
	copy := *p
	if p.OutOfSample != nil {
		s := *p.OutOfSample
		copy.OutOfSample = &s
	}
	return &copy
}

func validateOutlierRobustness(m Metrics) []string {
	p := m.OutlierRobustness
	if p == nil {
		return nil
	}
	if p.Version != OutlierRobustnessVersion || (p.OutOfSample != nil) != m.OutOfSample {
		return []string{"outlier version or OOS scope is invalid"}
	}
	check := func(s OutlierSample, n int, rawNet, rawFees string) error {
		if _, err := s.WithoutBest(); err != nil {
			return err
		}
		net, e1 := fixedPointMetricDecimal("ledger net PnL", rawNet)
		fees, e2 := fixedPointMetricDecimal("ledger fees", rawFees)
		if e1 != nil || e2 != nil || s.Trades != n || !decimal.RequireFromString(s.NetPnL).Equal(net) || !decimal.RequireFromString(s.TotalFees).Equal(fees) {
			return fmt.Errorf("outlier sample does not reconcile with evaluated ledger")
		}
		return nil
	}
	if err := check(p.Full, m.Trades, m.NetPnL, m.TotalFees); err != nil {
		return []string{err.Error()}
	}
	if p.OutOfSample != nil {
		if m.TemporalPartitionVersion != backtest.TemporalPartitionVersion {
			return []string{"outlier OOS evidence requires current temporal partition"}
		}
		if err := check(*p.OutOfSample, m.OutOfSampleTrades, m.OutOfSampleNetPnL, m.OutOfSampleFees); err != nil {
			return []string{err.Error()}
		}
		oos := p.OutOfSample
		if oos.Trades > p.Full.Trades || decimal.RequireFromString(oos.TotalFees).GreaterThan(decimal.RequireFromString(p.Full.TotalFees)) {
			return []string{"outlier OOS sample exceeds complete ledger"}
		}
		if oos.Trades > 0 {
			best, oosBest := decimal.RequireFromString(p.Full.BestNetPnL), decimal.RequireFromString(oos.BestNetPnL)
			if oosBest.GreaterThan(best) || oosBest.Equal(best) && decimal.RequireFromString(oos.BestFees).GreaterThan(decimal.RequireFromString(p.Full.BestFees)) {
				return []string{"outlier OOS best outcome exceeds full-ledger best"}
			}
		}
	}
	return nil
}

func outlierGateChecks(m Metrics, requireOOS bool) ([]ResultGateCheck, error) {
	p := m.OutlierRobustness
	if p == nil || requireOOS && p.OutOfSample == nil {
		return []ResultGateCheck{{Name: "outlier_evidence", Threshold: OutlierRobustnessVersion, Reason: "gate_outlier_evidence_missing"}}, nil
	}
	var checks []ResultGateCheck
	add := func(name string, s OutlierSample) error {
		r, err := s.WithoutBest()
		if err != nil {
			return err
		}
		pass := r.Trades > 0 && r.NetPnL.IsPositive()
		checks = append(checks, ResultGateCheck{Name: "outlier_" + name, Passed: pass, Observed: fmt.Sprintf("remaining_trades=%d,net_pnl=%s", r.Trades, r.NetPnL), Threshold: "remaining_trades>0,net_pnl>0", Reason: reasonIf(!pass, "gate_single_trade_dependency:"+name)})
		return nil
	}
	if err := add("full", p.Full); err != nil {
		return nil, err
	}
	if requireOOS {
		if err := add("out_of_sample", *p.OutOfSample); err != nil {
			return nil, err
		}
	}
	return checks, nil
}
