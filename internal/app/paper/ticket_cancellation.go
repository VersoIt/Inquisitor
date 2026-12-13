package paper

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/clock"
	domain "github.com/VersoIt/Inquisitor/internal/paper"
)

type TicketCancellationService struct {
	tickets       domain.OrderTicketRepository
	cancellations domain.TicketCancellationRepository
	clock         clock.Clock
}

func NewTicketCancellationService(t domain.OrderTicketRepository, c domain.TicketCancellationRepository, value clock.Clock) *TicketCancellationService {
	return &TicketCancellationService{tickets: t, cancellations: c, clock: value}
}

type CancelTicketRequest struct{ TicketID, ValidationID, CancelledBy, Reason string }
type CancelTicketResult struct {
	Cancellation domain.TicketCancellation
	Replayed     bool
}
type InspectTicketCancellationResult struct {
	TicketID, ValidationID string
	Cancellation           *domain.TicketCancellation `json:",omitempty"`
}

func (s *TicketCancellationService) loadTicket(ctx context.Context, validationID, ticketID string) (domain.OrderTicket, error) {
	if err := ctx.Err(); err != nil {
		return domain.OrderTicket{}, err
	}
	if s == nil || s.tickets == nil || s.cancellations == nil || s.clock == nil {
		return domain.OrderTicket{}, fmt.Errorf("paper cancellation service requires tickets, cancellations and clock")
	}
	if err := domain.ValidateTicketCancellationScope(validationID, ticketID); err != nil {
		return domain.OrderTicket{}, err
	}
	rows, err := s.tickets.ListOrderTickets(ctx, domain.OrderTicketQuery{ValidationID: validationID, TicketID: ticketID, Limit: 2})
	if err != nil {
		return domain.OrderTicket{}, err
	}
	if len(rows) != 1 {
		return domain.OrderTicket{}, fmt.Errorf("cancellation requires one scoped stored ticket")
	}
	t := rows[0]
	if err := domain.ValidateOrderTicket(t); err != nil {
		return domain.OrderTicket{}, err
	}
	now := s.clock.Now()
	if t.TicketID != ticketID || t.ValidationID != validationID || t.CreatedAt.After(now) || now.IsZero() {
		return domain.OrderTicket{}, fmt.Errorf("cancellation ticket identity or chronology is invalid")
	}
	return t, nil
}

func (s *TicketCancellationService) Inspect(ctx context.Context, validationID, ticketID string) (InspectTicketCancellationResult, error) {
	t, err := s.loadTicket(ctx, validationID, ticketID)
	if err != nil {
		return InspectTicketCancellationResult{}, err
	}
	return s.inspectTicket(ctx, t)
}

func (s *TicketCancellationService) inspectTicket(ctx context.Context, t domain.OrderTicket) (InspectTicketCancellationResult, error) {
	validationID, ticketID := t.ValidationID, t.TicketID
	c, err := s.cancellations.LoadTicketCancellation(ctx, validationID, ticketID)
	if err != nil && !errors.Is(err, domain.ErrTicketCancellationNotFound) {
		return InspectTicketCancellationResult{}, err
	}
	out := InspectTicketCancellationResult{TicketID: ticketID, ValidationID: validationID}
	if err == nil {
		if err := s.check(c, t); err != nil {
			return InspectTicketCancellationResult{}, err
		}
		out.Cancellation = &c
	}
	if err := ctx.Err(); err != nil {
		return InspectTicketCancellationResult{}, err
	}
	return out, nil
}

func (s *TicketCancellationService) check(c domain.TicketCancellation, t domain.OrderTicket) error {
	if err := domain.ValidateTicketCancellationForTicket(c, t); err != nil {
		return err
	}
	if c.CancelledAt.After(s.clock.Now()) {
		return fmt.Errorf("paper cancellation is from the future")
	}
	return nil
}

func (s *TicketCancellationService) Cancel(ctx context.Context, req CancelTicketRequest) (CancelTicketResult, error) {
	if err := ctx.Err(); err != nil {
		return CancelTicketResult{}, err
	}
	if s == nil || s.clock == nil {
		return CancelTicketResult{}, fmt.Errorf("paper cancellation service is required")
	}
	c := domain.TicketCancellation{TicketID: req.TicketID, ValidationID: req.ValidationID, CancelledBy: req.CancelledBy, Reason: req.Reason, CancelledAt: s.clock.Now().UTC().Truncate(time.Microsecond)}
	if err := domain.ValidateTicketCancellation(c); err != nil {
		return CancelTicketResult{}, err
	}
	t, err := s.loadTicket(ctx, req.ValidationID, req.TicketID)
	if err != nil {
		return CancelTicketResult{}, err
	}
	if err := domain.ValidateTicketCancellationForTicket(c, t); err != nil {
		return CancelTicketResult{}, err
	}
	read := func() (domain.TicketCancellation, error) {
		saved, err := s.cancellations.LoadTicketCancellation(ctx, c.ValidationID, c.TicketID)
		if err != nil {
			return domain.TicketCancellation{}, err
		}
		if err := s.check(saved, t); err != nil {
			return domain.TicketCancellation{}, err
		}
		if !domain.SameTicketCancellationRequest(saved, c) {
			return domain.TicketCancellation{}, domain.ErrTicketCancellationConflict
		}
		return saved, nil
	}
	existing, err := read()
	if err == nil {
		if err := ctx.Err(); err != nil {
			return CancelTicketResult{}, err
		}
		return CancelTicketResult{Cancellation: existing, Replayed: true}, nil
	}
	if !errors.Is(err, domain.ErrTicketCancellationNotFound) {
		return CancelTicketResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return CancelTicketResult{}, err
	}
	saved, stats, err := s.cancellations.CancelOrderTicket(ctx, c)
	if err != nil {
		if ctx.Err() != nil {
			return CancelTicketResult{}, ctx.Err()
		}
		// A lost acknowledgement is success only after scoped immutable read-back.
		if recovered, readErr := read(); readErr == nil {
			if err := ctx.Err(); err != nil {
				return CancelTicketResult{}, err
			}
			return CancelTicketResult{Cancellation: recovered, Replayed: true}, nil
		}
		return CancelTicketResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return CancelTicketResult{}, err
	}
	if err := s.check(saved, t); err != nil {
		return CancelTicketResult{}, err
	}
	validStats := stats == (domain.TicketCancellationStats{Inserted: 1}) || stats == (domain.TicketCancellationStats{Skipped: 1})
	if !domain.SameTicketCancellationRequest(saved, c) || !validStats || stats.Inserted == 1 && !saved.CancelledAt.Equal(c.CancelledAt) {
		return CancelTicketResult{}, fmt.Errorf("invalid cancellation write acknowledgement")
	}
	return CancelTicketResult{Cancellation: saved, Replayed: stats.Skipped == 1}, nil
}
