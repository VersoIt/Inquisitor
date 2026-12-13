package paper_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/shopspring/decimal"
)

func stressLedger(t *testing.T, pnls ...string) (paper.RiskStressLedger, time.Time) {
	t.Helper()
	at := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	times := make([]time.Time, len(pnls))
	for i := range times {
		times[i] = at
		at = at.Add(2 * time.Hour)
	}
	l := paper.RiskStressLedger{Account: accountLedger(t, pnls, times)}
	for _, c := range l.Account.Closes {
		p := validOpenPosition()
		p.PositionID, p.FillID, p.TicketID = c.PositionID, c.EntryFillID, c.TicketID
		p.OpenedAt, p.RecordedAt = c.OpenedAt, c.OpenedAt
		setPriceRisk(&p, 100)
		l.Positions = append(l.Positions, p)
	}
	return l, at
}

func setPriceRisk(p *paper.OpenPosition, risk int64) {
	p.OpenRisk = decimal.NewFromInt(risk)
	p.StopLoss = p.EntryPrice.Sub(p.OpenRisk.DivRound(p.Quantity, 32))
}

func TestRiskStressCompoundsInSettlementOrder(t *testing.T) {
	l, at := stressLedger(t, "200", "-100", "50")
	slices.Reverse(l.Account.Events)
	slices.Reverse(l.Positions)
	before, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	r, err := paper.CompareRiskStress(t.Context(), l, at)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(l)
	if err != nil || string(before) != string(after) {
		t.Fatal("modified source ledger", err)
	}
	if r.Trades != 3 || r.ObservedNetPnL.String() != "150" || r.ObservedFees.String() != "90.045" || r.MeanNetR.String() != "0.5" ||
		r.RemovedBestCloseID != "close_0" || !r.FirstEntry.Equal(l.Account.Closes[0].OpenedAt) || !r.LastExit.Equal(l.Account.Closes[2].ClosedAt) {
		t.Fatal("wrong observed totals or time range", r)
	}
	// Starting with 1000, the three net multiples are +2R, -1R, +0.5R.
	want := []struct{ pct, ending, double, without string }{
		{"0.0625", "1000.936913818359375", "1000.373886540631717162261962890625", "999.6873046875"},
		{"0.125", "1001.872654296875", "1000.746108231198268548095703125", "999.37421875"},
		{"0.25", "1003.740609375", "1001.485554474164273384765625", "998.746875"},
		{"0.5", "1007.462375", "1002.944440291626687078125", "997.4875"},
		{"1", "1014.849", "1005.782040326263496625", "994.95"},
	}
	if len(r.Scenarios) != len(want) {
		t.Fatal(r.Scenarios)
	}
	for i, w := range want {
		t.Run(w.pct, func(t *testing.T) {
			s := r.Scenarios[i]
			a := s.ObservedCosts
			if s.PriceRiskPct.String() != w.pct || a.EndingEquity.String() != w.ending || a.MaxDrawdownPct.String() != w.pct ||
				!a.NetPnL.Equal(a.EndingEquity.Sub(r.InitialEquity)) || !a.ReturnPct.Equal(a.NetPnL.Shift(-1)) || a.Trades != 3 || a.Exhausted ||
				s.DoubleFees.EndingEquity.String() != w.double || s.DoubleFees.Trades != 3 || s.WithoutBest == nil ||
				s.WithoutBest.Trades != 2 || s.WithoutBest.EndingEquity.String() != w.without {
				t.Fatalf("scenario %+v, want %+v", s, w)
			}
		})
	}
}

func TestRiskStressBestIsPositiveNetR(t *testing.T) {
	for _, tc := range []struct {
		name string
		pnls []string
		want string
	}{
		{"smaller currency profit higher R", []string{"100", "75"}, "close_1"},
		{"tie uses earliest", []string{"100", "50"}, "close_0"},
		{"no positive trade", []string{"0", "-1"}, ""},
		{"single trade", []string{"1"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, at := stressLedger(t, tc.pnls...)
			if len(l.Positions) > 1 {
				setPriceRisk(&l.Positions[1], 50)
			}
			r, err := paper.CompareRiskStress(t.Context(), l, at)
			if err != nil || r.RemovedBestCloseID != tc.want {
				t.Fatal(r, err)
			}
			for _, s := range r.Scenarios {
				if (s.WithoutBest == nil) != (tc.want == "") {
					t.Fatal(s)
				}
			}
		})
	}
}

func TestRiskStressStopsEachPathAtExhaustion(t *testing.T) {
	l, at := stressLedger(t, "-200", "200")
	setPriceRisk(&l.Positions[0], 1)
	r, err := paper.CompareRiskStress(t.Context(), l, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		idx, trades int
		exhausted   bool
		equity, dd  string
	}{
		{2, 2, false, "502.5", "50"}, {3, 1, true, "0", "100"}, {4, 1, true, "-1000", "200"},
	} {
		s := r.Scenarios[tc.idx].ObservedCosts
		if tc.exhausted && s.ExhaustedAtCloseID != "close_0" || !tc.exhausted && s.ExhaustedAtCloseID != "" {
			t.Fatal(s)
		}
		if s.Exhausted != tc.exhausted || s.Trades != tc.trades || s.EndingEquity.String() != tc.equity || s.MaxDrawdownPct.String() != tc.dd {
			t.Fatal(s)
		}
	}
}

func TestRiskStressRoundsLossAndDrawdownConservatively(t *testing.T) {
	l, at := stressLedger(t, "-1")
	setPriceRisk(&l.Positions[0], 3)
	r, err := paper.CompareRiskStress(t.Context(), l, at)
	if err != nil {
		t.Fatal(err)
	}
	p := r.Scenarios[4].ObservedCosts
	if r.MeanNetR.String() != "-0.33333333333333333333333333333334" || p.NetPnL.String() != "-3.33333333333333333333333333333334" || p.MaxDrawdownPct.String() != "0.33333333333333333333333333333334" {
		t.Fatal(r)
	}
}

func TestRiskStressRejectsUnreconciledEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*paper.RiskStressLedger)
	}{
		{"missing entry", func(l *paper.RiskStressLedger) { l.Positions = l.Positions[:1] }},
		{"duplicate entry", func(l *paper.RiskStressLedger) { l.Positions[1] = l.Positions[0] }},
		{"duplicate fill", func(l *paper.RiskStressLedger) {
			l.Positions[1].FillID = l.Positions[0].FillID
			l.Account.Closes[1].EntryFillID = l.Positions[0].FillID
		}},
		{"duplicate ticket", func(l *paper.RiskStressLedger) {
			l.Positions[1].TicketID = l.Positions[0].TicketID
			l.Account.Closes[1].TicketID = l.Positions[0].TicketID
		}},
		{"foreign validation", func(l *paper.RiskStressLedger) { l.Positions[1].ValidationID = "foreign" }},
		{"wrong fill", func(l *paper.RiskStressLedger) { l.Positions[0].FillID = "other" }},
		{"wrong entry fee", func(l *paper.RiskStressLedger) { l.Positions[0].EntryFee = decimal.Zero }},
		{"invalid risk", func(l *paper.RiskStressLedger) { l.Positions[0].OpenRisk = decimal.Zero }},
		{"future", func(l *paper.RiskStressLedger) {
			l.Positions[0].RecordedAt = l.Account.Closes[1].ClosedAt.Add(3 * time.Hour)
		}},
		{"tampered settlement", func(l *paper.RiskStressLedger) { l.Account.Events[0].EquityAfter = decimal.Zero }},
		{"legacy", func(l *paper.RiskStressLedger) { l.Account.Inventory.LegacyTrades++ }},
		{"pending ticket", func(l *paper.RiskStressLedger) { l.Account.Inventory.Tickets++; l.Account.Inventory.PendingTickets++ }},
		{"unsettled close", func(l *paper.RiskStressLedger) { l.Account.Events = l.Account.Events[:1]; l.Account.Inventory.Events-- }},
		{"overlapping positions", func(l *paper.RiskStressLedger) {
			start := l.Account.Closes[0].ClosedAt.Add(-time.Microsecond)
			l.Positions[1].OpenedAt = start
			l.Account.Closes[1].OpenedAt = start
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, at := stressLedger(t, "50", "-50")
			tc.change(&l)
			if r, err := paper.CompareRiskStress(t.Context(), l, at); err == nil || len(r.Scenarios) != 0 {
				t.Fatal("expected rejection without partial report", r, err)
			}
		})
	}
	l, at := stressLedger(t)
	if _, err := paper.CompareRiskStress(t.Context(), l, at); err == nil {
		t.Fatal("empty history accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := paper.CompareRiskStress(ctx, l, at); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
