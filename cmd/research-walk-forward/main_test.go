package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

func TestWalkForwardFlagsRejectUnsafeInputBeforeConfigOrDatabase(t *testing.T) {
	valid := []string{"-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2,4"}
	for _, extra := range [][]string{{"-train-bars", "0"}, {"-test-bars", "0"}, {"-holdings", "2,1"}, {"-holdings", "1,1"}, {"-holdings", "1,101"}, {"-holdings", "1"}, {"-min-train-trades", "201"}, {"-timeout", "0s"}, {"-timeout", "31m"}, {"-feature-lookback", "-1s"}, {"-quantity", "1e2147483647"}, {"-quantity", "NaN"}, {"-quantity", "0"}, {"-report-path", " "}, {"-report-path", "bad\x00.json"}, {"-diagnostic-id", "short"}, {"-diagnostic-id", "unsafe/id"}, {"-unknown"}, {"positional"}} {
		args := append(append([]string(nil), valid...), extra...)
		if _, err := parseOptions(args); err == nil {
			t.Fatal("unsafe flags accepted", extra)
		}
	}
	if _, err := parseOptions(valid); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml"}, &out, io.Discard); err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "run-id") {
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
	if err := run(context.Background(), []string{"-help"}, &out, io.Discard); err != nil || !strings.Contains(out.String(), "train-bars") || !strings.Contains(out.String(), "holdings") || !strings.Contains(out.String(), "report-path") || !strings.Contains(out.String(), "diagnostic-id") || !strings.Contains(out.String(), "stability-policy") {
		t.Fatal("help unavailable", err)
	}
}

func TestStabilityPolicyIsStrictAndLoadedBeforeConfigOrDatabase(t *testing.T) {
	dir := t.TempDir()
	valid := `{"version":"unit-holding-stability-policy-v1","min_windows":2,"min_neighbor_retention_pct":"50","max_selection_change_bps":0}`
	for _, tc := range []struct {
		name, raw string
		valid     bool
	}{{"valid", valid, true}, {"empty", "", false}, {"partial", `{"version":"unit-holding-stability-policy-v1"}`, false}, {"duplicate", strings.Replace(valid, `"min_windows":2`, `"min_windows":2,"min_windows":3`, 1), false}, {"large", strings.Repeat("x", research.MaxHoldingStabilityPolicyBytes+1), false}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".json")
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := loadStabilityPolicy(path)
			if tc.valid {
				if err != nil || got.Version != research.HoldingStabilityPolicyVersion || got.MaxSelectionChangeBPS != 0 {
					t.Fatal(got, err)
				}
				return
			}
			if err == nil || got != (research.HoldingStabilityPolicy{}) {
				t.Fatal("bad file became a policy", got, err)
			}
			var out bytes.Buffer
			args := []string{"-config", "must-not-be-opened.yaml", "-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2", "-stability-policy", path}
			if err := run(context.Background(), args, &out, io.Discard); err == nil || strings.Contains(err.Error(), "configuration") || out.Len() != 0 {
				t.Fatal("invalid policy reached config or output", err)
			}
		})
	}
	if _, err := loadStabilityPolicy(filepath.Join(dir, "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := loadStabilityPolicy(dir); err == nil {
		t.Fatal("directory accepted as policy")
	}
	for _, path := range []string{" ", "bad\x00.json"} {
		if _, err := parseOptions([]string{"-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2", "-stability-policy", path}); err == nil {
			t.Fatal("unsafe policy path accepted")
		}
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
			path := filepath.Join(t.TempDir(), "report.json")
			store := filesystem.NewReportStore(maxWalkForwardReportBytes)
			publisher := reportPublishFunc(func(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal("report published before snapshot commit", err)
				}
				return store.WriteNew(ctx, path, encode)
			})
			writer := snapshotOutput(func(p []byte) (int, error) {
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal("JSON written before transaction finalized", err)
				}
				return out.Write(p)
			})
			receipt, executeErr := executeWithReport(context.Background(), runner, app.HoldingWalkForwardRequest{}, writer, path, publisher)
			err = executeErr
			if stage == "success" {
				if err != nil || !strings.Contains(out.String(), `"SourceSnapshot"`) || !strings.Contains(out.String(), `"read_only": true`) {
					t.Fatal(out.String(), err)
				}
				assertSavedWalkForwardReport(t, receipt, out.Bytes())
			} else if !errors.Is(err, want) || out.Len() != 0 {
				t.Fatal("failed snapshot produced JSON", out.String(), err)
			}
			if stage != "success" {
				if _, fileErr := os.Lstat(path); !errors.Is(fileErr, os.ErrNotExist) || receipt != (filesystem.ReportReceipt{}) {
					t.Fatal("failed snapshot produced a saved report", receipt, fileErr)
				}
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

type reportPublishFunc func(context.Context, string, func(io.Writer) error) (filesystem.ReportReceipt, error)

func (f reportPublishFunc) WriteNew(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
	return f(ctx, path, encode)
}

func assertSavedWalkForwardReport(t *testing.T, receipt filesystem.ReportReceipt, stdout []byte) {
	t.Helper()
	raw, err := os.ReadFile(receipt.Path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	if !bytes.Equal(raw, stdout) || receipt.Bytes != int64(len(raw)) || receipt.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("saved report, stdout and receipt disagree", receipt)
	}
}

func TestSavedWalkForwardReportPreservesFailuresWithoutDeletingEvidence(t *testing.T) {
	for _, stage := range []string{"read", "size", "publish", "stdout", "no_archive", "canceled"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.json")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := errors.New("report pipeline failed")
			runner := fakeHoldingRunner{}
			if stage == "read" {
				runner.err = want
			}
			if stage == "canceled" {
				cancel()
			}
			store := filesystem.NewReportStore(maxWalkForwardReportBytes)
			if stage == "size" {
				store = filesystem.NewReportStore(1)
			}
			calls := 0
			publisher := reportPublishFunc(func(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
				calls++
				if stage == "publish" {
					return filesystem.ReportReceipt{}, want
				}
				return store.WriteNew(ctx, path, encode)
			})
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout" {
				writer = failingWriter{}
			}
			if stage == "no_archive" {
				path = ""
			}
			receipt, err := executeWithReport(ctx, runner, app.HoldingWalkForwardRequest{}, writer, path, publisher)
			switch stage {
			case "stdout":
				if !errors.Is(err, io.ErrClosedPipe) || receipt.Path != path {
					t.Fatal("stdout failure hid published report", receipt, err)
				}
				var expected bytes.Buffer
				if err := execute(context.Background(), fakeHoldingRunner{}, app.HoldingWalkForwardRequest{}, &expected); err != nil {
					t.Fatal(err)
				}
				assertSavedWalkForwardReport(t, receipt, expected.Bytes())
			case "no_archive":
				if err != nil || calls != 0 || out.Len() == 0 || receipt != (filesystem.ReportReceipt{}) {
					t.Fatal("default stdout mode changed", receipt, err)
				}
			default:
				if err == nil || receipt != (filesystem.ReportReceipt{}) || out.Len() != 0 {
					t.Fatal("failed publication emitted report", receipt, err)
				}
				if _, fileErr := os.Lstat(path); !errors.Is(fileErr, os.ErrNotExist) {
					t.Fatal("failed report left a final file", fileErr)
				}
				if (stage == "read" || stage == "canceled") && calls != 0 {
					t.Fatal("source failure reached publication")
				}
				if (stage == "read" || stage == "publish") && !errors.Is(err, want) || stage == "size" && !errors.Is(err, filesystem.ErrReportTooLarge) || stage == "canceled" && !errors.Is(err, context.Canceled) {
					t.Fatal("underlying failure lost", err)
				}
			}
		})
	}
}

func TestReportDestinationIsCheckedBeforeConfigOrDatabase(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.json")
	if err := os.WriteFile(existing, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, dir, filepath.Join(dir, "missing", "new.json")} {
		var out, diagnostics bytes.Buffer
		err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml", "-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2", "-report-path", path}, &out, &diagnostics)
		if err == nil || strings.Contains(err.Error(), "configuration") || out.Len() != 0 || diagnostics.Len() != 0 {
			t.Fatal("unsafe destination reached config or output", err)
		}
	}
	if _, err := executeWithReport(context.Background(), fakeHoldingRunner{}, app.HoldingWalkForwardRequest{}, io.Discard, "report.json", nil); err == nil {
		t.Fatal("missing publisher accepted")
	}
}
