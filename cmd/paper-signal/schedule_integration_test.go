package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

func TestPaperScheduleRiskProfilesAndBinding(t *testing.T) {
	for _, tc := range []struct{ name, cap, quantity string }{
		{"quarter", "0.0625", "0.149"},
		{"half", "0.125", "0.299"},
		{"base", "0.25", "0.598"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFenceFixture(t)
			first := f.scheduleAt(t, f.at, "", "-risk-profile", tc.name)
			if first.RiskProfile != tc.name || !first.RiskPerTradeCapPct.Equal(decimal.RequireFromString(tc.cap)) || first.NewSignals != 1 || first.LastActivity.Execution.State != apppaper.LifecycleWaiting {
				t.Fatal(first)
			}
			r := first.LastActivity.Signal.Receipt
			e, err := postgres.NewPaperSignalRiskRepository(f.db).LoadPaperRiskEvaluation(context.Background(), r.SignalID)
			if err != nil || !e.Context.Policy.RiskPerTradePct.Equal(first.RiskPerTradeCapPct) || !e.Audit.Decision.FinalQuantity.Equal(decimal.RequireFromString(tc.quantity)) {
				t.Fatal("wrong persisted quantity", e.Audit.Decision.FinalQuantity, err)
			}
			at := f.at.Add(150 * time.Millisecond)
			f.lifecycleBook(t, at, 100, false)
			other := "base"
			if tc.name == "base" {
				other = "half"
			}
			f.scheduleAt(t, at, strategy.ErrPaperRunConflict.Error(), "-risk-profile", other)
			open := f.scheduleAt(t, at, "", "-risk-profile", tc.name)
			if open.NewSignals != 0 || open.LastActivity.Execution.State != apppaper.LifecycleOpen || open.LastActivity.Signal.Receipt.RunID != r.RunID {
				t.Fatal("failed to fill with same policy", open)
			}
		})
	}
}

func (f *fenceFixture) scheduleAt(t *testing.T, at time.Time, failure string, flags ...string) scheduleReport {
	t.Helper()
	var out bytes.Buffer
	args := []string{"-execute", "-lifecycle", "-schedule", "-validation-id", f.req.ValidationID, "-approval-id", f.req.ApprovalID, "-symbol", f.req.Scope.Symbol, "-interval", f.req.Scope.Interval}
	d := dependencies{clock: clock.FixedClock{Time: at}, loadConfig: func(string) (*config.Config, error) { return f.cfg, nil }}
	err := run(context.Background(), append(args, flags...), &out, d)
	if failure != "" {
		if err == nil || !strings.Contains(err.Error(), failure) || out.Len() != 0 {
			t.Fatalf("expected %q, got %v %s", failure, err, out.String())
		}
		return scheduleReport{}
	}
	if err != nil {
		t.Fatal(err)
	}
	var result scheduleReport
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Checks < 1 {
		t.Fatal(err, out.String())
	}
	return result
}

func (f *fenceFixture) nextCandle(t *testing.T, step int) func() {
	t.Helper()
	_, _, facts := testutil.PaperMarket()
	c := facts.Candles[len(facts.Candles)-1]
	shift := time.Duration(step) * time.Minute
	c.OpenTime, c.CloseTime = c.OpenTime.Add(shift), c.CloseTime.Add(shift)
	if _, err := postgres.NewCandleRepository(f.db).UpsertCandles(context.Background(), []marketdata.Candle{c}); err != nil {
		t.Fatal(err)
	}
	return func() {
		r := facts.Regime
		r.OpenTime, r.CloseTime, r.CalculatedAt = c.OpenTime, c.CloseTime, r.CalculatedAt.Add(shift)
		if _, err := postgres.NewRegimeStateRepository(f.db).UpsertStates(context.Background(), []regime.State{r}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPaperSchedulePostgresRestartAndNextCandle(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	before := f.revision(t)
	first := f.scheduleAt(t, f.at, "", "-ticks", "2", "-poll", "100ms")
	if first.NewSignals != 1 || first.Checks != 2 || first.ExecutionChecks != 2 || first.LastActivity == nil || !first.LastActivity.Signal.Replayed || first.LastActivity.Execution.State != apppaper.LifecycleWaiting {
		t.Fatal(first)
	}
	id := first.LastActivity.Signal.Receipt.RunID
	if !strings.HasPrefix(id, appstrategy.PaperSchedulePrefix) {
		t.Fatal(id)
	}
	f.scheduleAt(t, f.at, strategy.ErrPaperRunConflict.Error(), "-stop-atr", "3")
	at := f.at.Add(150 * time.Millisecond)
	f.lifecycleBook(t, at, 100, false)
	opened := f.scheduleAt(t, at, "")
	if opened.NewSignals != 0 || opened.LastActivity.Execution.State != apppaper.LifecycleOpen || opened.LastActivity.Signal.Receipt.RunID != id {
		t.Fatal(opened)
	}
	// A later candle is already available but the earlier trade owns the worker.
	next := f.at.Add(time.Minute)
	f.nextCandle(t, 1)()
	f.lifecycleBook(t, next, 108, false)
	resume := f.interruptInsert(t, "paper_equity_events")
	f.scheduleAt(t, next, "injected worker failure")
	if f.revision(t) != before+4 {
		t.Fatal("expected interrupted equity after close")
	}
	resume()
	done := f.scheduleAt(t, next, "")
	if done.Settlements != 1 || done.NewSignals != 0 || done.LastActivity.Signal.Receipt.RunID != id || done.LastActivity.Execution.Settlement == nil {
		t.Fatal(done)
	}
	if idle := f.scheduleAt(t, next, ""); idle.IdleChecks != 1 || idle.LastActivity != nil {
		t.Fatal("reentered on a candle closed before settlement", idle)
	}
	second := next.Add(time.Minute)
	regimeReady := f.nextCandle(t, 2)
	f.lifecycleBook(t, second, 100, false)
	if idle := f.scheduleAt(t, second, ""); idle.IdleChecks != 1 {
		t.Fatal("evaluated without matching regime", idle)
	}
	regimeReady()
	fresh := f.scheduleAt(t, second, "")
	if fresh.NewSignals != 1 || fresh.LastActivity.Signal.Receipt.RunID == id || fresh.LastActivity.Execution == nil || fresh.LastActivity.Execution.State != apppaper.LifecycleWaiting {
		t.Fatal("did not admit new evaluation", fresh)
	}
	var runs, signals, events int
	if err := f.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM paper_signal_runs),(SELECT count(*) FROM strategy_signals),(SELECT count(*) FROM paper_equity_events)").Scan(&runs, &signals, &events); err != nil || runs != 2 || signals != 2 || events != 1 || f.revision(t) != before+6 {
		t.Fatal("wrong ledger", runs, signals, events, err)
	}
}

func TestPaperSchedulePostgresNoTradeAndStaleCandle(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	before := f.revision(t)
	if _, err := f.db.ExecContext(ctx, `INSERT INTO risk_kill_switch_events (event_id,active,reason,source,created_at) VALUES('stop',true,'block entry','test',$1)`, f.at); err != nil {
		t.Fatal(err)
	}
	report := f.scheduleAt(t, f.at, "", "-ticks", "3", "-poll", "100ms")
	if report.Checks != 3 || report.NewSignals != 1 || report.IdleChecks != 2 || report.ExecutionChecks != 0 || report.LastActivity.Signal.Receipt.Outcome != "NO_TRADE" {
		t.Fatal(report)
	}
	f.nextCandle(t, 1)()
	at := f.at.Add(time.Minute + 3*time.Second)
	f.lifecycleBook(t, at, 100, false)
	if idle := f.scheduleAt(t, at, ""); idle.IdleChecks != 1 {
		t.Fatal("stale candle evaluated", idle)
	}
	if f.revision(t) != before {
		t.Fatal("abstention changed inventory")
	}
}

func TestPaperScheduleRejectsManualHistory(t *testing.T) {
	f := newFenceFixture(t)
	cancellationTicket(t, f)
	f.scheduleAt(t, f.at, strategy.ErrPaperRunConflict.Error())
}
