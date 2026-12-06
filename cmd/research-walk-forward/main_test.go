package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

func TestWalkForwardFlagsRejectUnsafeInputBeforeConfigOrDatabase(t *testing.T) {
	valid := []string{"-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2,4"}
	for _, extra := range [][]string{{"-train-bars", "0"}, {"-test-bars", "0"}, {"-holdings", "2,1"}, {"-holdings", "1,1"}, {"-holdings", "1,101"}, {"-holdings", "1"}, {"-min-train-trades", "201"}, {"-timeout", "0s"}, {"-timeout", "31m"}, {"-feature-lookback", "-1s"}, {"-quantity", "1e2147483647"}, {"-quantity", "NaN"}, {"-quantity", "0"}, {"-unknown"}, {"positional"}} {
		args := append(append([]string(nil), valid...), extra...)
		if _, err := parseOptions(args); err == nil {
			t.Fatal("unsafe flags accepted", extra)
		}
	}
	if _, err := parseOptions(valid); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml"}, &out); err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "run-id") {
		t.Fatal("invalid flags reached config I/O", err)
	}
}

type fakeHoldingRunner struct{ err error }

func (r fakeHoldingRunner) EvaluateHoldingWalkForward(context.Context, app.HoldingWalkForwardRequest) (app.HoldingWalkForwardResult, error) {
	return app.HoldingWalkForwardResult{}, r.err
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWalkForwardCommandPreservesReadAndOutputErrors(t *testing.T) {
	want := errors.New("source read failed")
	var out bytes.Buffer
	if err := execute(context.Background(), fakeHoldingRunner{err: want}, app.HoldingWalkForwardRequest{}, &out); !errors.Is(err, want) || out.Len() != 0 {
		t.Fatal("read failure became a report", err)
	}
	if err := execute(context.Background(), fakeHoldingRunner{}, app.HoldingWalkForwardRequest{}, failingWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("output failure hidden", err)
	}
}

func TestWalkForwardHelpDoesNotReadConfigOrDatabase(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-help"}, &out); err != nil || !strings.Contains(out.String(), "train-bars") || !strings.Contains(out.String(), "holdings") {
		t.Fatal("help unavailable", err)
	}
}

type snapshotOutput func([]byte) (int, error)

func (w snapshotOutput) Write(p []byte) (int, error) { return w(p) }

func TestWalkForwardJSONIsEmittedOnlyAfterSnapshotCommit(t *testing.T) {
	for _, stage := range []string{"success", "begin", "pin", "evaluation", "commit"} {
		t.Run(stage, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			want := errors.New("snapshot pipeline failed")
			begin := mock.ExpectBegin()
			if stage == "begin" {
				begin.WillReturnError(want)
			} else {
				pin := mock.ExpectQuery("SELECT txid_current_snapshot")
				if stage == "pin" {
					pin.WillReturnError(want)
				} else {
					pin.WillReturnRows(sqlmock.NewRows([]string{"id", "at", "isolation", "read_only"}).AddRow("10:12:10", time.Now(), "repeatable read", true))
				}
				switch stage {
				case "pin", "evaluation":
					mock.ExpectRollback()
				case "commit":
					mock.ExpectCommit().WillReturnError(want)
				default:
					mock.ExpectCommit()
				}
			}
			calls := 0
			runner := snapshotHoldingRunner{db: db, newRunner: func(sources postgres.ResearchReadSources) holdingRunner {
				calls++
				if sources.Candles == nil || sources.Trades == nil || sources.Orderbooks == nil || sources.Hypotheses == nil || sources.Runs == nil || sources.Regimes == nil {
					t.Fatal("snapshot source missing")
				}
				if stage == "evaluation" {
					return fakeHoldingRunner{err: want}
				}
				return fakeHoldingRunner{}
			}}
			var out bytes.Buffer
			writer := snapshotOutput(func(p []byte) (int, error) {
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal("JSON written before transaction finalized", err)
				}
				return out.Write(p)
			})
			err = execute(context.Background(), runner, app.HoldingWalkForwardRequest{}, writer)
			if stage == "success" {
				if err != nil || !strings.Contains(out.String(), `"SourceSnapshot"`) || !strings.Contains(out.String(), `"read_only": true`) {
					t.Fatal(out.String(), err)
				}
			} else if !errors.Is(err, want) || out.Len() != 0 {
				t.Fatal("failed snapshot produced JSON", out.String(), err)
			}
			if (stage == "begin" || stage == "pin") && calls != 0 {
				t.Fatal("evaluation started before pinning source")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
