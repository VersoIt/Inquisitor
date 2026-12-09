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
// Modeled fill/cost reconstruction is outside this check.
func verifyHoldingTestLedger(ctx context.Context, w HoldingWindowResult, settings HoldingWalkForwardRequest, interval string) error {
	if w.Test == nil || len(w.TestTrades) != w.Test.Summary.Trades {
		return fmt.Errorf("test ledger count differs from summary")
	}
	duration, err := marketdata.IntervalDuration(interval)
	if err != nil {
		return err
	}
	hold := time.Duration(w.SelectedHolding) * duration
	var trades []backtest.RoundTrip
	net, fees, profit, loss := decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
	wins, losses, breakeven := 0, 0, 0
	var previousExit time.Time
	for _, row := range w.TestTrades {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := row.Trade
		outsideWindow := t.Entry.Time.Before(w.Window.TestStart) || !t.Entry.Time.Before(w.Window.TestEnd) || t.Exit.Time.After(w.Window.TestEnd)
		wrongHorizon := !t.Entry.Time.Equal(t.Entry.Time.UTC().Truncate(duration)) || !t.Exit.Time.Equal(t.Entry.Time.Add(hold))
		if outsideWindow || wrongHorizon || !previousExit.IsZero() && t.Entry.Time.Before(previousExit) {
			return fmt.Errorf("test ledger chronology/holding horizon mismatch")
		}
		if !t.Entry.Quantity.Equal(settings.Quantity) || !t.Exit.Quantity.Equal(settings.Quantity) {
			return fmt.Errorf("test ledger quantity differs from frozen settings")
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
	regimes, err := domain.SummarizeRegimePerformance(ctx, w.TestTrades)
	if err != nil {
		return err
	}
	outliers, err := domain.SummarizeOutlierRobustness(ctx, trades, time.Time{})
	if err != nil {
		return err
	}
	s := w.Test.Summary
	if !s.NetPnL.Equal(net) || !s.TotalFees.Equal(fees) || !s.GrossProfit.Equal(profit) || !s.GrossLoss.Equal(loss) || s.Wins != wins || s.Losses != losses || s.Breakeven != breakeven || !s.FinalEquity.Equal(settings.InitialEquity.Add(net)) {
		return fmt.Errorf("test ledger money/counts differ from summary")
	}
	if settings.SummaryVersion == backtest.FixedSummaryVersion {
		expected, err := backtest.SummarizeRoundTripsFixed(ctx, settings.InitialEquity, trades)
		if err != nil {
			return err
		}
		if !holdingJSONEqual(expected, s) {
			return fmt.Errorf("test ledger fixed summary statistics mismatch")
		}
	}
	if w.Test.Metrics.RegimePerformance == nil || !holdingJSONEqual(regimes, *w.Test.Metrics.RegimePerformance) || w.Test.Metrics.OutlierRobustness == nil || !holdingJSONEqual(outliers, *w.Test.Metrics.OutlierRobustness) {
		return fmt.Errorf("test ledger attribution/outlier claims mismatch")
	}
	hash, err := holdingLedgerHash(ctx, w.TestTrades)
	if err != nil {
		return err
	}
	if hash != w.Test.LedgerSHA256 {
		return fmt.Errorf("test ledger fingerprint mismatch")
	}
	return nil
}
