package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/jackc/pgx/v5/pgconn"
)

type PaperTicketCancellationRepository struct{ db *sql.DB }

func NewPaperTicketCancellationRepository(db *sql.DB) *PaperTicketCancellationRepository {
	return &PaperTicketCancellationRepository{db: db}
}

func (r *PaperTicketCancellationRepository) ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil || r.db == nil {
		return fmt.Errorf("paper cancellation repository requires database")
	}
	return nil
}

func (r *PaperTicketCancellationRepository) LoadTicketCancellation(ctx context.Context, validationID, ticketID string) (paper.TicketCancellation, error) {
	if err := r.ready(ctx); err != nil {
		return paper.TicketCancellation{}, err
	}
	if err := paper.ValidateTicketCancellationScope(validationID, ticketID); err != nil {
		return paper.TicketCancellation{}, err
	}
	var c paper.TicketCancellation
	err := r.db.QueryRowContext(ctx, `SELECT ticket_id,validation_id,cancelled_by,reason,cancelled_at FROM paper_order_cancellations WHERE ticket_id=$1 AND validation_id=$2`, ticketID, validationID).Scan(&c.TicketID, &c.ValidationID, &c.CancelledBy, &c.Reason, &c.CancelledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return paper.TicketCancellation{}, paper.ErrTicketCancellationNotFound
	}
	if err != nil {
		return paper.TicketCancellation{}, err
	}
	c.CancelledAt = c.CancelledAt.UTC()
	if err := paper.ValidateTicketCancellation(c); err != nil {
		return paper.TicketCancellation{}, err
	}
	if c.TicketID != ticketID || c.ValidationID != validationID {
		return paper.TicketCancellation{}, fmt.Errorf("cancellation read escaped requested scope")
	}
	return c, nil
}

func (r *PaperTicketCancellationRepository) CancelOrderTicket(ctx context.Context, c paper.TicketCancellation) (paper.TicketCancellation, paper.TicketCancellationStats, error) {
	if err := r.ready(ctx); err != nil {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, err
	}
	if err := paper.ValidateTicketCancellation(c); err != nil {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, err
	}
	result, err := r.db.ExecContext(ctx, `INSERT INTO paper_order_cancellations(ticket_id,validation_id,cancelled_by,reason,cancelled_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(ticket_id) DO NOTHING`, c.TicketID, c.ValidationID, c.CancelledBy, c.Reason, c.CancelledAt)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "paper_cancel_filled" {
			return paper.TicketCancellation{}, paper.TicketCancellationStats{}, paper.ErrTicketAlreadyFilled
		}
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, err
	}
	if n != 0 && n != 1 {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, fmt.Errorf("invalid cancellation write count")
	}
	saved, err := r.LoadTicketCancellation(ctx, c.ValidationID, c.TicketID)
	if err != nil {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, err
	}
	if !paper.SameTicketCancellationRequest(saved, c) {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, paper.ErrTicketCancellationConflict
	}
	if n == 1 && !saved.CancelledAt.Equal(c.CancelledAt) {
		return paper.TicketCancellation{}, paper.TicketCancellationStats{}, fmt.Errorf("cancellation insert acknowledgement changed audit time")
	}
	return saved, paper.TicketCancellationStats{Inserted: int(n), Skipped: 1 - int(n)}, nil
}
