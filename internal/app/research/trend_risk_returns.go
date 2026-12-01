package research

import (
	"context"
	"fmt"

	domain "github.com/VersoIt/Inquisitor/internal/research"
)

func trendRiskSamples(ctx context.Context, p TrendExperimentPeriod) ([]domain.RiskAdjustedTrade, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(p.Trades) > domain.MaxRiskReturnTrades {
		return nil, fmt.Errorf("trend risk ledger exceeds safety limit")
	}
	samples := make([]domain.RiskAdjustedTrade, 0, len(p.Trades))
	for i, row := range p.Trades {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if row.InitialRisk == nil || !row.InitialRisk.StopLoss.Equal(row.Stop) || !row.InitialRisk.EntryAt.Equal(row.SignalTime) {
			return nil, fmt.Errorf("trend trade %d lacks matching captured initial risk", i)
		}
		samples = append(samples, domain.RiskAdjustedTrade{Risk: *row.InitialRisk, Trade: row.Trade})
	}
	return samples, nil
}

func validateTrendRiskReturns(ctx context.Context, p TrendExperimentPeriod) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(p.Trades) > domain.MaxRiskReturnTrades {
		return fmt.Errorf("trend risk ledger exceeds safety limit")
	}
	if p.RiskReturns == nil {
		for _, row := range p.Trades {
			if err := ctx.Err(); err != nil {
				return err
			}
			if row.InitialRisk != nil {
				return fmt.Errorf("captured trend risk has no matching summary")
			}
		}
		return nil // Legacy artifacts are readable, but receive no fabricated R evidence.
	}
	samples, err := trendRiskSamples(ctx, p)
	if err != nil {
		return err
	}
	if err := domain.ValidateRiskReturnSummary(ctx, *p.RiskReturns, samples); err != nil {
		return err
	}
	if p.RiskReturns.Trades != p.Summary.Trades || !p.RiskReturns.NetPnL.Equal(p.Summary.NetPnL) {
		return fmt.Errorf("trend R summary differs from monetary trade ledger")
	}
	return nil
}
