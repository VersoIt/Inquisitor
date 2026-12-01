package research_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/shopspring/decimal"
)

type uncheckedCandles struct {
	marketdata.CandleRepository
	rows []marketdata.Candle
}

func (r uncheckedCandles) ListCandles(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error) {
	return r.rows, nil
}

type uncheckedRegimes struct {
	regime.Repository
	rows []regime.State
}

func (r uncheckedRegimes) ListStates(context.Context, regime.StateQuery) ([]regime.State, error) {
	return r.rows, nil
}

func TestBoundedGenerationRejectsDuplicateFutureAndMixedSources(t *testing.T) {
	for _, tc := range []struct {
		name         string
		candleChange func([]marketdata.Candle) []marketdata.Candle
		stateChange  func([]regime.State) []regime.State
	}{
		{"missing candle", func(v []marketdata.Candle) []marketdata.Candle { return v[1:] }, nil},
		{"duplicate candle", func(v []marketdata.Candle) []marketdata.Candle { return append(v, v[0]) }, nil},
		{"future candle", func(v []marketdata.Candle) []marketdata.Candle {
			c := v[len(v)-1]
			c.OpenTime, c.CloseTime = c.CloseTime, c.CloseTime.Add(time.Minute)
			return append(v, c)
		}, nil},
		{"unclosed candle", func(v []marketdata.Candle) []marketdata.Candle { v[0].IsClosed = false; return v }, nil},
		{"mixed candle market", func(v []marketdata.Candle) []marketdata.Candle { v[0].Symbol = "ETHUSDT"; return v }, nil},
		{"duplicate state", nil, func(v []regime.State) []regime.State { return append(v, v[0]) }},
		{"mixed state market", nil, func(v []regime.State) []regime.State { v[0].Symbol = "ETHUSDT"; return v }},
		{"future state", nil, func(v []regime.State) []regime.State {
			v[len(v)-1].CloseTime = v[len(v)-1].CloseTime.Add(time.Minute)
			return v
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHoldingFixture(t)
			candles, states := f.candles.candles, f.regimes.statesByKey["BTCUSDT|1"]
			if tc.candleChange != nil {
				candles = tc.candleChange(candles)
			}
			if tc.stateChange != nil {
				states = tc.stateChange(states)
			}
			h := singleMarketHypothesisRecord(t, f.run.PlannedAt.Add(-time.Hour))
			s := app.NewService(&fakeHypothesisRepository{records: []hypothesis.Record{h}}, nil, app.WithRegimeRepository(uncheckedRegimes{Repository: f.regimes, rows: states}), app.WithCandleRepository(uncheckedCandles{CandleRepository: f.candles, rows: candles}), app.WithFeatureAssembler(f.features))
			got, err := s.GenerateRuleTrades(context.Background(), app.TradeGenerationRequest{Run: f.run, CloseWithinWindow: true, HoldingPeriodCandles: 2, Quantity: decimal.NewFromInt(1), Costs: f.req.Costs, FeatureLookback: time.Hour})
			if err == nil || !reflect.DeepEqual(got, app.TradeGenerationResult{}) || f.features.calls != 0 {
				t.Fatal("malformed window reached signal evaluation", err)
			}
		})
	}
}

func TestBoundedGenerationDoesNotRequestFutureCandlesOrLateEntryFeatures(t *testing.T) {
	f := newHoldingFixture(t)
	h := singleMarketHypothesisRecord(t, f.run.PlannedAt.Add(-time.Hour))
	s := app.NewService(&fakeHypothesisRepository{records: []hypothesis.Record{h}}, nil, app.WithRegimeRepository(f.regimes), app.WithCandleRepository(f.candles), app.WithFeatureAssembler(f.features))
	got, err := s.GenerateRuleTrades(context.Background(), app.TradeGenerationRequest{Run: f.run, CloseWithinWindow: true, HoldingPeriodCandles: 2, Quantity: decimal.NewFromInt(1), Costs: f.req.Costs, FeatureLookback: time.Hour})
	if err != nil || got.BoundaryVersion != app.BoundedWindowVersion || got.Skipped.WindowBoundary != 1 {
		t.Fatal(got, err)
	}
	if len(f.candles.queries) != 1 || !f.candles.queries[0].End.Equal(f.run.WindowEnd) {
		t.Fatal("future candles requested")
	}
	for _, req := range f.features.requests {
		if req.End.After(f.run.WindowEnd.Add(-2*time.Minute)) || !req.End.Equal(req.ObservedAt) {
			t.Fatal("future or late-entry features requested", req)
		}
	}
	for _, trade := range got.Trades {
		if trade.Exit.Time.After(f.run.WindowEnd) {
			t.Fatal("outcome after cutoff")
		}
	}
}
