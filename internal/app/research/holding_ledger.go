package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func holdingLedgerHash(ctx context.Context, rows []domain.RegimeTrade) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte(domain.HoldingWalkForwardVersion + "\n" + BoundedWindowVersion + "\n"))
	encoder := json.NewEncoder(h)
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := encoder.Encode(row); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Reconcile captured rows and, only with a frozen algorithm, derived statistics.
// A frozen execution version also permits reconstruction from captured mids.
func verifyHoldingLedger(ctx context.Context, sample HoldingWalkForwardSample, rows []domain.RegimeTrade, settings HoldingWalkForwardRequest, interval string, holding int) error {
	if len(rows) != sample.Summary.Trades {
		return fmt.Errorf("ledger count differs from summary")
	}
	duration, err := marketdata.IntervalDuration(interval)
	if err != nil {
		return err
	}
	hold := time.Duration(holding) * duration
	var trades []backtest.RoundTrip
	net, fees, profit, loss := decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
	wins, losses, breakeven := 0, 0, 0
	var previousExit time.Time
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := row.Trade
		outsideWindow := t.Entry.Time.Before(sample.Start) || !t.Entry.Time.Before(sample.End) || t.Exit.Time.After(sample.End)
		wrongHorizon := !t.Entry.Time.Equal(t.Entry.Time.UTC().Truncate(duration)) || !t.Exit.Time.Equal(t.Entry.Time.Add(hold))
		if outsideWindow || wrongHorizon || !previousExit.IsZero() && t.Entry.Time.Before(previousExit) {
			return fmt.Errorf("ledger chronology/holding horizon mismatch")
		}
		if !t.Entry.Quantity.Equal(settings.Quantity) || !t.Exit.Quantity.Equal(settings.Quantity) {
			return fmt.Errorf("ledger quantity differs from frozen settings")
		}
		if settings.ExecutionVersion == backtest.FixedExecutionVersion {
			input := backtest.RoundTripInput{
				Direction: t.Direction, EntryTime: t.Entry.Time, ExitTime: t.Exit.Time,
				EntryMidPrice: t.Entry.MidPrice, ExitMidPrice: t.Exit.MidPrice,
				Quantity: settings.Quantity, Costs: settings.Costs,
				EntryLiquidity: backtest.LiquidityTaker, ExitLiquidity: backtest.LiquidityTaker,
			}
			expected, err := backtest.EvaluateRoundTripFixed(ctx, input)
			if err != nil {
				return err
			}
			if !holdingJSONEqual(expected, t) {
				return fmt.Errorf("ledger modeled execution mismatch")
			}
		}
		previousExit = t.Exit.Time
		trades = append(trades, t)
		net, fees = net.Add(t.NetPnL), fees.Add(t.Fees)
		switch t.NetPnL.Sign() {
		case 1:
			wins++
			profit = profit.Add(t.NetPnL)
		case -1:
			losses++
			loss = loss.Sub(t.NetPnL)
		default:
			breakeven++
		}
	}
	// This domain function also verifies executed-price PnL, fee reconciliation,
	// positive quantities and known entry regimes before using the outcomes.
	regimes, err := domain.SummarizeRegimePerformance(ctx, rows)
	if err != nil {
		return err
	}
	outliers, err := domain.SummarizeOutlierRobustness(ctx, trades, time.Time{})
	if err != nil {
		return err
	}
	s := sample.Summary
	if !s.NetPnL.Equal(net) || !s.TotalFees.Equal(fees) || !s.GrossProfit.Equal(profit) || !s.GrossLoss.Equal(loss) || s.Wins != wins || s.Losses != losses || s.Breakeven != breakeven || !s.FinalEquity.Equal(settings.InitialEquity.Add(net)) {
		return fmt.Errorf("ledger money/counts differ from summary")
	}
	if settings.SummaryVersion == backtest.FixedSummaryVersion {
		expected, err := backtest.SummarizeRoundTripsFixed(ctx, settings.InitialEquity, trades)
		if err != nil {
			return err
		}
		if !holdingJSONEqual(expected, s) {
			return fmt.Errorf("ledger fixed summary statistics mismatch")
		}
	}
	if sample.Metrics.TradeActivity != nil {
		activity, err := backtest.AnalyzeTradeActivity(ctx, settings.InitialEquity, sample.Start, sample.End, trades)
		if err != nil {
			return err
		}
		if !holdingJSONEqual(activity, *sample.Metrics.TradeActivity) {
			return fmt.Errorf("ledger trade activity claims mismatch")
		}
	}
	if sample.Metrics.RegimePerformance == nil || !holdingJSONEqual(regimes, *sample.Metrics.RegimePerformance) || sample.Metrics.OutlierRobustness == nil || !holdingJSONEqual(outliers, *sample.Metrics.OutlierRobustness) {
		return fmt.Errorf("ledger attribution/outlier claims mismatch")
	}
	hash, err := holdingLedgerHash(ctx, rows)
	if err != nil {
		return err
	}
	if hash != sample.LedgerSHA256 {
		return fmt.Errorf("ledger fingerprint mismatch")
	}
	return nil
}
