package research

import (
	"context"
	"fmt"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domain "github.com/VersoIt/Inquisitor/internal/research"
)

// Call only after validating the archive and all trade references. Test periods
// do not overlap, so the total number of marks is bounded by the source series.
func holdingTestBenchmark(ctx context.Context, settings HoldingWalkForwardRequest, archive *domain.HoldingCandleArchive, w HoldingWindowResult) (*backtest.BenchmarkComparison, error) {
	if settings.BenchmarkVersion == "" || w.Test == nil {
		return nil, nil
	}
	if archive == nil {
		return nil, fmt.Errorf("benchmark requires execution candles")
	}
	width, err := marketdata.IntervalDuration(archive.Interval)
	if err != nil {
		return nil, err
	}
	first := int(w.Window.TestStart.Sub(archive.Start) / width)
	last := first + settings.TestBars
	if first < 0 || last <= first || last > len(archive.Candles) || !archive.Candles[first].OpenTime.Equal(w.Window.TestStart) || !archive.Candles[last-1].CloseTime.Equal(w.Window.TestEnd) {
		return nil, fmt.Errorf("benchmark outside archived test period")
	}
	bars := make([]backtest.BenchmarkBar, settings.TestBars)
	for i, bar := range archive.Candles[first:last] {
		bars[i] = backtest.BenchmarkBar{Start: bar.OpenTime, End: bar.CloseTime, Open: bar.Open, Close: bar.Close}
	}
	trades := make([]backtest.RoundTrip, len(w.TestTrades))
	for i, row := range w.TestTrades {
		trades[i] = row.Trade
	}
	comparison, err := backtest.CompareBuyAndHold(ctx, settings.InitialEquity, settings.Quantity, settings.Costs, bars, trades)
	if err != nil {
		return nil, fmt.Errorf("window %d test benchmark: %w", w.Window.Index, err)
	}
	s := w.Test.Summary
	if comparison.Strategy.Trades != s.Trades || !comparison.Strategy.NetPnL.Equal(s.NetPnL) || !comparison.Strategy.TotalFees.Equal(s.TotalFees) {
		return nil, fmt.Errorf("window %d benchmark disagrees with strategy summary", w.Window.Index)
	}
	return &comparison, nil
}
