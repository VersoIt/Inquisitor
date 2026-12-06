package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
)

// repositoryDatabase preserves normal write transactions while allowing snapshot
// readers to reuse the same query/scan code without exposing the underlying tx.
type repositoryDatabase interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

var ErrResearchSnapshotWrite = errors.New("research snapshot sources are read-only")

type researchSnapshotDatabase struct{ tx *sql.Tx }

func (d researchSnapshotDatabase) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, ErrResearchSnapshotWrite
}

func (d researchSnapshotDatabase) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.tx.QueryContext(ctx, query, args...)
}

type ResearchReadSources struct {
	Hypotheses hypothesis.Repository
	Runs       research.Repository
	Candles    marketdata.CandleRepository
	Regimes    regime.Repository
	Trades     marketdata.PublicTradeRepository
	Orderbooks marketdata.OrderbookSnapshotRepository
}

// WithResearchReadSnapshot pins the read view before calling visit. All supplied
// sources share one read-only transaction; escaped readers fail after it closes.
// Metadata is returned only after successful commit, never on a partial failure.
func WithResearchReadSnapshot(ctx context.Context, db *sql.DB, visit func(ResearchReadSources) error) (research.SourceReadSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	if db == nil || visit == nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("research snapshot requires database and callback")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("begin research snapshot: %w", err)
	}
	defer tx.Rollback()
	info := research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion}
	if err := tx.QueryRowContext(ctx, "SELECT txid_current_snapshot()::text, transaction_timestamp(), current_setting('transaction_isolation'), current_setting('transaction_read_only')::boolean").Scan(&info.ID, &info.StartedAt, &info.Isolation, &info.ReadOnly); err != nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("pin research snapshot: %w", err)
	}
	if !validResearchSnapshotID(info.ID) || info.StartedAt.IsZero() || info.Isolation != "repeatable read" || !info.ReadOnly {
		return research.SourceReadSnapshot{}, fmt.Errorf("invalid research snapshot metadata")
	}
	info.StartedAt = info.StartedAt.UTC()
	reader := researchSnapshotDatabase{tx: tx}
	sources := ResearchReadSources{
		Hypotheses: &HypothesisRepository{db: reader},
		Runs:       &ResearchRunRepository{db: reader},
		Candles:    &CandleRepository{db: reader},
		Regimes:    &RegimeStateRepository{db: reader},
		Trades:     &PublicTradeRepository{db: reader},
		Orderbooks: &OrderbookSnapshotRepository{db: reader},
	}
	if err := visit(sources); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("finish research snapshot: %w", err)
	}
	return info, nil
}

func validResearchSnapshotID(id string) bool {
	if len(id) == 0 || len(id) > 65536 || strings.Trim(id, "0123456789:,") != "" {
		return false
	}
	parts := strings.Split(id, ":")
	if len(parts) != 3 {
		return false
	}
	min, e1 := strconv.ParseUint(parts[0], 10, 64)
	max, e2 := strconv.ParseUint(parts[1], 10, 64)
	if e1 != nil || e2 != nil || min > max {
		return false
	}
	if parts[2] == "" {
		return true
	}
	var previous uint64
	for i, raw := range strings.Split(parts[2], ",") {
		xid, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || xid < min || xid >= max || i > 0 && xid <= previous {
			return false
		}
		previous = xid
	}
	return true
}
