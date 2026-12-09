package research

import (
	"context"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domain "github.com/VersoIt/Inquisitor/internal/research"
)

func (s *Service) captureHoldingCandles(ctx context.Context, run domain.Run) (*domain.HoldingCandleArchive, error) {
	if s.candles == nil {
		return nil, fmt.Errorf("candle archive requires candle repository")
	}
	duration, err := marketdata.IntervalDuration(run.Intervals[0])
	if err != nil {
		return nil, err
	}
	rows, err := s.candles.ListCandles(ctx, marketdata.CandleQuery{Exchange: run.Exchange, Category: run.Category, Symbol: run.Symbols[0], Interval: run.Intervals[0], Start: run.WindowStart, End: run.WindowEnd, Limit: int(run.WindowEnd.Sub(run.WindowStart) / duration)})
	if err != nil {
		return nil, fmt.Errorf("capture execution candles: %w", err)
	}
	a, err := domain.NewHoldingCandleArchive(ctx, run, rows)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// Callers validate the complete archive once before checking any sample rows.
func verifyHoldingCandleReferences(ctx context.Context, a *domain.HoldingCandleArchive, rows []domain.RegimeTrade) error {
	if a == nil {
		return nil
	}
	duration, err := marketdata.IntervalDuration(a.Interval)
	if err != nil {
		return err
	}
	candleAt := func(at time.Time) (marketdata.Candle, error) {
		if at.Before(a.Start) || !at.Before(a.End) {
			return marketdata.Candle{}, fmt.Errorf("trade reference outside candle archive")
		}
		span := at.Sub(a.Start)
		index := int(span / duration)
		if span%duration != 0 || index < 0 || index >= len(a.Candles) {
			return marketdata.Candle{}, fmt.Errorf("trade reference not aligned to candle archive")
		}
		return a.Candles[index], nil
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := row.Trade
		entry, err := candleAt(t.Entry.Time)
		if err != nil {
			return err
		}
		exit, err := candleAt(t.Exit.Time.Add(-duration))
		if err != nil {
			return err
		}
		if !t.Exit.Time.Equal(exit.CloseTime) || !t.Entry.MidPrice.Equal(entry.Open) || !t.Exit.MidPrice.Equal(exit.Close) {
			return fmt.Errorf("trade reference price differs from candle archive")
		}
	}
	return ctx.Err()
}

func verifyHoldingReportCandleReferences(ctx context.Context, r HoldingWalkForwardResult) (int, error) {
	if r.Settings.CandleArchiveVersion == "" {
		if r.CandleArchive != nil {
			return 0, fmt.Errorf("candle archive present without frozen version")
		}
		return 0, nil
	}
	if r.CandleArchive == nil {
		return 0, fmt.Errorf("declared candle archive missing")
	}
	if err := domain.ValidateHoldingCandleArchive(ctx, *r.CandleArchive, r.SourceRun); err != nil {
		return 0, err
	}
	count := 0
	for _, w := range r.Windows {
		for _, c := range w.Training {
			if c.Ledger == nil {
				return 0, fmt.Errorf("train ledger missing for candle reference check")
			}
			if err := verifyHoldingCandleReferences(ctx, r.CandleArchive, c.Ledger.Rows); err != nil {
				return 0, fmt.Errorf("window %d train holding %d candle references: %w", w.Window.Index, c.HoldingCandles, err)
			}
			count += len(c.Ledger.Rows)
		}
		if err := verifyHoldingCandleReferences(ctx, r.CandleArchive, w.TestTrades); err != nil {
			return 0, fmt.Errorf("window %d test candle references: %w", w.Window.Index, err)
		}
		count += len(w.TestTrades)
	}
	return count, ctx.Err()
}
