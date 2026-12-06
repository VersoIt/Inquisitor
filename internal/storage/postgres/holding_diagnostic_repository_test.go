package postgres_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/jackc/pgx/v5/pgconn"
)

func holdingDiagnosticValue(t *testing.T, run research.Run) research.HoldingDiagnostic {
	t.Helper()
	at := time.Date(2026, 12, 6, 0, 0, 0, 123456000, time.UTC)
	if run.RunID == "" {
		var err error
		run, err = research.NewPlannedRun(research.PlanInput{RunID: "diagnostic_source", HypothesisName: "diagnostic", HypothesisVersion: "v1", HypothesisContentSHA256: strings.Repeat("a", 64), Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at.Add(-time.Hour), WindowEnd: at, PlannedAt: at})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Envelope fixture only. Real evaluation/feature wiring is covered by CLI tests.
	raw, err := json.Marshal(map[string]any{"Version": research.HoldingWalkForwardVersion, "SourceRun": run, "SettingsSHA256": strings.Repeat("b", 64), "SourceSnapshot": research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: at, Isolation: "repeatable read", ReadOnly: true}, "ParameterStability": research.HoldingParameterStability{Version: research.HoldingParameterStabilityVersion}, "PaperTradingAllowed": false, "LiveTradingAllowed": false})
	if err != nil {
		t.Fatal(err)
	}
	d, err := research.NewHoldingDiagnostic("diagnostic_record_001", raw, at)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func diagnosticPostgresFixture(t *testing.T) (*sql.DB, research.HoldingDiagnostic) {
	t.Helper()
	db, _ := testutil.IsolatedPostgres(t)
	ctx := context.Background()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	h := testHypothesisRecord(t, at)
	if _, err := postgres.NewHypothesisRepository(db).UpsertHypotheses(ctx, []hypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	run, err := research.NewPlannedRun(research.PlanInput{RunID: "diagnostic_source", HypothesisName: h.Name, HypothesisVersion: h.Version, HypothesisContentSHA256: h.ContentSHA256, Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at.Add(-time.Hour), WindowEnd: at, PlannedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewResearchRunRepository(db).UpsertRuns(ctx, []research.Run{run}); err != nil {
		t.Fatal(err)
	}
	return db, holdingDiagnosticValue(t, run)
}

func TestHoldingDiagnosticPostgresPreservesExactEvidenceAndFirstTimestamp(t *testing.T) {
	db, d := diagnosticPostgresFixture(t)
	ctx := context.Background()
	repo := postgres.NewHoldingDiagnosticRepository(db)
	first, err := repo.RecordHoldingDiagnostic(ctx, d)
	if err != nil || !first.Inserted || first.DiagnosticID != d.DiagnosticID || !first.RecordedAt.Equal(d.RecordedAt) {
		t.Fatal(first, err)
	}
	retry := d
	retry.RecordedAt = retry.RecordedAt.Add(time.Hour)
	again, err := repo.RecordHoldingDiagnostic(ctx, retry)
	if err != nil || again.Inserted || !again.RecordedAt.Equal(first.RecordedAt) || again.ReportSHA256 != first.ReportSHA256 {
		t.Fatal("retry changed first evidence", again, err)
	}
	changed, err := research.NewHoldingDiagnostic(d.DiagnosticID, append(bytes.Clone(d.ReportJSON), ' '), retry.RecordedAt)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := repo.RecordHoldingDiagnostic(ctx, changed); !errors.Is(err, research.ErrHoldingDiagnosticConflict) || receipt != (research.HoldingDiagnosticReceipt{}) {
		t.Fatal("conflicting retry accepted", receipt, err)
	}
	got, err := repo.GetHoldingDiagnostic(ctx, d.DiagnosticID)
	if err != nil || !bytes.Equal(got.ReportJSON, d.ReportJSON) || got.ReportSHA256 != d.ReportSHA256 || !got.RecordedAt.Equal(d.RecordedAt) {
		t.Fatal("stored evidence changed", got, err)
	}
	got.ReportJSON[0] = '!'
	owned, err := repo.GetHoldingDiagnostic(ctx, d.DiagnosticID)
	if err != nil || !bytes.Equal(owned.ReportJSON, d.ReportJSON) {
		t.Fatal("read aliases stored bytes", err)
	}
	if _, err := repo.GetHoldingDiagnostic(ctx, "diagnostic_missing"); !errors.Is(err, research.ErrHoldingDiagnosticNotFound) {
		t.Fatal(err)
	}
	var results int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM research_results").Scan(&results); err != nil || results != 0 {
		t.Fatal("diagnostic wrote research result", results, err)
	}
	var status string
	if err := db.QueryRowContext(ctx, "SELECT status FROM research_runs WHERE run_id=$1", d.SourceRunID).Scan(&status); err != nil || status != string(research.StatusPlanned) {
		t.Fatal("diagnostic changed run status", status, err)
	}
}

func TestHoldingDiagnosticPostgresConcurrentIdenticalAndConflictingRetries(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint(different), func(t *testing.T) {
			db, base := diagnosticPostgresFixture(t)
			db.SetMaxOpenConns(8)
			repo := postgres.NewHoldingDiagnosticRepository(db)
			const workers = 8
			type outcome struct {
				receipt research.HoldingDiagnosticReceipt
				err     error
			}
			results := make(chan outcome, workers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				d := base
				d.RecordedAt = d.RecordedAt.Add(time.Duration(i) * time.Microsecond)
				if different {
					var err error
					d, err = research.NewHoldingDiagnostic(base.DiagnosticID, append(bytes.Clone(base.ReportJSON), bytes.Repeat([]byte(" "), i)...), d.RecordedAt)
					if err != nil {
						t.Fatal(err)
					}
				}
				wg.Add(1)
				go func(d research.HoldingDiagnostic) {
					defer wg.Done()
					<-start
					r, err := repo.RecordHoldingDiagnostic(context.Background(), d)
					results <- outcome{r, err}
				}(d)
			}
			close(start)
			wg.Wait()
			close(results)
			inserted, successes := 0, 0
			stored, err := repo.GetHoldingDiagnostic(context.Background(), base.DiagnosticID)
			if err != nil {
				t.Fatal(err)
			}
			for r := range results {
				if r.err != nil {
					if !different || !errors.Is(r.err, research.ErrHoldingDiagnosticConflict) || r.receipt != (research.HoldingDiagnosticReceipt{}) {
						t.Fatal(r.err)
					}
					continue
				}
				successes++
				if r.receipt.Inserted {
					inserted++
				}
				if !r.receipt.RecordedAt.Equal(stored.RecordedAt) || r.receipt.ReportSHA256 != stored.ReportSHA256 {
					t.Fatal("concurrent retry returned fictitious evidence", r.receipt)
				}
			}
			wantSuccesses := workers
			if different {
				wantSuccesses = 1
			}
			if inserted != 1 || successes != wantSuccesses {
				t.Fatal("wrong concurrent winners", inserted, successes)
			}
		})
	}
}

func TestHoldingDiagnosticPostgresRejectsMutationAndRawInvalidRecords(t *testing.T) {
	db, d := diagnosticPostgresFixture(t)
	ctx := context.Background()
	repo := postgres.NewHoldingDiagnosticRepository(db)
	if _, err := repo.RecordHoldingDiagnostic(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"UPDATE research_holding_diagnostics SET recorded_at=recorded_at", "DELETE FROM research_holding_diagnostics", "TRUNCATE research_holding_diagnostics", "DELETE FROM research_runs WHERE run_id='diagnostic_source'"} {
		_, err := db.ExecContext(ctx, statement)
		wantCode := "23514"
		if strings.Contains(statement, "research_runs") {
			wantCode = "23503"
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != wantCode {
			t.Fatal("mutation did not hit intended guard", statement, err)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*research.HoldingDiagnostic)
	}{
		{"hash", func(d *research.HoldingDiagnostic) { d.ReportSHA256 = strings.Repeat("0", 64) }},
		{"version", func(d *research.HoldingDiagnostic) { d.Version = "legacy" }},
		{"settings", func(d *research.HoldingDiagnostic) { d.SettingsSHA256 = strings.Repeat("c", 64) }},
		{"source", func(d *research.HoldingDiagnostic) { d.SourceRunID = "missing_source" }},
		{"permission", func(d *research.HoldingDiagnostic) {
			d.ReportJSON = bytes.Replace(d.ReportJSON, []byte(`"LiveTradingAllowed":false`), []byte(`"LiveTradingAllowed":true`), 1)
			sum := sha256.Sum256(d.ReportJSON)
			d.ReportSHA256 = hex.EncodeToString(sum[:])
		}},
		{"null_permission", func(d *research.HoldingDiagnostic) {
			d.ReportJSON = bytes.Replace(d.ReportJSON, []byte(`"LiveTradingAllowed":false`), []byte(`"LiveTradingAllowed":null`), 1)
			sum := sha256.Sum256(d.ReportJSON)
			d.ReportSHA256 = hex.EncodeToString(sum[:])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := d
			bad.DiagnosticID = "invalid_record_" + tc.name
			tc.change(&bad)
			_, err := db.ExecContext(ctx, `INSERT INTO research_holding_diagnostics (diagnostic_id,schema_version,source_run_id,settings_sha256,report_sha256,report_json,recorded_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`, bad.DiagnosticID, bad.Version, bad.SourceRunID, bad.SettingsSHA256, bad.ReportSHA256, bad.ReportJSON, bad.RecordedAt)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" && pgErr.Code != "23503" {
				t.Fatal("raw invalid record did not hit integrity guard", err)
			}
		})
	}
	got, err := repo.GetHoldingDiagnostic(ctx, d.DiagnosticID)
	if err != nil || !bytes.Equal(got.ReportJSON, d.ReportJSON) {
		t.Fatal("guard damaged original record", err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO research_holding_diagnostics (diagnostic_id,schema_version,source_run_id,settings_sha256,report_sha256,report_json,recorded_at) VALUES ('infinite_record_001',$1,$2,$3,$4,$5,'infinity')`, d.Version, d.SourceRunID, d.SettingsSHA256, d.ReportSHA256, d.ReportJSON)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatal("infinite audit time accepted", err)
	}
	reapplied, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations"))
	if err != nil || reapplied.Applied != 0 || reapplied.Skipped < 32 {
		t.Fatal("journal migration is not safely repeatable", reapplied, err)
	}
}
