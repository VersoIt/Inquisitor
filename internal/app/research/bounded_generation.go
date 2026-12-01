package research

import (
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/marketdata/validator"
	"github.com/VersoIt/Inquisitor/internal/regime"
	domain "github.com/VersoIt/Inquisitor/internal/research"
)

const BoundedWindowVersion = "closed-window-generation-v1"

func validateBoundedWindow(run domain.Run, interval string, holding int) error {
	d, err := marketdata.IntervalDuration(interval)
	if err != nil {
		return err
	}
	span := run.WindowEnd.Sub(run.WindowStart)
	if span <= 0 || !run.WindowStart.Add(span).Equal(run.WindowEnd) || !run.WindowStart.Equal(run.WindowStart.UTC().Truncate(d)) || !run.WindowEnd.Equal(run.WindowEnd.UTC().Truncate(d)) {
		return fmt.Errorf("bounded generation requires supported aligned window bounds")
	}
	bars := span / d
	if bars > domain.MaxHoldingWalkForwardBars || holding < 1 || int64(holding) > int64(bars) {
		return fmt.Errorf("bounded generation holding/window exceeds supported bounds")
	}
	return nil
}

func validateBoundedStates(run domain.Run, series []stateSeries) error {
	for _, item := range series {
		d, err := marketdata.IntervalDuration(item.Interval)
		if err != nil {
			return err
		}
		var previous time.Time
		for _, state := range item.States {
			if err := regime.ValidateState(state); err != nil {
				return err
			}
			if state.Exchange != run.Exchange || state.Category != run.Category || state.Symbol != item.Symbol || state.Interval != item.Interval || state.CloseTime.Before(run.WindowStart) || !state.CloseTime.Before(run.WindowEnd) || !state.OpenTime.Add(d).Equal(state.CloseTime) || !state.CloseTime.Equal(state.CloseTime.UTC().Truncate(d)) || !previous.IsZero() && !state.CloseTime.After(previous) {
				return fmt.Errorf("bounded generation requires unique, aligned, in-window regime states of the requested market")
			}
			previous = state.CloseTime
		}
	}
	return nil
}

func validateBoundedCandles(run domain.Run, item stateSeries, candles []marketdata.Candle, d time.Duration) error {
	want := run.WindowStart
	for _, candle := range candles {
		if err := validator.ValidateCandle(candle); err != nil {
			return err
		}
		if !candle.IsClosed || candle.Exchange != run.Exchange || candle.Category != run.Category || candle.Symbol != item.Symbol || candle.Interval != item.Interval || !candle.OpenTime.Equal(want) || !candle.CloseTime.Equal(want.Add(d)) || candle.CloseTime.After(run.WindowEnd) {
			return fmt.Errorf("bounded generation requires contiguous closed in-window candles of the requested market")
		}
		want = candle.CloseTime
	}
	if !want.Equal(run.WindowEnd) {
		return fmt.Errorf("bounded generation candle window is incomplete")
	}
	return nil
}
