package research

import (
	"fmt"
	"strings"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func balancedTemporalCounts(total int, counts ...int) bool {
	if total < 0 {
		return false
	}
	for _, n := range counts {
		if n < 0 || n > total {
			return false
		}
		total -= n
	}
	return total == 0
}

func temporalDecimal(field, raw string) (decimal.Decimal, error) {
	if raw == "" || raw != strings.TrimSpace(raw) || len(raw) > 1024 || strings.ContainsAny(raw, "eE") {
		return decimal.Zero, fmt.Errorf("%s requires a bounded fixed-point decimal", field)
	}
	d, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("%s must be a decimal", field)
	}
	return d, nil
}

func validateTemporalShape(m Metrics) []string {
	var problems []string
	if m.PurgedSplitTrades < 0 || m.PurgedSplitTrades > m.Trades || m.WalkForwardPurgedTrades < 0 || m.WalkForwardPurgedTrades > m.Trades {
		problems = append(problems, "purged trade counts must be between zero and total trades")
	}
	fields := []struct{ name, value string }{{"in_sample_fees", m.InSampleFees}, {"out_of_sample_fees", m.OutOfSampleFees}, {"purged_split_net_pnl", m.PurgedSplitNetPnL}, {"purged_split_fees", m.PurgedSplitFees}, {"walk_forward_purged_net_pnl", m.WalkForwardPurgedNetPnL}, {"walk_forward_purged_fees", m.WalkForwardPurgedFees}, {"walk_forward_net_pnl", m.WalkForwardNetPnL}, {"walk_forward_fees", m.WalkForwardFees}}
	if m.TemporalPartitionVersion == "" {
		if m.PurgedSplitTrades != 0 || m.WalkForwardPurgedTrades != 0 {
			problems = append(problems, "purged trades require temporal partition version")
		}
		for _, f := range fields {
			if f.value != "" {
				problems = append(problems, "temporal accounting fields require partition version")
				break
			}
		}
		return problems
	}
	if m.TemporalPartitionVersion != backtest.TemporalPartitionVersion {
		problems = append(problems, "unknown temporal partition version")
	}
	for _, f := range fields {
		if f.value == "" {
			continue
		}
		v, err := temporalDecimal(f.name, f.value)
		if err != nil {
			problems = append(problems, err.Error())
		} else if strings.HasSuffix(f.name, "fees") && v.IsNegative() {
			problems = append(problems, f.name+" must be nonnegative")
		}
	}
	return problems
}

func validateTemporalMetrics(m Metrics) []string {
	problems := validateTemporalShape(m)
	if len(problems) > 0 || m.TemporalPartitionVersion == "" {
		return problems
	}
	total, err := temporalDecimal("net_pnl", m.NetPnL)
	if err != nil {
		return append(problems, err.Error())
	}
	fees, err := temporalDecimal("total_fees", m.TotalFees)
	if err != nil || fees.IsNegative() {
		return append(problems, "temporal accounting requires valid total_fees")
	}
	type partitionPart struct {
		count int
		net   string
		fee   string
	}
	check := func(name string, active bool, parts []partitionPart, purge partitionPart) {
		if !active {
			for _, p := range append(parts, purge) {
				if p.count != 0 || p.net != "" || p.fee != "" {
					problems = append(problems, name+" accounting supplied without its partition")
					break
				}
			}
			return
		}
		counts := []int{purge.count}
		for _, p := range parts {
			counts = append(counts, p.count)
		}
		if !balancedTemporalCounts(m.Trades, counts...) {
			problems = append(problems, name+" eligible/purged counts must balance")
		}
		if purge.count > 0 {
			parts = append(parts, purge)
		} else if purge.net != "" || purge.fee != "" {
			problems = append(problems, name+" empty purge must not carry monetary values")
		}
		sum, feeSum := decimal.Zero, decimal.Zero
		for _, p := range parts {
			v, e1 := temporalDecimal(name+" net_pnl", p.net)
			f, e2 := temporalDecimal(name+" fees", p.fee)
			if e1 != nil || e2 != nil || f.IsNegative() {
				problems = append(problems, name+" monetary accounting is incomplete or invalid")
				return
			}
			if p.count == 0 && (!v.IsZero() || !f.IsZero()) {
				problems = append(problems, name+" empty partition has nonzero money")
			}
			sum = sum.Add(v)
			feeSum = feeSum.Add(f)
		}
		if !sum.Equal(total) || !feeSum.Equal(fees) {
			problems = append(problems, name+" PnL/fees do not reconcile with complete ledger")
		}
	}
	check("split", m.OutOfSample, []partitionPart{
		{m.InSampleTrades, m.InSampleNetPnL, m.InSampleFees},
		{m.OutOfSampleTrades, m.OutOfSampleNetPnL, m.OutOfSampleFees},
	}, partitionPart{m.PurgedSplitTrades, m.PurgedSplitNetPnL, m.PurgedSplitFees})
	check("walk_forward", m.WalkForwardFolds > 0, []partitionPart{
		{m.WalkForwardTrades, m.WalkForwardNetPnL, m.WalkForwardFees},
	}, partitionPart{m.WalkForwardPurgedTrades, m.WalkForwardPurgedNetPnL, m.WalkForwardPurgedFees})
	return problems
}
