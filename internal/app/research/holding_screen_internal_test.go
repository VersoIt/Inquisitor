package research

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
)

func TestScreenWorkersOverlapAndReassembleByIndex(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	var arrived atomic.Int32
	var busy [3]atomic.Bool
	symbols := []string{"AAA", "BBB", "CCC", "DDD", "EEE"}
	rows, err := screenMarkets(ctx, symbols, 3, func(ctx context.Context, id int, symbol string) (HoldingScreenMarket, error) {
		if !busy[id].CompareAndSwap(false, true) {
			return HoldingScreenMarket{}, errors.New("concurrent use of one worker")
		}
		defer busy[id].Store(false)
		if arrived.Add(1) == 3 {
			close(release)
		}
		select {
		case <-release:
			return HoldingScreenMarket{Symbol: symbol}, nil
		case <-ctx.Done():
			return HoldingScreenMarket{}, ctx.Err()
		}
	})
	if err != nil || len(rows) != len(symbols) || arrived.Load() != int32(len(symbols)) {
		t.Fatal(rows, err)
	}
	for i, row := range rows {
		if row.Symbol != symbols[i] {
			t.Fatal("completion order leaked", rows)
		}
	}
}

func TestScreenWorkersCancelAndJoinBeforeReturningFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	want := errors.New("failed market")
	rows, err := screenMarkets(ctx, []string{"AAA", "BBB", "CCC"}, 2, func(ctx context.Context, _ int, symbol string) (HoldingScreenMarket, error) {
		switch symbol {
		case "AAA":
			close(started)
			<-ctx.Done()
			close(stopped)
			return HoldingScreenMarket{}, ctx.Err()
		case "BBB":
			select {
			case <-started:
				return HoldingScreenMarket{}, want
			case <-ctx.Done():
				return HoldingScreenMarket{}, ctx.Err()
			}
		default:
			t.Error("queued market ran after failure")
			return HoldingScreenMarket{}, nil
		}
	})
	if !errors.Is(err, want) || rows != nil || ctx.Err() != nil {
		t.Fatal(rows, err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("worker outlived failure")
	}
	cancel()
	rows, err = screenMarkets(ctx, []string{"AAA"}, 1, nil)
	if !errors.Is(err, context.Canceled) || rows != nil {
		t.Fatal(rows, err)
	}
}

type screenAssembler struct{ calls int }

func (a *screenAssembler) Compute(_ context.Context, req appfeatures.ComputeRequest) (appfeatures.FeatureSet, error) {
	a.calls++
	if req.Symbol == "ERR" {
		return appfeatures.FeatureSet{}, errors.New("broken observation")
	}
	return appfeatures.FeatureSet{}, nil
}

func TestScreenFeatureCacheBoundedAndExact(t *testing.T) {
	a := &screenAssembler{}
	s := Service{featureAssembler: a, screenCache: newScreenFeatureCache()}
	ctx := context.Background()
	first := appfeatures.ComputeRequest{Symbol: "AAA", CandleLimit: 1}
	for _, req := range []appfeatures.ComputeRequest{first, first, {Symbol: "BBB", CandleLimit: 1}, {Symbol: "AAA", CandleLimit: 2}} {
		if _, err := s.backtestFeatureSnapshot(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if a.calls != 3 {
		t.Fatal("repeat missed or different request reused", a.calls)
	}
	for range 2 {
		if _, err := s.backtestFeatureSnapshot(ctx, appfeatures.ComputeRequest{Symbol: "ERR"}); err == nil {
			t.Fatal("error cached as success")
		}
	}
	if a.calls != 5 {
		t.Fatal("failure cached", a.calls)
	}
	for i := range screenCacheSize {
		req := first
		req.CandleLimit = i + 3
		if _, err := s.backtestFeatureSnapshot(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if _, found := s.screenCache.values[first]; found || len(s.screenCache.values) != screenCacheSize {
		t.Fatal("cache did not evict oldest observation")
	}
}
