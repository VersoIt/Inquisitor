package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/jackc/pgx/v5/pgconn"
)

func journalReaderDSN(t *testing.T, db *sql.DB, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("reader test requires PostgreSQL URL DSN", err)
	}
	schema := u.Query().Get("search_path")
	if !regexp.MustCompile(`^inquisitor_test_[a-f0-9]{16}$`).MatchString(schema) {
		t.Fatal("reader role must use the isolated test schema")
	}
	role := schema + "_reader"
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'reader_test_only'"); err != nil {
		t.Fatal("create isolated reader role (CREATEROLE is required for this integration test)", err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(ctx, "DROP OWNED BY "+role); err != nil {
			t.Error(err)
		}
		if _, err := db.ExecContext(ctx, "DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	for _, statement := range []string{"ALTER ROLE " + role + " SET default_transaction_read_only TO on", "GRANT USAGE ON SCHEMA " + schema + " TO " + role, "GRANT SELECT ON " + schema + ".research_holding_diagnostics TO " + role} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	u.User = url.UserPassword(role, "reader_test_only")
	return u.String()
}

func TestArchivedReportCommandWorksWithJournalOnlyReadPrivileges(t *testing.T) {
	db, dsn := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	f := testutil.PaperApproval(t)
	if _, err := postgres.NewHypothesisRepository(db).UpsertHypotheses(ctx, []hypothesis.Record{f.Evidence.Hypothesis}); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewResearchRunRepository(db).UpsertRuns(ctx, []research.Run{f.Evidence.Run}); err != nil {
		t.Fatal(err)
	}
	d := archivedDiagnostic(t)
	journal := postgres.NewHoldingDiagnosticRepository(db)
	if _, err := journal.RecordHoldingDiagnostic(ctx, d); err != nil {
		t.Fatal(err)
	}
	// Sources can evolve after capture. Export must retain the old bytes, not
	// regenerate a report from this changed source or require its read privileges.
	if _, err := db.ExecContext(ctx, `UPDATE research_runs SET notes_json='["changed after archive"]'::jsonb WHERE run_id=$1`, d.SourceRunID); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := db.QueryRowContext(ctx, "SELECT row_to_json(r)::text FROM research_runs r WHERE run_id=$1", d.SourceRunID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	readDSN := journalReaderDSN(t, db, dsn)
	readDB, err := postgres.Open(ctx, config.DatabaseConfig{DSN: readDSN, MaxOpenConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer readDB.Close()
	var mode string
	if err := readDB.QueryRowContext(ctx, "SHOW default_transaction_read_only").Scan(&mode); err != nil || mode != "on" {
		t.Fatal("reader is not read-only", mode, err)
	}
	for _, table := range []string{"research_runs", "hypotheses", "candles"} {
		var count int
		err := readDB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatal("reader unexpectedly has source access", table, err)
		}
	}
	t.Setenv("DATABASE_DSN", readDSN)
	for _, stage := range []string{"stdout_only", "file", "missing", "wrong_pin", "stdout_failure", "receipt_failure", "existing_file"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "recovered.json")
			args := []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-diagnostic-id", d.DiagnosticID, "-expected-sha256", d.ReportSHA256}
			if stage == "missing" {
				args[3] = "archive_missing_001"
			}
			if stage == "wrong_pin" {
				args[5] = strings.Repeat("0", 64)
			}
			if stage != "stdout_only" {
				args = append(args, "-report-path", path)
			}
			if stage == "existing_file" {
				if err := os.WriteFile(path, []byte("must remain unchanged"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out, diag bytes.Buffer
			var stdout io.Writer = &out
			var diagnostics io.Writer = &diag
			if stage == "stdout_failure" {
				stdout = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			if stage == "receipt_failure" {
				diagnostics = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			err := run(ctx, args, stdout, diagnostics)
			switch stage {
			case "stdout_only", "file":
				if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
					t.Fatal("export recomputed or changed bytes", err)
				}
			case "missing", "wrong_pin", "existing_file":
				want := research.ErrHoldingDiagnosticNotFound
				if stage == "wrong_pin" {
					want = research.ErrHoldingDiagnosticHashMismatch
				}
				if stage == "existing_file" {
					want = os.ErrExist
				}
				if !errors.Is(err, want) || out.Len() != 0 || diag.Len() != 0 {
					t.Fatal("failed export emitted evidence", err)
				}
			default:
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal("output failure hidden", err)
				}
				if stage == "receipt_failure" && !bytes.Equal(out.Bytes(), d.ReportJSON) {
					t.Fatal("receipt failure changed report")
				}
			}
			if stage == "stdout_only" || stage == "file" || stage == "stdout_failure" {
				if !strings.Contains(diag.String(), "diagnostic loaded:") || !strings.Contains(diag.String(), "sha256="+d.ReportSHA256) || !strings.Contains(diag.String(), "recorded_at="+d.RecordedAt.Format(time.RFC3339Nano)) {
					t.Fatal("missing original-identity receipt", diag.String())
				}
			}
			if stage == "file" || stage == "stdout_failure" || stage == "receipt_failure" {
				raw, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(raw, d.ReportJSON) {
					t.Fatal("recovered file lost exact bytes", err)
				}
			} else if stage == "existing_file" {
				raw, err := os.ReadFile(path)
				if err != nil || string(raw) != "must remain unchanged" {
					t.Fatal("existing report replaced", err)
				}
			} else if stage != "stdout_only" {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("failure published a file", err)
				}
			}
		})
	}
	var after string
	if err := db.QueryRowContext(ctx, "SELECT row_to_json(r)::text FROM research_runs r WHERE run_id=$1", d.SourceRunID).Scan(&after); err != nil || before != after {
		t.Fatal("export changed source run", err)
	}
	for table, expected := range map[string]int{"research_holding_diagnostics": 1, "research_results": 0, "paper_strategy_approvals": 0} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != expected {
			t.Fatal("export changed lifecycle journals", table, count, err)
		}
	}
	stored, err := journal.GetHoldingDiagnostic(ctx, d.DiagnosticID)
	if err != nil || !bytes.Equal(stored.ReportJSON, d.ReportJSON) || !stored.RecordedAt.Equal(d.RecordedAt) {
		t.Fatal("export changed archived evidence", err)
	}
}
