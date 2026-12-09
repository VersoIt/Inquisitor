package research_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func archiveCandlesFixture(t *testing.T) (research.Run, []marketdata.Candle) {
	t.Helper()
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	r, err := research.NewPlannedRun(research.PlanInput{RunID: "candle_archive_run_001", HypothesisName: "archive", HypothesisVersion: "v1", HypothesisContentSHA256: strings.Repeat("a", 64), Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at, WindowEnd: at.Add(3 * time.Minute), PlannedAt: at.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	var rows []marketdata.Candle
	for i := 0; i < 3; i++ {
		open := at.Add(time.Duration(i) * time.Minute)
		rows = append(rows, marketdata.Candle{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", OpenTime: open, CloseTime: open.Add(time.Minute), Open: decimal.NewFromInt(100), High: decimal.NewFromInt(102), Low: decimal.NewFromInt(99), Close: decimal.NewFromInt(101), Volume: decimal.NewFromInt(2), Turnover: decimal.NewFromInt(202), IsClosed: true})
	}
	return r, rows
}

func TestCandleArchiveOwnsCanonicalCompleteSeriesAndHasIndependentDigest(t *testing.T) {
	r, rows := archiveCandlesFixture(t)
	for i := range rows {
		rows[i].OpenTime = rows[i].OpenTime.In(time.FixedZone("local", 10800))
		rows[i].CloseTime = rows[i].CloseTime.In(time.FixedZone("local", 10800))
	}
	a, err := research.NewHoldingCandleArchive(context.Background(), r, rows)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	header := struct {
		Version, SourceRunID, Exchange, Category, Symbol, Interval string
		Start, End                                                 time.Time
	}{research.HoldingCandleArchiveVersion, r.RunID, r.Exchange, r.Category, r.Symbols[0], r.Intervals[0], r.WindowStart.UTC(), r.WindowEnd.UTC()}
	if err := json.NewEncoder(h).Encode(header); err != nil {
		t.Fatal(err)
	}
	for _, c := range a.Candles {
		if c.OpenTime.Location() != time.UTC || c.CloseTime.Location() != time.UTC {
			t.Fatal("archive not canonical UTC")
		}
		if err := json.NewEncoder(h).Encode(c); err != nil {
			t.Fatal(err)
		}
	}
	if a.SHA256 != hex.EncodeToString(h.Sum(nil)) {
		t.Fatal("archive digest contract changed")
	}
	rows[0].Open = decimal.NewFromInt(999)
	if a.Candles[0].Open.String() != "100" {
		t.Fatal("archive aliases repository rows")
	}
	if err := research.ValidateHoldingCandleArchive(context.Background(), a, r); err != nil {
		t.Fatal(err)
	}
	a.Candles[0].Volume = decimal.NewFromInt(3)
	if err := research.ValidateHoldingCandleArchive(context.Background(), a, r); err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatal("changed source evidence kept original digest", err)
	}
}

func TestCandleArchiveRejectsInvalidOrIncompleteSourceWithoutPartialEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.Run, *[]marketdata.Candle)
	}{
		{"missing", func(_ *research.Run, rows *[]marketdata.Candle) { *rows = (*rows)[:2] }},
		{"empty", func(_ *research.Run, rows *[]marketdata.Candle) { *rows = nil }},
		{"duplicate", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[1] = (*rows)[0] }},
		{"reordered", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0], (*rows)[1] = (*rows)[1], (*rows)[0] }},
		{"open", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[2].IsClosed = false }},
		{"market", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0].Symbol = "ETHUSDT" }},
		{"interval", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0].Interval = "5" }},
		{"ohlc", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0].High = decimal.NewFromInt(90) }},
		{"negative_volume", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0].Volume = decimal.NewFromInt(-1) }},
		{"numeric_scale", func(_ *research.Run, rows *[]marketdata.Candle) { (*rows)[0].High = decimal.New(1, 1000000000) }},
		{"source_scope", func(r *research.Run, _ *[]marketdata.Candle) { r.Symbols = []string{"BTCUSDT", "ETHUSDT"} }},
		{"source_alignment", func(r *research.Run, _ *[]marketdata.Candle) { r.WindowStart = r.WindowStart.Add(time.Second) }},
		{"excess", func(_ *research.Run, rows *[]marketdata.Candle) {
			*rows = make([]marketdata.Candle, research.MaxHoldingWalkForwardBars+1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, rows := archiveCandlesFixture(t)
			tc.change(&r, &rows)
			a, err := research.NewHoldingCandleArchive(context.Background(), r, rows)
			if err == nil || !reflect.DeepEqual(a, research.HoldingCandleArchive{}) {
				t.Fatal("invalid candle evidence escaped", a, err)
			}
		})
	}
	for _, checkpoint := range []int{1, 3, 7, 10} {
		r, rows := archiveCandlesFixture(t)
		base, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx := &cancelAtRiskCheck{Context: base, remaining: checkpoint, cancel: cancel}
		a, err := research.NewHoldingCandleArchive(ctx, r, rows)
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(a, research.HoldingCandleArchive{}) {
			t.Fatal("cancellation leaked candle evidence", a, err)
		}
	}
}
