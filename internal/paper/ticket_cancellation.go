package paper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrTicketCancellationNotFound = errors.New("paper ticket cancellation not found")
	ErrTicketCancellationConflict = errors.New("paper ticket cancellation conflicts with its first record")
	ErrTicketAlreadyFilled        = errors.New("filled paper ticket cannot be cancelled")
	ErrTicketCancelled            = errors.New("paper ticket is cancelled")
)

type TicketCancellation struct {
	TicketID, ValidationID, CancelledBy, Reason string
	CancelledAt                                 time.Time
}

type TicketCancellationStats struct{ Inserted, Skipped int }

type TicketCancellationRepository interface {
	LoadTicketCancellation(ctx context.Context, validationID, ticketID string) (TicketCancellation, error)
	// CancelOrderTicket must atomically refuse an already filled ticket, preserve
	// the first event on exact retry, and conflict on changed scope/actor/reason.
	CancelOrderTicket(context.Context, TicketCancellation) (TicketCancellation, TicketCancellationStats, error)
}

func ValidateTicketCancellationScope(validationID, ticketID string) error {
	for _, id := range []string{validationID, ticketID} {
		if id == "" || id != strings.TrimSpace(id) || len(id) > 256 {
			return fmt.Errorf("paper cancellation requires bounded trimmed validation and ticket IDs")
		}
	}
	return nil
}

func ValidateTicketCancellation(c TicketCancellation) error {
	if err := ValidateTicketCancellationScope(c.ValidationID, c.TicketID); err != nil {
		return err
	}
	if c.CancelledBy == "" || c.CancelledBy != strings.TrimSpace(c.CancelledBy) || len(c.CancelledBy) > 256 || c.Reason == "" || c.Reason != strings.TrimSpace(c.Reason) || len(c.Reason) > 2000 {
		return fmt.Errorf("paper cancellation requires a bounded trimmed operator and reason")
	}
	_, offset := c.CancelledAt.Zone()
	if c.CancelledAt.IsZero() || offset != 0 || !c.CancelledAt.Equal(c.CancelledAt.UTC().Truncate(time.Microsecond)) {
		return fmt.Errorf("paper cancellation requires UTC microsecond audit time")
	}
	return nil
}

func ValidateTicketCancellationForTicket(c TicketCancellation, t OrderTicket) error {
	if err := ValidateTicketCancellation(c); err != nil {
		return err
	}
	if err := ValidateOrderTicket(t); err != nil {
		return err
	}
	if c.TicketID != t.TicketID || c.ValidationID != t.ValidationID || c.CancelledAt.Before(t.CreatedAt) {
		return fmt.Errorf("paper cancellation identity or chronology differs from ticket")
	}
	return nil
}

func SameTicketCancellationRequest(a, b TicketCancellation) bool {
	return a.TicketID == b.TicketID && a.ValidationID == b.ValidationID && a.CancelledBy == b.CancelledBy && a.Reason == b.Reason
}
