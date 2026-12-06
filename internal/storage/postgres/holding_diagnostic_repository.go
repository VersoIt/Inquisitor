package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/VersoIt/Inquisitor/internal/research"
)

type HoldingDiagnosticRepository struct{ db *sql.DB }

func NewHoldingDiagnosticRepository(db *sql.DB) *HoldingDiagnosticRepository {
	return &HoldingDiagnosticRepository{db: db}
}

const holdingDiagnosticSelect = `SELECT diagnostic_id, schema_version, source_run_id, settings_sha256, report_sha256, report_json, recorded_at FROM research_holding_diagnostics WHERE diagnostic_id=$1`

func (r *HoldingDiagnosticRepository) RecordHoldingDiagnostic(ctx context.Context, d research.HoldingDiagnostic) (research.HoldingDiagnosticReceipt, error) {
	if err := ctx.Err(); err != nil {
		return research.HoldingDiagnosticReceipt{}, err
	}
	if err := research.ValidateHoldingDiagnostic(d); err != nil {
		return research.HoldingDiagnosticReceipt{}, err
	}
	if r == nil || r.db == nil {
		return research.HoldingDiagnosticReceipt{}, fmt.Errorf("holding diagnostic journal requires database")
	}
	// A second READ COMMITTED statement sees a concurrent winner after INSERT
	// waits on its unique key. A single insert/select CTE would share an old view.
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return research.HoldingDiagnosticReceipt{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO research_holding_diagnostics
        (diagnostic_id, schema_version, source_run_id, settings_sha256, report_sha256, report_json, recorded_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (diagnostic_id) DO NOTHING`,
		d.DiagnosticID, d.Version, d.SourceRunID, d.SettingsSHA256, d.ReportSHA256, d.ReportJSON, d.RecordedAt)
	if err != nil {
		return research.HoldingDiagnosticReceipt{}, fmt.Errorf("insert holding diagnostic: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return research.HoldingDiagnosticReceipt{}, fmt.Errorf("read holding diagnostic insert count: %w", err)
	}
	if n < 0 || n > 1 {
		return research.HoldingDiagnosticReceipt{}, fmt.Errorf("invalid holding diagnostic insert count: %d", n)
	}
	stored, err := scanHoldingDiagnostic(tx.QueryRowContext(ctx, holdingDiagnosticSelect, d.DiagnosticID))
	if err != nil {
		return research.HoldingDiagnosticReceipt{}, err
	}
	if stored.Version != d.Version || stored.SourceRunID != d.SourceRunID || stored.SettingsSHA256 != d.SettingsSHA256 || stored.ReportSHA256 != d.ReportSHA256 || !bytes.Equal(stored.ReportJSON, d.ReportJSON) {
		return research.HoldingDiagnosticReceipt{}, research.ErrHoldingDiagnosticConflict
	}
	if err := ctx.Err(); err != nil {
		return research.HoldingDiagnosticReceipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return research.HoldingDiagnosticReceipt{}, fmt.Errorf("commit holding diagnostic: %w", err)
	}
	return research.HoldingDiagnosticReceipt{DiagnosticID: stored.DiagnosticID, ReportSHA256: stored.ReportSHA256, RecordedAt: stored.RecordedAt, Inserted: n == 1}, nil
}

func (r *HoldingDiagnosticRepository) GetHoldingDiagnostic(ctx context.Context, id string) (research.HoldingDiagnostic, error) {
	if err := ctx.Err(); err != nil {
		return research.HoldingDiagnostic{}, err
	}
	if err := research.ValidateHoldingDiagnosticID(id); err != nil {
		return research.HoldingDiagnostic{}, err
	}
	if r == nil || r.db == nil {
		return research.HoldingDiagnostic{}, fmt.Errorf("holding diagnostic reader requires database")
	}
	return scanHoldingDiagnostic(r.db.QueryRowContext(ctx, holdingDiagnosticSelect, id))
}

func scanHoldingDiagnostic(row interface{ Scan(...any) error }) (research.HoldingDiagnostic, error) {
	var d research.HoldingDiagnostic
	if err := row.Scan(&d.DiagnosticID, &d.Version, &d.SourceRunID, &d.SettingsSHA256, &d.ReportSHA256, &d.ReportJSON, &d.RecordedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return research.HoldingDiagnostic{}, research.ErrHoldingDiagnosticNotFound
		}
		return research.HoldingDiagnostic{}, err
	}
	d.RecordedAt = d.RecordedAt.UTC()
	if err := research.ValidateHoldingDiagnostic(d); err != nil {
		return research.HoldingDiagnostic{}, fmt.Errorf("corrupt holding diagnostic: %w", err)
	}
	return d, nil
}
