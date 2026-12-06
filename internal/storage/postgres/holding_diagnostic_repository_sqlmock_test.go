package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

func diagnosticRows(d research.HoldingDiagnostic) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "version", "run", "settings", "hash", "report", "at"}).AddRow(d.DiagnosticID, d.Version, d.SourceRunID, d.SettingsSHA256, d.ReportSHA256, d.ReportJSON, d.RecordedAt)
}

func TestHoldingDiagnosticTransactionFailureMatrixDiscardsReceipts(t *testing.T) {
	for _, stage := range []string{"inserted", "duplicate", "begin", "insert", "count", "count_bounds", "read", "missing", "corrupt", "conflict", "commit"} {
		t.Run(stage, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			d := holdingDiagnosticValue(t, research.Run{})
			failure := errors.New("journal storage failed")
			begin := mock.ExpectBegin()
			if stage == "begin" {
				begin.WillReturnError(failure)
			} else {
				insert := mock.ExpectExec("INSERT INTO research_holding_diagnostics")
				switch stage {
				case "insert":
					insert.WillReturnError(failure)
				case "count":
					insert.WillReturnResult(sqlmock.NewErrorResult(failure))
				case "count_bounds":
					insert.WillReturnResult(sqlmock.NewResult(0, 2))
				case "duplicate", "conflict":
					insert.WillReturnResult(sqlmock.NewResult(0, 0))
				default:
					insert.WillReturnResult(sqlmock.NewResult(0, 1))
				}
				if stage != "insert" && stage != "count" && stage != "count_bounds" {
					read := mock.ExpectQuery("SELECT diagnostic_id, schema_version")
					switch stage {
					case "read":
						read.WillReturnError(failure)
					case "missing":
						read.WillReturnError(sql.ErrNoRows)
					case "corrupt":
						bad := d
						bad.ReportSHA256 = "invalid"
						read.WillReturnRows(diagnosticRows(bad))
					case "conflict":
						other, err := research.NewHoldingDiagnostic(d.DiagnosticID, append(append([]byte(nil), d.ReportJSON...), ' '), d.RecordedAt)
						if err != nil {
							t.Fatal(err)
						}
						read.WillReturnRows(diagnosticRows(other))
					default:
						read.WillReturnRows(diagnosticRows(d))
					}
				}
				if stage == "inserted" || stage == "duplicate" {
					mock.ExpectCommit()
				} else if stage == "commit" {
					mock.ExpectCommit().WillReturnError(failure)
				} else {
					mock.ExpectRollback()
				}
			}
			got, err := postgres.NewHoldingDiagnosticRepository(db).RecordHoldingDiagnostic(context.Background(), d)
			if stage == "inserted" || stage == "duplicate" {
				if err != nil || got.DiagnosticID != d.DiagnosticID || got.Inserted != (stage == "inserted") {
					t.Fatal(got, err)
				}
			} else {
				if err == nil || got != (research.HoldingDiagnosticReceipt{}) {
					t.Fatal("failed transaction leaked receipt", got, err)
				}
				if stage == "begin" || stage == "insert" || stage == "count" || stage == "read" || stage == "commit" {
					if !errors.Is(err, failure) {
						t.Fatal("original failure lost", err)
					}
				}
				if stage == "conflict" && !errors.Is(err, research.ErrHoldingDiagnosticConflict) {
					t.Fatal(err)
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHoldingDiagnosticRejectsUnsafeInputBeforeDatabaseAndValidatesReads(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := postgres.NewHoldingDiagnosticRepository(db)
	d := holdingDiagnosticValue(t, research.Run{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := repo.RecordHoldingDiagnostic(ctx, d); !errors.Is(err, context.Canceled) || got != (research.HoldingDiagnosticReceipt{}) {
		t.Fatal(got, err)
	}
	if _, err := repo.RecordHoldingDiagnostic(context.Background(), research.HoldingDiagnostic{}); err == nil {
		t.Fatal("invalid record accessed database")
	}
	if _, err := repo.GetHoldingDiagnostic(ctx, d.DiagnosticID); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := repo.GetHoldingDiagnostic(context.Background(), "invalid"); err == nil {
		t.Fatal("invalid lookup accessed database")
	}
	for _, stage := range []string{"valid", "missing", "corrupt", "read"} {
		query := mock.ExpectQuery("SELECT diagnostic_id, schema_version")
		switch stage {
		case "valid":
			query.WillReturnRows(diagnosticRows(d))
		case "missing":
			query.WillReturnError(sql.ErrNoRows)
		case "corrupt":
			bad := d
			bad.ReportJSON = []byte("{}")
			query.WillReturnRows(diagnosticRows(bad))
		case "read":
			query.WillReturnError(errors.New("read failed"))
		}
		got, err := repo.GetHoldingDiagnostic(context.Background(), d.DiagnosticID)
		if stage == "valid" {
			if err != nil || !reflect.DeepEqual(got, d) {
				t.Fatal(got, err)
			}
		} else if err == nil || !reflect.DeepEqual(got, research.HoldingDiagnostic{}) {
			t.Fatal("invalid stored evidence escaped", got, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
