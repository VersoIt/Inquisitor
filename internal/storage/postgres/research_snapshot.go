package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"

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
	if visit == nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("research snapshot requires callback")
	}
	return WithResearchReadWorkers(ctx, db, 1, func(sources []ResearchReadSources) error {
		return visit(sources[0])
	})
}

// SET TRANSACTION SNAPSHOT requires a literal, not a bind parameter. Only
// interpolate an allowlisted server-generated export token, never caller input.
var snapshotToken = regexp.MustCompile(`^[0-9A-Fa-f]{1,16}-[0-9A-Fa-f]{1,16}-[0-9]{1,20}$`)

// WithResearchReadWorkers leases one connection per worker. Worker zero owns
// the exported snapshot and commits last. visit must join all readers on return.
func WithResearchReadWorkers(ctx context.Context, db *sql.DB, count int, visit func([]ResearchReadSources) error) (research.SourceReadSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	if db == nil || visit == nil || count < 1 || count > research.MaxHoldingScreenWorkers {
		return research.SourceReadSnapshot{}, fmt.Errorf("research snapshot requires database, bounded workers and callback")
	}
	if limit := db.Stats().MaxOpenConnections; limit > 0 && count > limit {
		return research.SourceReadSnapshot{}, fmt.Errorf("research workers exceed connection pool limit")
	}
	var info research.SourceReadSnapshot
	var token string
	txs := make([]*sql.Tx, count)
	sources := make([]ResearchReadSources, count)
	for i := range txs {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return research.SourceReadSnapshot{}, fmt.Errorf("begin research snapshot: %w", err)
		}
		defer tx.Rollback()
		txs[i] = tx
		if i > 0 {
			if _, err := tx.ExecContext(ctx, "SET TRANSACTION SNAPSHOT '"+token+"'"); err != nil {
				return research.SourceReadSnapshot{}, fmt.Errorf("import research snapshot: %w", err)
			}
		}
		view, err := pinResearchSnapshot(ctx, tx)
		if err != nil {
			return research.SourceReadSnapshot{}, err
		}
		if i == 0 {
			info = view
			if count > 1 {
				if err := tx.QueryRowContext(ctx, "SELECT pg_export_snapshot()").Scan(&token); err != nil {
					return research.SourceReadSnapshot{}, fmt.Errorf("export research snapshot: %w", err)
				}
				if !snapshotToken.MatchString(token) {
					return research.SourceReadSnapshot{}, fmt.Errorf("unexpected research snapshot token")
				}
			}
		} else if info.ID != view.ID {
			return research.SourceReadSnapshot{}, fmt.Errorf("research worker snapshot mismatch")
		}
		sources[i] = snapshotSources(tx)
	}
	if err := visit(sources); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	for i := len(txs) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return research.SourceReadSnapshot{}, err
		}
		if err := txs[i].Commit(); err != nil {
			return research.SourceReadSnapshot{}, fmt.Errorf("finish research snapshot: %w", err)
		}
	}
	return info, nil
}

func pinResearchSnapshot(ctx context.Context, tx *sql.Tx) (research.SourceReadSnapshot, error) {
	info := research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion}
	if err := tx.QueryRowContext(ctx, "SELECT txid_current_snapshot()::text, transaction_timestamp(), current_setting('transaction_isolation'), current_setting('transaction_read_only')::boolean").Scan(&info.ID, &info.StartedAt, &info.Isolation, &info.ReadOnly); err != nil {
		return research.SourceReadSnapshot{}, fmt.Errorf("pin research snapshot: %w", err)
	}
	if err := research.ValidateSourceReadSnapshot(info); err != nil {
		return research.SourceReadSnapshot{}, err
	}
	info.StartedAt = info.StartedAt.UTC()
	return info, nil
}

func snapshotSources(tx *sql.Tx) ResearchReadSources {
	reader := researchSnapshotDatabase{tx: tx}
	return ResearchReadSources{
		Hypotheses: &HypothesisRepository{db: reader},
		Runs:       &ResearchRunRepository{db: reader},
		Candles:    &CandleRepository{db: reader},
		Regimes:    &RegimeStateRepository{db: reader},
		Trades:     &PublicTradeRepository{db: reader},
		Orderbooks: &OrderbookSnapshotRepository{db: reader},
	}
}
