package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/shopspring/decimal"
)

func cancellationTicket(t *testing.T, f *fenceFixture) paper.OrderTicket {
	t.Helper()
	result, err := f.runner.Run(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := postgres.NewPaperOrderTicketRepository(f.db).ListOrderTickets(context.Background(), paper.OrderTicketQuery{ValidationID: f.req.ValidationID, TicketID: result.Receipt.TicketID, Limit: 2})
	if err != nil || len(tickets) != 1 {
		t.Fatalf("ticket %+v %v", tickets, err)
	}
	return tickets[0]
}
func cancellationFill(t *testing.T, f *fenceFixture, ticket paper.OrderTicket) paper.OrderFill {
	t.Helper()
	costs := backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(2), SlippageBPS: decimal.NewFromInt(3), SlippageConservativeFactor: decimal.RequireFromString("1.5")}
	price, err := backtest.EvaluateFill(backtest.FillInput{Direction: backtest.DirectionLong, Role: backtest.FillRoleEntry, Time: f.at, MidPrice: ticket.EntryPrice, Quantity: ticket.Quantity, Liquidity: backtest.LiquidityTaker, Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	fill, err := paper.NewOrderFill(paper.OrderFillInput{FillID: "cancel-race-fill", Ticket: ticket, Liquidity: backtest.LiquidityTaker, MidPrice: price.MidPrice, ExecutedPrice: price.ExecutedPrice, Fee: price.Fee, FeeBPS: price.FeeBPS, SpreadBPS: price.SpreadBPS, SlippageBPS: price.SlippageBPS, FilledAt: f.at, RecordedAt: f.at})
	if err != nil {
		t.Fatal(err)
	}
	return fill
}
func cancellationEvent(f *fenceFixture, ticket paper.OrderTicket) paper.TicketCancellation {
	return paper.TicketCancellation{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "test operator", Reason: "withdraw stale decision", CancelledAt: f.at}
}

func TestPaperCancellationAndFillHaveExactlyOneWinner(t *testing.T) {
	for _, order := range []string{"cancel first", "fill first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			ticket := cancellationTicket(t, f)
			fill := cancellationFill(t, f, ticket)
			event := cancellationEvent(f, ticket)
			before := f.revision(t)
			cancels := postgres.NewPaperTicketCancellationRepository(f.db)
			fills := postgres.NewPaperOrderFillRepository(f.db)
			var cancelErr, fillErr error
			doCancel := func() { _, _, cancelErr = cancels.CancelOrderTicket(ctx, event) }
			doFill := func() { _, fillErr = fills.RecordOrderFill(ctx, fill) }
			switch order {
			case "cancel first":
				doCancel()
				doFill()
			case "fill first":
				doFill()
				doCancel()
			default:
				start := make(chan struct{})
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); <-start; doCancel() }()
				go func() { defer wg.Done(); <-start; doFill() }()
				close(start)
				wg.Wait()
			}
			if (cancelErr == nil) == (fillErr == nil) {
				t.Fatalf("both/neither won: cancel=%v fill=%v", cancelErr, fillErr)
			}
			if cancelErr != nil && !errors.Is(cancelErr, paper.ErrTicketAlreadyFilled) {
				t.Fatal("unexpected cancellation failure", cancelErr)
			}
			if fillErr != nil && !errors.Is(fillErr, paper.ErrTicketCancelled) {
				t.Fatal("unexpected fill failure", fillErr)
			}
			if order == "cancel first" && cancelErr != nil || order == "fill first" && fillErr != nil {
				t.Fatal("wrong serial winner")
			}
			var nc, nf int
			if err := f.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM paper_order_cancellations),(SELECT count(*) FROM paper_order_fills)").Scan(&nc, &nf); err != nil {
				t.Fatal(err)
			}
			if nc+nf != 1 || f.revision(t) != before+1 {
				t.Fatalf("terminal state cancellations=%d fills=%d revision=%d", nc, nf, f.revision(t))
			}
		})
	}
}

func TestPaperCancellationReleasesInventoryWithoutRewritingHistory(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	ticket := cancellationTicket(t, f)
	runs := postgres.NewPaperRunRepository(f.db)
	original, err := runs.LoadPaperRun(ctx, f.req.RunID)
	if err != nil {
		t.Fatal(err)
	}
	accounts := apppaper.NewAccountSnapshotService(postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: f.at})
	before, err := accounts.Snapshot(ctx, f.req.ValidationID)
	if err != nil || before.FlatLedgerReady || before.Inventory.PendingTickets != 1 {
		t.Fatalf("before %+v %v", before, err)
	}
	cancels := postgres.NewPaperTicketCancellationRepository(f.db)
	s := apppaper.NewTicketCancellationService(postgres.NewPaperOrderTicketRepository(f.db), cancels, clock.FixedClock{Time: f.at})
	req := apppaper.CancelTicketRequest{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "operator", Reason: "withdraw"}
	first, err := s.Cancel(ctx, req)
	if err != nil || first.Replayed {
		t.Fatalf("first %+v %v", first, err)
	}
	after, err := accounts.Snapshot(ctx, f.req.ValidationID)
	if err != nil || !after.FlatLedgerReady || after.Inventory.PendingTickets != 0 || after.Inventory.CancelledTickets != 1 || after.Revision != before.Revision+1 || !after.RealizedEquity.Equal(before.RealizedEquity) {
		t.Fatalf("after %+v %v", after, err)
	}
	late := apppaper.NewTicketCancellationService(postgres.NewPaperOrderTicketRepository(f.db), cancels, clock.FixedClock{Time: f.at.Add(time.Hour)})
	retry, err := late.Cancel(ctx, req)
	if err != nil || !retry.Replayed || retry.Cancellation != first.Cancellation || f.revision(t) != after.Revision {
		t.Fatalf("retry %+v %v", retry, err)
	}
	req.Reason = "changed"
	if _, err := s.Cancel(ctx, req); !errors.Is(err, paper.ErrTicketCancellationConflict) {
		t.Fatal("changed audit accepted", err)
	}
	replayed, err := f.runner.Run(ctx, f.req)
	if err != nil || replayed.Receipt != *original.Receipt {
		t.Fatalf("historical receipt changed %+v %v", replayed, err)
	}
	stored, err := runs.LoadPaperRun(ctx, f.req.RunID)
	if err != nil || stored.Input.SHA256 != original.Input.SHA256 {
		t.Fatal("frozen input changed", err)
	}
	// Only a new explicit run may evaluate the freshly reconciled flat account.
	f.req.RunID = "fresh-after-cancel"
	next := cancellationTicket(t, f)
	if next.TicketID == ticket.TicketID {
		t.Fatal("cancelled ticket was reused")
	}
	active, err := postgres.NewPaperOrderTicketRepository(f.db).ListOrderTickets(ctx, paper.OrderTicketQuery{ValidationID: ticket.ValidationID, ExcludeCancelled: true, Limit: 1})
	if err != nil || len(active) != 1 || active[0].TicketID != next.TicketID {
		t.Fatalf("cancellation must be excluded before LIMIT %+v %v", active, err)
	}
	service := apppaper.NewService(nil, nil, apppaper.WithValidationRecordRepository(postgres.NewPaperValidationRepository(f.db)), apppaper.WithOrderTicketRepository(postgres.NewPaperOrderTicketRepository(f.db)), apppaper.WithOrderFillRepository(postgres.NewPaperOrderFillRepository(f.db)))
	pending, err := service.ListPendingOrderTickets(ctx, apppaper.ListPendingOrderTicketsRequest{ValidationID: ticket.ValidationID, Limit: 1, ScanLimit: 1})
	if err != nil || len(pending.Tickets) != 1 || pending.Tickets[0].TicketID != next.TicketID {
		t.Fatalf("pending %+v %v", pending, err)
	}
	if _, err := postgres.NewPaperOrderFillRepository(f.db).RecordOrderFill(ctx, cancellationFill(t, f, ticket)); !errors.Is(err, paper.ErrTicketCancelled) {
		t.Fatal("cancelled historical ticket filled", err)
	}
}

func TestPaperCancellationRemainsAvailableAfterRevocationAndValidationStop(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	ticket := cancellationTicket(t, f)
	if _, err := postgres.NewStrategyApprovalRepository(f.db).RevokePaperApproval(ctx, f.req.ApprovalID, strategy.ApprovalRevocation{RevokedAt: f.at, RevokedBy: "operator", Reason: "stop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, "UPDATE paper_validation_records SET status='CANCELLED',status_reason='stop',cancelled_at=$2 WHERE validation_id=$1", ticket.ValidationID, f.at); err != nil {
		t.Fatal(err)
	}
	before := f.revision(t)
	if _, _, err := postgres.NewPaperTicketCancellationRepository(f.db).CancelOrderTicket(ctx, cancellationEvent(f, ticket)); err != nil {
		t.Fatal("permission withdrawal must not prevent cancellation", err)
	}
	state, err := apppaper.NewAccountSnapshotService(postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: f.at}).Snapshot(ctx, ticket.ValidationID)
	if err != nil || state.FlatLedgerReady || state.Inventory.PendingTickets != 0 || state.Inventory.CancelledTickets != 1 || state.Revision != before+1 {
		t.Fatalf("cancellation reopened permission %+v %v", state, err)
	}
}

func TestPaperCancellationDoesNotResumeAnUnfinishedRun(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	ticket := f.prepare(t, f.req.RunID)[0]
	if _, err := postgres.NewPaperOrderTicketRepository(f.db).RecordOrderTicket(ctx, ticket); err != nil {
		t.Fatal(err)
	}
	if _, _, err := postgres.NewPaperTicketCancellationRepository(f.db).CancelOrderTicket(ctx, cancellationEvent(f, ticket)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Run(ctx, f.req); err == nil {
		t.Fatal("cancelled partial run automatically resumed")
	}
	record, err := postgres.NewPaperRunRepository(f.db).LoadPaperRun(ctx, f.req.RunID)
	if err != nil || record.Receipt != nil {
		t.Fatal("partial run acquired receipt", err)
	}
}

func TestPaperCancellationDatabaseGuards(t *testing.T) {
	for _, scenario := range []string{"update", "delete", "scope", "before ticket", "missing ticket", "rollback", "schema binding", "concurrent duplicate", "concurrent changed intent", "future snapshot"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			ticket := cancellationTicket(t, f)
			event := cancellationEvent(f, ticket)
			before := f.revision(t)
			repo := postgres.NewPaperTicketCancellationRepository(f.db)
			insert := func(w fenceSQLWriter, table string, c paper.TicketCancellation) error {
				_, err := w.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s(ticket_id,validation_id,cancelled_by,reason,cancelled_at) VALUES($1,$2,$3,$4,$5)", table), c.TicketID, c.ValidationID, c.CancelledBy, c.Reason, c.CancelledAt)
				return err
			}
			switch scenario {
			case "scope", "before ticket", "missing ticket":
				if scenario == "scope" {
					event.ValidationID = "foreign"
				}
				if scenario == "before ticket" {
					event.CancelledAt = ticket.CreatedAt.Add(-time.Microsecond)
				}
				if scenario == "missing ticket" {
					event.TicketID = "missing"
				}
				if err := insert(f.db, "paper_order_cancellations", event); err == nil {
					t.Fatal("invalid raw cancellation accepted")
				}
				if f.revision(t) != before {
					t.Fatal("rejected event changed revision")
				}
				return
			case "rollback":
				tx, err := f.db.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err := insert(tx, "paper_order_cancellations", event); err != nil {
					t.Fatal(err)
				}
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				if f.revision(t) != before {
					t.Fatal("rollback changed revision")
				}
				return
			case "schema binding":
				var scope string
				if err := f.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&scope); err != nil {
					t.Fatal(err)
				}
				conn, err := f.db.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err := conn.ExecContext(ctx, "SET search_path=pg_catalog"); err != nil {
					t.Fatal(err)
				}
				defer conn.ExecContext(context.Background(), fmt.Sprintf("SET search_path=%q", scope))
				if err := insert(conn, fmt.Sprintf("%q.paper_order_cancellations", scope), event); err != nil {
					t.Fatal(err)
				}
			case "concurrent duplicate", "concurrent changed intent":
				start := make(chan struct{})
				results := make(chan error, 2)
				var wg sync.WaitGroup
				for i := 0; i < 2; i++ {
					c := event
					c.CancelledAt = c.CancelledAt.Add(time.Duration(i) * time.Microsecond)
					if scenario == "concurrent changed intent" && i == 1 {
						c.Reason = "different"
					}
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
						defer cancel()
						_, _, err := repo.CancelOrderTicket(bounded, c)
						results <- err
					}()
				}
				close(start)
				wg.Wait()
				close(results)
				conflicts := 0
				for err := range results {
					if errors.Is(err, paper.ErrTicketCancellationConflict) {
						conflicts++
					} else if err != nil {
						t.Fatal(err)
					}
				}
				want := 0
				if scenario == "concurrent changed intent" {
					want = 1
				}
				if conflicts != want {
					t.Fatalf("conflicts=%d", conflicts)
				}
			case "future snapshot":
				event.CancelledAt = f.at.Add(time.Hour)
				fallthrough
			default:
				if _, _, err := repo.CancelOrderTicket(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			if f.revision(t) != before+1 {
				t.Fatal("actual event must advance revision exactly once")
			}
			if scenario == "update" || scenario == "delete" {
				q := "DELETE FROM paper_order_cancellations WHERE ticket_id=$1"
				if scenario == "update" {
					q = "UPDATE paper_order_cancellations SET reason=reason WHERE ticket_id=$1"
				}
				if _, err := f.db.ExecContext(ctx, q, ticket.TicketID); err == nil || !strings.Contains(err.Error(), "immutable") {
					t.Fatal("audit mutated", err)
				}
				if f.revision(t) != before+1 {
					t.Fatal("rejected mutation changed revision")
				}
			}
			if scenario == "future snapshot" {
				if _, err := apppaper.NewAccountSnapshotService(postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: f.at}).Snapshot(ctx, ticket.ValidationID); err == nil {
					t.Fatal("future cancellation made account usable")
				}
			}
		})
	}
}
