package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

func TestResearchSnapshotLifecycleDiscardsFailedMetadata(t *testing.T) {
	for _, stage := range []string{"success", "begin", "pin", "callback", "commit", "isolation", "read-only", "empty time", "bad id"} {
		t.Run(stage, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			want := errors.New("snapshot failure")
			begin := mock.ExpectBegin()
			if stage == "begin" {
				begin.WillReturnError(want)
			} else {
				pin := mock.ExpectQuery("SELECT txid_current_snapshot")
				if stage == "pin" {
					pin.WillReturnError(want)
				} else {
					id, at, isolation, readOnly := "10:15:11,13", time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), "repeatable read", true
					switch stage {
					case "isolation":
						isolation = "read committed"
					case "read-only":
						readOnly = false
					case "empty time":
						at = time.Time{}
					case "bad id":
						id = "::"
					}
					pin.WillReturnRows(sqlmock.NewRows([]string{"id", "at", "isolation", "read_only"}).AddRow(id, at, isolation, readOnly))
				}
				if stage == "success" {
					mock.ExpectCommit()
				} else if stage == "commit" {
					mock.ExpectCommit().WillReturnError(want)
				} else {
					mock.ExpectRollback()
				}
			}
			calls := 0
			info, err := postgres.WithResearchReadSnapshot(context.Background(), db, func(s postgres.ResearchReadSources) error {
				calls++
				if s.Candles == nil || s.Hypotheses == nil || s.Runs == nil || s.Regimes == nil || s.Trades == nil || s.Orderbooks == nil {
					t.Fatal("incomplete source bundle")
				}
				if stage == "callback" {
					return want
				}
				return nil
			})
			if stage == "success" {
				if err != nil || info.Version != research.PostgresReadSnapshotVersion || info.ID != "10:15:11,13" || !info.ReadOnly || info.Isolation != "repeatable read" || calls != 1 {
					t.Fatal(info, err, calls)
				}
			} else {
				if err == nil || !reflect.DeepEqual(info, research.SourceReadSnapshot{}) {
					t.Fatal("partial snapshot metadata escaped", info, err)
				}
				if stage == "begin" || stage == "pin" || stage == "callback" || stage == "commit" {
					if !errors.Is(err, want) {
						t.Fatal("original failure lost", err)
					}
				}
				if stage != "callback" && stage != "commit" && calls != 0 {
					t.Fatal("callback reached an invalid snapshot")
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResearchSnapshotRejectsMalformedSnapshotIDs(t *testing.T) {
	for _, id := range []string{"", "::", "1:0:", "1:5:0", "1:5:5", "1:5:2,2", "1:5:3,2", "1:5:2,", "1:5:NaN", "1:18446744073709551616:", strings.Repeat("1", 65537)} {
		t.Run(id[:min(len(id), 30)], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT txid_current_snapshot").WillReturnRows(sqlmock.NewRows([]string{"id", "at", "isolation", "read_only"}).AddRow(id, time.Now(), "repeatable read", true))
			mock.ExpectRollback()
			info, err := postgres.WithResearchReadSnapshot(context.Background(), db, func(postgres.ResearchReadSources) error { t.Fatal("invalid ID reached callback"); return nil })
			if err == nil || info.ID != "" {
				t.Fatal("malformed metadata accepted", info, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResearchSnapshotClosedReadersCannotFallBackToPool(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT txid_current_snapshot").WillReturnRows(sqlmock.NewRows([]string{"id", "at", "isolation", "read_only"}).AddRow("10:10:", time.Now(), "repeatable read", true))
	mock.ExpectCommit()
	var escaped postgres.ResearchReadSources
	_, err = postgres.WithResearchReadSnapshot(context.Background(), db, func(s postgres.ResearchReadSources) error { escaped = s; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := escaped.Runs.ListRuns(context.Background(), research.Query{RunID: "source_run_0001"}); !errors.Is(err, sql.ErrTxDone) {
		t.Fatal("closed reader reached a new read view", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestResearchSnapshotCancellationBeforeBeginDoesNoIO(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = postgres.WithResearchReadSnapshot(ctx, db, func(postgres.ResearchReadSources) error { t.Fatal("canceled callback called"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.WithResearchReadSnapshot(context.Background(), nil, func(postgres.ResearchReadSources) error { return nil }); err == nil {
		t.Fatal("nil database accepted")
	}
	if _, err := postgres.WithResearchReadSnapshot(context.Background(), db, nil); err == nil {
		t.Fatal("nil callback accepted")
	}
}
