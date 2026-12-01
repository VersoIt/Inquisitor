package backtest_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func temporalTrade(t *testing.T, entry, exit time.Time) backtest.RoundTrip {
	t.Helper()
	return mustRoundTrip(t, backtest.RoundTripInput{Direction: backtest.DirectionLong, EntryTime: entry, ExitTime: exit, EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.NewFromInt(110), Quantity: decimal.NewFromInt(1), Costs: mustCostModel(t, 0, 0, 0, 0, 1)})
}

func TestTemporalSplitBoundariesAndFinancialReconciliation(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name               string
		entry, exit        time.Duration
		train, oos, purged int
	}{
		{"closed before", -2 * time.Hour, -time.Hour, 1, 0, 0}, {"closed exactly", -time.Hour, 0, 1, 0, 0}, {"crosses", -time.Hour, time.Nanosecond, 0, 0, 1}, {"entry exactly", 0, time.Hour, 0, 1, 0}, {"entry after", time.Nanosecond, time.Hour, 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trade := temporalTrade(t, at.Add(tc.entry), at.Add(tc.exit))
			trade.Entry.Fee = decimal.RequireFromString("0.1")
			trade.Exit.Fee = decimal.RequireFromString("0.2")
			trade.Fees = decimal.RequireFromString("0.3")
			trade.NetPnL = trade.GrossPnL.Sub(trade.Fees)
			s, err := backtest.SummarizeRoundTripsBySplit(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, at.In(time.FixedZone("local", 3*3600)))
			if err != nil {
				t.Fatal(err)
			}
			purged := 0
			pnl, fees := s.InSample.NetPnL.Add(s.OutOfSample.NetPnL), s.InSample.TotalFees.Add(s.OutOfSample.TotalFees)
			if s.Purged != nil {
				purged = s.Purged.Trades
				pnl = pnl.Add(s.Purged.NetPnL)
				fees = fees.Add(s.Purged.TotalFees)
			}
			if s.InSample.Trades != tc.train || s.OutOfSample.Trades != tc.oos || purged != tc.purged || s.PartitionVersion != backtest.TemporalPartitionVersion || !s.SplitTime.Equal(at) || !pnl.Equal(trade.NetPnL) || !fees.Equal(trade.Fees) {
				t.Fatalf("partition %+v", s)
			}
		})
	}
}

func TestTemporalPurgingDoesNotLetFuturePnLChangeTraining(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	known := temporalTrade(t, at.Add(-3*time.Hour), at.Add(-2*time.Hour))
	cross := temporalTrade(t, at.Add(-time.Hour), at.Add(time.Hour))
	before := []backtest.RoundTrip{known, cross}
	raw, _ := json.Marshal(before)
	first, err := backtest.SummarizeRoundTripsBySplit(decimal.NewFromInt(1000), before, at)
	if err != nil {
		t.Fatal(err)
	}
	cross.GrossPnL = decimal.NewFromInt(1000000)
	cross.NetPnL = cross.GrossPnL.Sub(cross.Fees)
	second, err := backtest.SummarizeRoundTripsBySplit(decimal.NewFromInt(1000), []backtest.RoundTrip{known, cross}, at)
	if err != nil {
		t.Fatal(err)
	}
	if first.Purged == nil || second.Purged == nil || !first.InSample.NetPnL.Equal(second.InSample.NetPnL) || first.Purged.NetPnL.Equal(second.Purged.NetPnL) {
		t.Fatal("future outcome was hidden or contaminated training")
	}
	after, _ := json.Marshal(before)
	if string(raw) != string(after) {
		t.Fatal("partitioning mutated the source ledger")
	}
}

func TestWalkForwardPurgesInEntryFoldWithoutRelabeling(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cfg := backtest.WalkForwardConfig{WindowStart: at, WindowEnd: at.Add(3 * time.Hour), Folds: 3}
	for _, tc := range []struct {
		name        string
		entry, exit time.Duration
		fold        int
		purged      bool
	}{
		{"exit on end", 0, time.Hour, 0, false}, {"one-nanosecond overlap", 0, time.Hour + time.Nanosecond, 0, true}, {"crosses several", 0, 4 * time.Hour, 0, true}, {"next-fold start", time.Hour, 2 * time.Hour, 1, false}, {"last end", 2 * time.Hour, 3 * time.Hour, 2, false}, {"beyond last end", 2 * time.Hour, 3*time.Hour + time.Nanosecond, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trade := temporalTrade(t, at.Add(tc.entry), at.Add(tc.exit))
			s, err := backtest.SummarizeRoundTripsByWalkForward(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			eligible, purged := 0, 0
			for i, f := range s.Folds {
				eligible += f.Summary.Trades
				if f.Purged != nil {
					purged += f.Purged.Trades
					if i != tc.fold {
						t.Fatal("crossing trade moved to another fold")
					}
				}
			}
			if tc.purged {
				if eligible != 0 || purged != 1 || s.Purged == nil || s.Purged.Trades != 1 || !s.Purged.NetPnL.Equal(trade.NetPnL) {
					t.Fatalf("purge %+v", s)
				}
			} else if eligible != 1 || purged != 0 || s.Purged != nil || s.Folds[tc.fold].Summary.Trades != 1 {
				t.Fatalf("eligible %+v", s)
			}
		})
	}
}

func TestTemporalPartitionRejectsUnknownOrBackwardTimes(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, mutate := range []func(*backtest.RoundTrip){func(t *backtest.RoundTrip) { t.Entry.Time = time.Time{} }, func(t *backtest.RoundTrip) { t.Exit.Time = time.Time{} }, func(t *backtest.RoundTrip) { t.Exit.Time = t.Entry.Time.Add(-time.Second) }} {
		trade := temporalTrade(t, at, at.Add(time.Hour))
		mutate(&trade)
		if _, err := backtest.SummarizeRoundTripsBySplit(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, at.Add(30*time.Minute)); err == nil {
			t.Fatal("unknown split chronology accepted")
		}
		if _, err := backtest.SummarizeRoundTripsByWalkForward(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, backtest.WalkForwardConfig{WindowStart: at, WindowEnd: at.Add(2 * time.Hour), Folds: 2}); err == nil {
			t.Fatal("unknown fold chronology accepted")
		}
	}
}

func TestWalkForwardBoundsAreContiguousAndOverflowSafe(t *testing.T) {
	at := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, cfg := range []backtest.WalkForwardConfig{{WindowStart: at, WindowEnd: at.Add(10 * time.Nanosecond), Folds: 3}, {WindowStart: at, WindowEnd: at.AddDate(250, 0, 0), Folds: 10000}} {
		s, err := backtest.SummarizeRoundTripsByWalkForward(decimal.NewFromInt(1000), nil, cfg)
		if err != nil {
			t.Fatal(err)
		}
		end := cfg.WindowStart
		for _, f := range s.Folds {
			if !f.Start.Equal(end) || !f.Start.Before(f.End) {
				t.Fatal("empty or discontinuous fold")
			}
			end = f.End
		}
		if !end.Equal(cfg.WindowEnd) {
			t.Fatal("folds did not cover the whole window")
		}
	}
	for _, cfg := range []backtest.WalkForwardConfig{{WindowStart: at, WindowEnd: at.Add(2 * time.Nanosecond), Folds: 3}, {WindowStart: at, WindowEnd: at.Add(time.Hour), Folds: backtest.MaxWalkForwardFolds + 1}, {WindowStart: at, WindowEnd: at.AddDate(300, 0, 0), Folds: 3}} {
		if _, err := backtest.SummarizeRoundTripsByWalkForward(decimal.NewFromInt(1000), nil, cfg); err == nil {
			t.Fatal("unsupported fold bounds accepted")
		}
	}
}

func TestSplitCannotUseOutcomeFromAfterTrainingCutoff(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	trade := temporalTrade(t, at.Add(-time.Hour), at.Add(time.Hour))
	s, err := backtest.SummarizeRoundTripsBySplit(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, at)
	if err != nil {
		t.Fatal(err)
	}
	if s.InSample.Trades != 0 || s.OutOfSample.Trades != 0 {
		t.Fatal("cross-boundary future outcome leaked into train or was relabeled OOS")
	}
}

func TestWalkForwardUsesItsActualNonDivisibleBoundaries(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	trade := temporalTrade(t, at.Add(3*time.Nanosecond), at.Add(4*time.Nanosecond))
	s, err := backtest.SummarizeRoundTripsByWalkForward(decimal.NewFromInt(1000), []backtest.RoundTrip{trade}, backtest.WalkForwardConfig{WindowStart: at, WindowEnd: at.Add(10 * time.Nanosecond), Folds: 3})
	if err != nil {
		t.Fatal(err)
	}
	if s.Folds[0].Summary.Trades != 0 || s.Folds[1].Summary.Trades != 1 {
		t.Fatal("entry at the published next-fold start was assigned to the previous fold")
	}
}
