package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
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
	extra := make(map[string]research.HoldingDiagnostic)
	for _, kind := range []string{"legacy", "forged"} {
		var report app.HoldingWalkForwardResult
		if err := json.Unmarshal(d.ReportJSON, &report); err != nil {
			t.Fatal(err)
		}
		if kind == "legacy" {
			report.Validation = nil
		} else {
			report.Validation.Status = research.HoldingChecksPassed
		}
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		record, err := research.NewHoldingDiagnostic("archive_"+kind+"_001", raw, d.RecordedAt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := journal.RecordHoldingDiagnostic(ctx, record); err != nil {
			t.Fatal(err)
		}
		extra[kind] = record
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
	for _, stage := range []string{"stdout_only", "file", "missing", "wrong_pin", "stdout_failure", "receipt_failure", "existing_file", "verified", "verified_stdout_failure", "verification_legacy", "verification_forged"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "recovered.json")
			args := []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-diagnostic-id", d.DiagnosticID, "-expected-sha256", d.ReportSHA256}
			if strings.HasPrefix(stage, "verification_") {
				kind := strings.TrimPrefix(stage, "verification_")
				record := extra[kind]
				args[3], args[5] = record.DiagnosticID, record.ReportSHA256
			}
			if stage == "verified" || stage == "verified_stdout_failure" || strings.HasPrefix(stage, "verification_") {
				args = append(args, "-verify-review")
			}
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
			if stage == "stdout_failure" || stage == "verified_stdout_failure" {
				stdout = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			if stage == "receipt_failure" {
				diagnostics = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			err := run(ctx, args, stdout, diagnostics)
			switch stage {
			case "stdout_only", "file", "verified":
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
			case "verification_legacy", "verification_forged":
				if err == nil || out.Len() != 0 || diag.Len() != 0 {
					t.Fatal("false review emitted verified evidence", err)
				}
			default:
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal("output failure hidden", err)
				}
				if stage == "receipt_failure" && !bytes.Equal(out.Bytes(), d.ReportJSON) {
					t.Fatal("receipt failure changed report")
				}
			}
			if stage == "verified" || stage == "verified_stdout_failure" {
				if !strings.Contains(diag.String(), "review consistency verified:") || !strings.Contains(diag.String(), "review_status=INCONCLUSIVE") || !strings.Contains(diag.String(), "sha256="+d.ReportSHA256) {
					t.Fatal("missing scoped verification receipt", diag.String())
				}
			}
			if stage == "stdout_only" || stage == "file" || stage == "stdout_failure" {
				if !strings.Contains(diag.String(), "diagnostic loaded:") || !strings.Contains(diag.String(), "sha256="+d.ReportSHA256) || !strings.Contains(diag.String(), "recorded_at="+d.RecordedAt.Format(time.RFC3339Nano)) {
					t.Fatal("missing original-identity receipt", diag.String())
				}
			}
			if stage == "file" || stage == "stdout_failure" || stage == "receipt_failure" || stage == "verified" || stage == "verified_stdout_failure" {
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
	for table, expected := range map[string]int{"research_holding_diagnostics": 3, "research_results": 0, "paper_strategy_approvals": 0} {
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

func TestRequiredStatisticsExportUsesJournalOnlyRoleAndLeavesEvidenceUnchanged(t *testing.T) {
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
	journal := postgres.NewHoldingDiagnosticRepository(db)
	archives := []research.HoldingDiagnostic{fixedStatisticsDiagnostic(t), archivedDiagnostic(t), capturedTrainDiagnostic(t), modeledExecutionDiagnostic(t), sourceCandleDiagnostic(t), tradeActivityDiagnostic(t)}
	for _, d := range archives {
		if _, err := journal.RecordHoldingDiagnostic(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DATABASE_DSN", journalReaderDSN(t, db, dsn))
	for _, tc := range []struct {
		index   int
		strict  []string
		success bool
	}{
		{0, nil, true}, {1, nil, false},
		{2, []string{"-require-train-ledgers"}, true}, {0, []string{"-require-train-ledgers"}, false},
		{3, []string{"-require-train-ledgers", "-require-modeled-execution"}, true}, {2, []string{"-require-modeled-execution"}, false},
		{4, []string{"-require-source-candles"}, true}, {3, []string{"-require-source-candles"}, false},
		{5, []string{"-require-source-candles"}, true},
	} {
		d := archives[tc.index]
		path := filepath.Join(t.TempDir(), "strict-report.json")
		var out, diag bytes.Buffer
		args := []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-diagnostic-id", d.DiagnosticID, "-expected-sha256", d.ReportSHA256, "-verify-review", "-require-test-statistics", "-report-path", path}
		args = append(args, tc.strict...)
		err := run(ctx, args, &out, &diag)
		if tc.success {
			if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) || !strings.Contains(diag.String(), "test_summaries=2") || !strings.Contains(diag.String(), "test_trades=2") {
				t.Fatal("journal-only strict export failed", diag.String(), err)
			}
			if tc.index >= 2 && (!strings.Contains(diag.String(), "train_trades=4") || !strings.Contains(diag.String(), "train_summaries=4")) {
				t.Fatal("train verification scope lost", diag.String())
			}
			if tc.index >= 3 && !strings.Contains(diag.String(), "execution_trades=6") {
				t.Fatal("modeled execution coverage lost", diag.String())
			}
			if tc.index >= 4 && (!strings.Contains(diag.String(), "source_candles=1440") || !strings.Contains(diag.String(), "candle_reference_trades=6")) {
				t.Fatal("source candle coverage lost", diag.String())
			}
			if tc.index == 5 && !strings.Contains(diag.String(), "activity_samples=6") {
				t.Fatal("activity reconstruction coverage lost", diag.String())
			}
			file, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(file, d.ReportJSON) {
				t.Fatal("strict export changed bytes", err)
			}
		} else {
			if err == nil || !strings.Contains(err.Error(), "lacks frozen") || out.Len() != 0 || diag.Len() != 0 {
				t.Fatal("strict export accepted legacy statistics", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("legacy statistics published a file", err)
			}
		}
		stored, err := journal.GetHoldingDiagnostic(ctx, d.DiagnosticID)
		if err != nil || !bytes.Equal(stored.ReportJSON, d.ReportJSON) || !stored.RecordedAt.Equal(d.RecordedAt) {
			t.Fatal("strict export changed archive", err)
		}
	}
	for table, expected := range map[string]int{"research_holding_diagnostics": 6, "research_results": 0, "paper_strategy_approvals": 0} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != expected {
			t.Fatal("strict export changed lifecycle journals", table, count, err)
		}
	}
}
