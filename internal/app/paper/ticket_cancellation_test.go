package paper_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/paper"
)

type cancellationMemory struct {
	saved             *paper.TicketCancellation
	readErr, writeErr error
	writes            int
	commit            bool
	afterWrite        func()
	afterRead         func()
	ack               func(paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats)
}

func (r *cancellationMemory) LoadTicketCancellation(ctx context.Context, v, id string) (paper.TicketCancellation, error) {
	if err := ctx.Err(); err != nil {
		return paper.TicketCancellation{}, err
	}
	if r.readErr != nil {
		return paper.TicketCancellation{}, r.readErr
	}
	if r.afterRead != nil {
		r.afterRead()
	}
	if r.saved == nil {
		return paper.TicketCancellation{}, paper.ErrTicketCancellationNotFound
	}
	return *r.saved, nil
}
func (r *cancellationMemory) CancelOrderTicket(_ context.Context, c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats, error) {
	r.writes++
	if r.commit {
		copy := c
		r.saved = &copy
	}
	if r.afterWrite != nil {
		r.afterWrite()
	}
	if r.writeErr != nil {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, r.writeErr
	}
	if r.ack != nil {
		saved, stats := r.ack(c)
		return saved, stats, nil
	}
	return c, paper.TicketCancellationStats{Inserted: 1}, nil
}

func TestTicketCancellationServicePreservesFirstEventAndConflictsOnChangedIntent(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	ticket := appOrderTicket(now.Add(-time.Hour))
	tickets := &fakeOrderTicketRepository{tickets: []paper.OrderTicket{ticket}}
	repo := &cancellationMemory{commit: true}
	req := apppaper.CancelTicketRequest{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "operator", Reason: "stale decision"}
	s := apppaper.NewTicketCancellationService(tickets, repo, clock.FixedClock{Time: now})
	state, err := s.Inspect(context.Background(), req.ValidationID, req.TicketID)
	if err != nil || state.Cancellation != nil || repo.writes != 0 {
		t.Fatalf("initial inspection %+v %v", state, err)
	}
	first, err := s.Cancel(context.Background(), req)
	if err != nil || first.Replayed || repo.writes != 1 || !first.Cancellation.CancelledAt.Equal(now) {
		t.Fatalf("first %+v %v", first, err)
	}
	s = apppaper.NewTicketCancellationService(tickets, repo, clock.FixedClock{Time: now.Add(time.Hour)})
	got, err := s.Cancel(context.Background(), req)
	if err != nil || !got.Replayed || got.Cancellation != first.Cancellation || repo.writes != 1 {
		t.Fatalf("retry %+v %v", got, err)
	}
	state, err = s.Inspect(context.Background(), req.ValidationID, req.TicketID)
	if err != nil || state.Cancellation == nil || *state.Cancellation != first.Cancellation {
		t.Fatalf("inspect %+v %v", state, err)
	}
	for _, field := range []string{"actor", "reason"} {
		t.Run(field, func(t *testing.T) {
			changed := req
			if field == "actor" {
				changed.CancelledBy = "other"
			} else {
				changed.Reason = "other"
			}
			got, err := s.Cancel(context.Background(), changed)
			if !errors.Is(err, paper.ErrTicketCancellationConflict) || !reflect.DeepEqual(got, apppaper.CancelTicketResult{}) || repo.writes != 1 {
				t.Fatalf("conflict %+v %v", got, err)
			}
		})
	}
	for _, q := range tickets.queries {
		if q.ValidationID != req.ValidationID || q.TicketID != req.TicketID || q.Limit != 2 || q.ExcludeCancelled {
			t.Fatalf("escaped historical scope %+v", q)
		}
	}
}

func TestTicketCancellationServiceWriteFailuresAndUntrustedAcknowledgements(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	ticket := appOrderTicket(now.Add(-time.Hour))
	boom := errors.New("write unavailable")
	for _, tc := range []struct {
		name              string
		commit            bool
		writeErr          error
		cancel            bool
		ack               func(paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats)
		success, replayed bool
	}{
		{name: "normal", commit: true, success: true},
		{name: "lost acknowledgement", commit: true, writeErr: boom, success: true, replayed: true},
		{name: "no commit", writeErr: boom},
		{name: "filled", writeErr: paper.ErrTicketAlreadyFilled},
		{name: "cancelled context after commit", commit: true, cancel: true},
		{name: "zero stats", ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			return c, paper.TicketCancellationStats{}
		}},
		{name: "double stats", ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			return c, paper.TicketCancellationStats{Inserted: 1, Skipped: 1}
		}},
		{name: "changed actor", ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			c.CancelledBy = "other"
			return c, paper.TicketCancellationStats{Inserted: 1}
		}},
		{name: "foreign ticket", ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			c.TicketID = "foreign"
			return c, paper.TicketCancellationStats{Inserted: 1}
		}},
		{name: "changed insert time", ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			c.CancelledAt = c.CancelledAt.Add(-time.Minute)
			return c, paper.TicketCancellationStats{Inserted: 1}
		}},
		{name: "concurrent exact replay", success: true, replayed: true, ack: func(c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats) {
			c.CancelledAt = c.CancelledAt.Add(-time.Minute)
			return c, paper.TicketCancellationStats{Skipped: 1}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repo := &cancellationMemory{commit: tc.commit, writeErr: tc.writeErr, ack: tc.ack}
			if tc.cancel {
				repo.afterWrite = cancel
			}
			s := apppaper.NewTicketCancellationService(&fakeOrderTicketRepository{tickets: []paper.OrderTicket{ticket}}, repo, clock.FixedClock{Time: now})
			req := apppaper.CancelTicketRequest{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "operator", Reason: "stale"}
			got, err := s.Cancel(ctx, req)
			if (err == nil) != tc.success || tc.success && got.Replayed != tc.replayed || !tc.success && !reflect.DeepEqual(got, apppaper.CancelTicketResult{}) || repo.writes != 1 {
				t.Fatalf("result %+v %v writes=%d", got, err, repo.writes)
			}
			if tc.cancel {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				repo.afterWrite = nil
				retry, err := s.Cancel(context.Background(), req)
				if err != nil || !retry.Replayed || repo.writes != 1 {
					t.Fatalf("recovery %+v %v", retry, err)
				}
			}
		})
	}
}

func TestTicketCancellationServiceRejectsUnsafeReadsBeforeWrites(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	for _, scenario := range []string{"missing ticket", "duplicate ticket", "future ticket", "invalid ticket", "read unavailable", "foreign cancellation", "future cancellation", "cancellation before ticket", "zero clock", "nil tickets", "nil cancellations", "nil clock", "nil service", "cancelled context", "cancelled after read"} {
		t.Run(scenario, func(t *testing.T) {
			ticket := appOrderTicket(now.Add(-time.Hour))
			tickets := &fakeOrderTicketRepository{tickets: []paper.OrderTicket{ticket}}
			repo := &cancellationMemory{commit: true}
			req := apppaper.CancelTicketRequest{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "operator", Reason: "stale"}
			var value clock.Clock = clock.FixedClock{Time: now}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch scenario {
			case "missing ticket":
				tickets.tickets = nil
			case "duplicate ticket":
				tickets.tickets = append(tickets.tickets, ticket)
			case "future ticket":
				tickets.tickets[0].CreatedAt = now.Add(time.Hour)
			case "invalid ticket":
				tickets.tickets[0].Symbol = ""
			case "read unavailable":
				repo.readErr = errors.New("unavailable")
			case "foreign cancellation", "future cancellation", "cancellation before ticket":
				c := paper.TicketCancellation{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: req.CancelledBy, Reason: req.Reason, CancelledAt: now}
				if scenario == "foreign cancellation" {
					c.ValidationID = "foreign"
				}
				if scenario == "future cancellation" {
					c.CancelledAt = now.Add(time.Hour)
				}
				if scenario == "cancellation before ticket" {
					c.CancelledAt = ticket.CreatedAt.Add(-time.Second)
				}
				repo.saved = &c
			case "zero clock":
				value = clock.FixedClock{}
			case "nil clock":
				value = nil
			case "cancelled context":
				cancel()
			case "cancelled after read":
				repo.afterRead = cancel
			}
			var ticketRepo paper.OrderTicketRepository = tickets
			var cancelRepo paper.TicketCancellationRepository = repo
			if scenario == "nil tickets" {
				ticketRepo = nil
			}
			if scenario == "nil cancellations" {
				cancelRepo = nil
			}
			s := apppaper.NewTicketCancellationService(ticketRepo, cancelRepo, value)
			if scenario == "nil service" {
				s = nil
			}
			got, err := s.Cancel(ctx, req)
			if err == nil || !reflect.DeepEqual(got, apppaper.CancelTicketResult{}) || repo.writes != 0 {
				t.Fatalf("unsafe cancellation %+v %v", got, err)
			}
			state, err := s.Inspect(ctx, req.ValidationID, req.TicketID)
			if err == nil || !reflect.DeepEqual(state, apppaper.InspectTicketCancellationResult{}) || repo.writes != 0 {
				t.Fatalf("unsafe inspection %+v %v", state, err)
			}
		})
	}
}
