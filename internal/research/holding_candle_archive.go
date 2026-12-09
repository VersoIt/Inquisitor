package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/marketdata/validator"
	"github.com/shopspring/decimal"
)

const HoldingCandleArchiveVersion = "closed-execution-candle-archive-v1"

type HoldingCandleArchive struct {
	Version, SourceRunID, Exchange, Category, Symbol, Interval string
	Start, End                                                 time.Time
	SHA256                                                     string
	Candles                                                    []marketdata.Candle
}

// NewHoldingCandleArchive owns a canonical UTC copy, never sorting or repairing
// missing/duplicate observations. A digest binds data, not provider authenticity.
func NewHoldingCandleArchive(ctx context.Context, source Run, candles []marketdata.Candle) (HoldingCandleArchive, error) {
	if err := ctx.Err(); err != nil {
		return HoldingCandleArchive{}, err
	}
	if len(candles) > MaxHoldingWalkForwardBars {
		return HoldingCandleArchive{}, fmt.Errorf("candle archive exceeds row limit")
	}
	if len(source.Symbols) != 1 || len(source.Intervals) != 1 {
		return HoldingCandleArchive{}, fmt.Errorf("candle archive requires one market")
	}
	a := HoldingCandleArchive{Version: HoldingCandleArchiveVersion, SourceRunID: source.RunID, Exchange: source.Exchange, Category: source.Category, Symbol: source.Symbols[0], Interval: source.Intervals[0], Start: source.WindowStart.UTC(), End: source.WindowEnd.UTC(), Candles: slices.Clone(candles)}
	for i := range a.Candles {
		a.Candles[i].OpenTime = a.Candles[i].OpenTime.UTC()
		a.Candles[i].CloseTime = a.Candles[i].CloseTime.UTC()
	}
	if err := validateHoldingCandleRows(ctx, a, source); err != nil {
		return HoldingCandleArchive{}, err
	}
	hash, err := holdingCandleArchiveHash(ctx, a)
	if err != nil {
		return HoldingCandleArchive{}, err
	}
	a.SHA256 = hash
	return a, nil
}

func ValidateHoldingCandleArchive(ctx context.Context, a HoldingCandleArchive, source Run) error {
	if err := validateHoldingCandleRows(ctx, a, source); err != nil {
		return err
	}
	hash, err := holdingCandleArchiveHash(ctx, a)
	if err != nil {
		return err
	}
	if hash != a.SHA256 {
		return fmt.Errorf("candle archive fingerprint mismatch")
	}
	return nil
}

func validateHoldingCandleRows(ctx context.Context, a HoldingCandleArchive, source Run) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateRun(source); err != nil {
		return err
	}
	if a.Version != HoldingCandleArchiveVersion || len(source.Symbols) != 1 || len(source.Intervals) != 1 || a.SourceRunID != source.RunID || a.Exchange != source.Exchange || a.Category != source.Category || a.Symbol != source.Symbols[0] || a.Interval != source.Intervals[0] || !a.Start.Equal(source.WindowStart) || !a.End.Equal(source.WindowEnd) {
		return fmt.Errorf("candle archive source identity mismatch")
	}
	d, err := marketdata.IntervalDuration(a.Interval)
	if err != nil {
		return err
	}
	span := a.End.Sub(a.Start)
	if span <= 0 || !a.Start.Add(span).Equal(a.End) || span%d != 0 || !a.Start.Equal(a.Start.UTC().Truncate(d)) || !a.End.Equal(a.End.UTC().Truncate(d)) || span/d > MaxHoldingWalkForwardBars || len(a.Candles) != int(span/d) {
		return fmt.Errorf("candle archive requires bounded complete aligned source window")
	}
	want := a.Start
	for i, c := range a.Candles {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, v := range []decimal.Decimal{c.Open, c.High, c.Low, c.Close, c.Volume, c.Turnover} {
			if v.Exponent() < -128 || v.Exponent() > 128 || v.Coefficient().BitLen() > 2048 {
				return fmt.Errorf("candle archive numeric bounds exceeded")
			}
		}
		if err := validator.ValidateCandle(c); err != nil {
			return fmt.Errorf("candle archive row %d: %w", i, err)
		}
		if !c.IsClosed || c.Exchange != a.Exchange || c.Category != a.Category || c.Symbol != a.Symbol || c.Interval != a.Interval || !c.OpenTime.Equal(want) || !c.CloseTime.Equal(want.Add(d)) {
			return fmt.Errorf("candle archive row %d is not closed, contiguous or correctly scoped", i)
		}
		want = c.CloseTime
	}
	return ctx.Err()
}

func holdingCandleArchiveHash(ctx context.Context, a HoldingCandleArchive) (string, error) {
	h := sha256.New()
	encoder := json.NewEncoder(h)
	header := struct {
		Version, SourceRunID, Exchange, Category, Symbol, Interval string
		Start, End                                                 time.Time
	}{a.Version, a.SourceRunID, a.Exchange, a.Category, a.Symbol, a.Interval, a.Start.UTC(), a.End.UTC()}
	if err := encoder.Encode(header); err != nil {
		return "", err
	}
	for _, c := range a.Candles {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		c.OpenTime, c.CloseTime = c.OpenTime.UTC(), c.CloseTime.UTC()
		if err := encoder.Encode(c); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
