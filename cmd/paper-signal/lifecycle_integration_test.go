package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

func (f *fenceFixture) lifecycleTick(t *testing.T, at time.Time, want apppaper.LifecycleState, failure ...string) lifecycleReport {
	t.Helper()
	var out bytes.Buffer
	args := []string{"-execute", "-lifecycle", "-run-id", f.req.RunID, "-validation-id", f.req.ValidationID, "-approval-id", f.req.ApprovalID, "-symbol", f.req.Scope.Symbol, "-interval", f.req.Scope.Interval}
	d := dependencies{clock: clock.FixedClock{Time: at}, loadConfig: func(string) (*config.Config, error) { return f.cfg, nil }}
	err := run(context.Background(), args, &out, d)
	if want == "" {
		if err == nil || out.Len() != 0 || len(failure) != 1 || !strings.Contains(err.Error(), failure[0]) {
			t.Fatalf("expected failure without usable output, got %v %s", err, out.String())
		}
		return lifecycleReport{}
	}
	if err != nil {
		t.Fatal(err)
	}
	var got lifecycleReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Execution == nil || got.Execution.State != want || got.Checks != 1 || got.Terminal != (want == apppaper.LifecycleSettled || want == apppaper.LifecycleCancelled) || got.Signal.Receipt.RunID != f.req.RunID {
		t.Fatalf("want %s, got %s: %v", want, out.String(), err)
	}
	return got
}

func (f *fenceFixture) lifecycleBook(t *testing.T, at time.Time, price int64, thin bool) {
	t.Helper()
	_, _, facts := testutil.PaperMarket()
	b := facts.Book
	mid := decimal.NewFromInt(price)
	b.BestBid = mid.Sub(decimal.RequireFromString("0.01"))
	b.BestAsk = mid.Add(decimal.RequireFromString("0.01"))
	b.Bids, b.Asks = b.Bids[:1], b.Asks[:1]
	b.Bids[0].Price, b.Asks[0].Price = b.BestBid, b.BestAsk
	if thin {
		b.Asks[0].Quantity = decimal.RequireFromString("0.01")
	}
	b.SpreadBPS = b.Spread.Div(mid).Mul(decimal.NewFromInt(10000))
	b.ExchangeTime, b.MatchingEngineTime, b.CreatedAt = at, at, at
	b.UpdateID, b.Sequence = at.UnixMicro(), at.UnixMicro()
	if _, err := postgres.NewOrderbookSnapshotRepository(f.db).CreateOrderbookSnapshots(context.Background(), []marketdata.OrderbookSnapshot{b}); err != nil {
		t.Fatal(err)
	}
}

func (f *fenceFixture) interruptInsert(t *testing.T, table string) func() {
	t.Helper()
	ctx := context.Background()
	if _, err := f.db.ExecContext(ctx, `CREATE OR REPLACE FUNCTION interrupt_worker() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected worker failure'; END; $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, fmt.Sprintf("CREATE TRIGGER stop_worker BEFORE INSERT ON %s FOR EACH ROW EXECUTE FUNCTION interrupt_worker()", table)); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := f.db.ExecContext(ctx, "DROP TRIGGER stop_worker ON "+table); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLifecyclePostgresEntryGuards(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"signal only", strategy.ErrPaperRunConflict.Error()},
		{"fees changed", strategy.ErrPaperRunConflict.Error()},
		{"cancelled", ""},
		{"kill switch", "requires inactive kill switch"},
		{"revoked", "revoked"},
		{"thin book", "exceeds current modeled book depth"},
		{"future book", "invalid scope, age, depth or sequence"},
		{"stale book", "invalid scope, age, depth or sequence"},
		{"expired risk", "paper risk evaluation is stale"},
		{"price beyond target", "crossed protective prices"},
	} {
		scenario := tc.name
		t.Run(scenario, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			before := f.revision(t)
			if scenario == "signal only" {
				if _, err := f.runner.Run(ctx, f.req); err != nil {
					t.Fatal(err)
				}
			} else {
				f.lifecycleTick(t, f.at, apppaper.LifecycleWaiting)
			}
			at := f.at.Add(150 * time.Millisecond)
			bookAt := at
			price := int64(100)
			switch scenario {
			case "fees changed":
				f.cfg.Fees.TakerBps++
			case "cancelled":
				cancels := apppaper.NewTicketCancellationService(postgres.NewPaperOrderTicketRepository(f.db), postgres.NewPaperTicketCancellationRepository(f.db), clock.FixedClock{Time: at})
				ticketID := strategy.PaperSignalTicketID(strategy.PaperRunSignalID(f.req.RunID))
				if _, err := cancels.Cancel(ctx, apppaper.CancelTicketRequest{TicketID: ticketID, ValidationID: f.req.ValidationID, CancelledBy: "test", Reason: "withdraw"}); err != nil {
					t.Fatal(err)
				}
			case "kill switch":
				if _, err := f.db.ExecContext(ctx, `INSERT INTO risk_kill_switch_events (event_id,active,reason,source,created_at) VALUES('stop',true,'block entry','test',$1)`, at); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				if _, err := postgres.NewStrategyApprovalRepository(f.db).RevokePaperApproval(ctx, f.req.ApprovalID, strategy.ApprovalRevocation{RevokedAt: at, RevokedBy: "operator", Reason: "stop"}); err != nil {
					t.Fatal(err)
				}
			case "future book":
				bookAt = at.Add(time.Millisecond)
			case "stale book":
				at = at.Add(time.Minute)
			case "expired risk":
				at = at.Add(time.Minute)
				bookAt = at
			case "price beyond target":
				price = 110
			}
			f.lifecycleBook(t, bookAt, price, scenario == "thin book")
			if scenario == "cancelled" {
				f.lifecycleTick(t, at, apppaper.LifecycleCancelled)
				before++
			} else {
				f.lifecycleTick(t, at, "", tc.reason)
			}
			if f.revision(t) != before+1 {
				t.Fatal("blocked entry changed account")
			}
			var count int
			if err := f.db.QueryRowContext(ctx, "SELECT count(*) FROM paper_order_fills").Scan(&count); err != nil || count != 0 {
				t.Fatal(count, err)
			}
		})
	}
}

func TestLifecyclePostgresSettlementAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		exit      int64
		reason    paper.PositionCloseReason
		interrupt bool
	}{
		{"take profit", 108, paper.PositionCloseReasonTakeProfit, false},
		{"stop loss and restart", 95, paper.PositionCloseReasonStopLoss, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			before := f.revision(t)
			first := f.lifecycleTick(t, f.at, apppaper.LifecycleWaiting)
			if first.Signal.Replayed || f.revision(t) != before+1 {
				t.Fatal("original book used for entry")
			}
			// Replaying the same book is not a new fill opportunity.
			if !f.lifecycleTick(t, f.at, apppaper.LifecycleWaiting).Signal.Replayed {
				t.Fatal("did not recover receipt")
			}
			entryAt := f.at.Add(100 * time.Millisecond)
			f.lifecycleBook(t, entryAt, 100, false)
			if tc.interrupt {
				resume := f.interruptInsert(t, "paper_open_positions")
				f.lifecycleTick(t, entryAt, "", "injected worker failure")
				if f.revision(t) != before+2 {
					t.Fatal("fill was not durably recorded before interrupted open")
				}
				resume()
			}
			revoke := func() {
				if _, err := postgres.NewStrategyApprovalRepository(f.db).RevokePaperApproval(ctx, f.req.ApprovalID, strategy.ApprovalRevocation{RevokedAt: entryAt, RevokedBy: "operator", Reason: "block new entries"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.interrupt {
				revoke()
				entryAt = entryAt.Add(time.Minute)
			}
			opened := f.lifecycleTick(t, entryAt, apppaper.LifecycleOpen)
			if opened.Execution.FillID == "" || opened.Execution.PositionID == "" || f.revision(t) != before+3 {
				t.Fatal("failed to restore one position")
			}
			if !tc.interrupt {
				revoke()
			}
			quiet := entryAt.Add(time.Second)
			f.lifecycleBook(t, quiet, 101, false)
			f.lifecycleTick(t, quiet, apppaper.LifecycleOpen)
			if f.revision(t) != before+3 {
				t.Fatal("quiet tick mutated ledger")
			}
			thinAt := quiet.Add(time.Second)
			f.lifecycleBook(t, thinAt, tc.exit, true)
			f.lifecycleTick(t, thinAt, "", "paper exit exceeds current modeled book depth")
			if f.revision(t) != before+3 {
				t.Fatal("thin book triggered a fictitious exit")
			}
			exitAt := quiet.Add(5 * time.Minute)
			f.lifecycleBook(t, exitAt, tc.exit, false)
			if tc.interrupt {
				resume := f.interruptInsert(t, "paper_equity_events")
				f.lifecycleTick(t, exitAt, "", "injected worker failure")
				if f.revision(t) != before+4 {
					t.Fatal("expected committed close without equity event")
				}
				resume()
				exitAt = exitAt.Add(time.Hour)
			}
			done := f.lifecycleTick(t, exitAt, apppaper.LifecycleSettled)
			settlement := done.Execution.Settlement
			if settlement == nil || settlement.Reason != tc.reason || settlement.NetPnL.IsZero() || settlement.NetPnL.IsPositive() != (tc.exit > 100) || f.revision(t) != before+5 {
				t.Fatal("wrong settlement", settlement)
			}
			again := f.lifecycleTick(t, exitAt.Add(time.Hour), apppaper.LifecycleSettled)
			if !reflect.DeepEqual(done.Execution, again.Execution) || f.revision(t) != before+5 {
				t.Fatal("retry changed settlement")
			}
			ledger, err := postgres.NewPaperAccountRepository(f.db).LoadPaperAccountLedger(ctx, paper.AccountLedgerQuery{ValidationID: f.req.ValidationID, AsOf: exitAt.Add(2 * time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			account, err := paper.BuildAccountSnapshot(ledger, exitAt.Add(2*time.Hour))
			n := account.Inventory
			if err != nil || !account.FlatLedgerReady || n.Tickets != 1 || n.Fills != 1 || n.Positions != 1 || n.Closes != 1 || n.Events != 1 || !ledger.Validation.InitialBalance.Add(settlement.NetPnL).Equal(account.RealizedEquity) || !account.RealizedEquity.Equal(settlement.EquityAfter) {
				t.Fatal("ledger did not reconcile", account, err)
			}
			c := ledger.Closes[0]
			stress, err := apppaper.ComparePaperRisk(ctx, postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: exitAt.Add(2 * time.Hour)}, f.req.ValidationID)
			if err != nil || stress.Trades != 1 || stress.Revision != before+5 || !stress.ObservedNetPnL.Equal(c.NetPnL) || !stress.ObservedFees.Equal(c.Fees) || len(stress.Scenarios) != 5 || f.revision(t) != before+5 {
				t.Fatal("stress comparison failed to reconcile settled ledger", stress, err)
			}
			for _, scenario := range stress.Scenarios {
				if scenario.WithoutBest != nil || scenario.ObservedCosts.NetPnL.IsPositive() != (tc.exit > 100) || !scenario.DoubleFees.NetPnL.LessThan(scenario.ObservedCosts.NetPnL) {
					t.Fatal("invalid single-trade stress comparison", scenario)
				}
			}
			if !c.EntryFee.IsPositive() || !c.ExitFee.IsPositive() || !c.ExitPrice.Sub(c.EntryPrice).Mul(c.Quantity).Sub(c.EntryFee).Sub(c.ExitFee).Equal(settlement.NetPnL) {
				t.Fatal("net PnL does not include both fees", c)
			}
		})
	}
}
