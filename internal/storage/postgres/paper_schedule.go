package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/strategy"
)

func (r *PaperRunRepository) LatestPaperRunID(ctx context.Context, validationID string) (string, error) {
	if err := r.ready(ctx); err != nil {
		return "", err
	}
	var id string
	err := r.db.QueryRowContext(ctx, `SELECT run_id FROM paper_signal_runs
 WHERE validation_id=$1 ORDER BY created_at DESC,run_id DESC LIMIT 1`, validationID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, strategy.ValidatePaperRunID(id)
}

// A close by itself is not terminal: interrupted accounting needs another tick.
func (r *PaperRunRepository) PaperTicketFinishedAt(ctx context.Context, validationID, ticketID string) (time.Time, error) {
	if err := r.ready(ctx); err != nil {
		return time.Time{}, err
	}
	var n int
	var at sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT count(*),max(finished) FROM (
 SELECT cancelled_at AS finished FROM paper_order_cancellations WHERE validation_id=$1 AND ticket_id=$2
 UNION ALL
 SELECT e.recorded_at FROM paper_position_closes c JOIN paper_equity_events e
 ON e.validation_id=c.validation_id AND e.close_id=c.close_id AND e.position_id=c.position_id
 WHERE c.validation_id=$1 AND c.ticket_id=$2
 ) AS terminal`, validationID, ticketID).Scan(&n, &at)
	if err != nil {
		return time.Time{}, err
	}
	if n > 1 || (n == 1 && !at.Valid) {
		return time.Time{}, fmt.Errorf("inconsistent paper ticket termination")
	}
	return at.Time.UTC(), nil
}

// This cheap readiness check is a hint, not authorization. The subsequent
// repeatable-read observation validates the latest facts and exact candle.
func (r *PaperRunRepository) PaperCandleReady(ctx context.Context, s strategy.PaperMarketScope, close, bookSince time.Time) (bool, error) {
	if err := r.ready(ctx); err != nil {
		return false, err
	}
	var ready bool
	err := r.db.QueryRowContext(ctx, `SELECT
 EXISTS (SELECT 1 FROM candles WHERE exchange=$1 AND category=$2 AND symbol=$3 AND interval=$4 AND close_time=$5 AND is_closed)
 AND EXISTS (SELECT 1 FROM regime_states WHERE exchange=$1 AND category=$2 AND symbol=$3 AND interval=$4 AND close_time=$5)
 AND EXISTS (SELECT 1 FROM orderbook_snapshots WHERE exchange=$1 AND category=$2 AND symbol=$3 AND exchange_time>=$6)`,
		s.Exchange, s.Category, s.Symbol, s.Interval, close.UTC(), bookSince.UTC()).Scan(&ready)
	return ready, err
}
