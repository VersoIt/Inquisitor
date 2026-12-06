package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func archivedDiagnostic(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	f := testutil.PaperApproval(t)
	// This is an archive-envelope fixture, not a performance/research approval.
	raw, err := json.MarshalIndent(map[string]any{"Version": research.HoldingWalkForwardVersion, "SourceRun": f.Evidence.Run, "SettingsSHA256": strings.Repeat("b", 64), "SourceSnapshot": research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: f.Now, Isolation: "repeatable read", ReadOnly: true}, "ParameterStability": research.HoldingParameterStability{Version: research.HoldingParameterStabilityVersion}, "PaperTradingAllowed": false, "LiveTradingAllowed": false, "ArchiveTest": "\u0410\u0440\u0445\u0438\u0432"}, "", "   ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n")), []byte("\r\n \t")...)
	d, err := research.NewHoldingDiagnostic("archive_report_001", raw, f.Now)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type readerFunc func(context.Context, string) (research.HoldingDiagnostic, error)

func (f readerFunc) GetHoldingDiagnostic(ctx context.Context, id string) (research.HoldingDiagnostic, error) {
	return f(ctx, id)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestReportFlagsAndHelpCannotStartAnEvaluation(t *testing.T) {
	valid := []string{"-diagnostic-id", "archive_report_001"}
	for _, extra := range [][]string{{"-run-id", "source_001"}, {"-train-bars", "200"}, {"-holdings", "1,2"}, {"-quantity", "1"}, {"-timeout", "0s"}, {"-timeout", "31m"}, {"-config", ""}, {"-config", " "}, {"-diagnostic-id", "short"}, {"-diagnostic-id", "unsafe/id"}, {"-expected-sha256", ""}, {"-expected-sha256", strings.Repeat("A", 64)}, {"-expected-sha256", strings.Repeat("g", 64)}, {"-expected-sha256", strings.Repeat("0", 63)}, {"-report-path", " "}, {"-report-path", "bad\x00.json"}, {"-unknown"}, {"positional"}} {
		if _, err := parseOptions(append(append([]string(nil), valid...), extra...)); err == nil {
			t.Fatal("unsafe flags accepted", extra)
		}
	}
	for _, pin := range []string{strings.Repeat("0", 64), strings.Repeat("abcdef01", 8)} {
		if _, err := parseOptions(append(append([]string(nil), valid...), "-expected-sha256", pin)); err != nil {
			t.Fatal(err)
		}
	}
	var out, diag bytes.Buffer
	if err := run(context.Background(), []string{"-help"}, &out, &diag); err != nil || !strings.Contains(out.String(), "expected-sha256") || strings.Contains(out.String(), "train-bars") || diag.Len() != 0 {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml"}, &out, &diag); err == nil || strings.Contains(err.Error(), "configuration") || out.Len() != 0 {
		t.Fatal("invalid lookup reached config", err)
	}
}

func TestReportLoadPublishesExactBytesAndPreservesOutputFailureReceipts(t *testing.T) {
	for _, stage := range []string{"stdout_only", "file", "read", "missing", "corrupt", "wrong_pin", "publisher", "stdout", "short_stdout", "canceled_after_publish"} {
		t.Run(stage, func(t *testing.T) {
			d := archivedDiagnostic(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			failure := errors.New("archive pipeline failed")
			o := options{diagnosticID: d.DiagnosticID, reportPath: filepath.Join(t.TempDir(), "report.json"), expectedSHA256: d.ReportSHA256}
			if stage == "stdout_only" {
				o.reportPath = ""
			}
			if stage == "wrong_pin" {
				o.expectedSHA256 = strings.Repeat("0", 64)
			}
			reader := readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) {
				if stage == "read" {
					return d, failure
				}
				if stage == "missing" {
					return research.HoldingDiagnostic{}, research.ErrHoldingDiagnosticNotFound
				}
				if stage == "corrupt" {
					d.ReportJSON = append(bytes.Clone(d.ReportJSON), ' ')
				}
				return d, nil
			})
			store := filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes)
			publisher := publishFunc(func(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
				if stage == "publisher" {
					return filesystem.ReportReceipt{}, failure
				}
				r, err := store.WriteNew(ctx, path, encode)
				if stage == "canceled_after_publish" {
					cancel()
				}
				return r, err
			})
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout" {
				writer = writerFunc(func([]byte) (int, error) { return 0, failure })
			}
			if stage == "short_stdout" {
				writer = writerFunc(func([]byte) (int, error) { return 0, nil })
			}
			r, err := execute(ctx, reader, o, writer, publisher)
			switch stage {
			case "stdout_only", "file":
				if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) || r.SHA256 != d.ReportSHA256 || !r.RecordedAt.Equal(d.RecordedAt) {
					t.Fatal("archive was changed", r, err)
				}
			case "stdout", "short_stdout", "canceled_after_publish":
				if err == nil || r.File.Path == "" || r.DiagnosticID != d.DiagnosticID {
					t.Fatal("output failure hid publication", r, err)
				}
				if stage == "stdout" && !errors.Is(err, failure) || stage == "short_stdout" && !errors.Is(err, io.ErrShortWrite) || stage == "canceled_after_publish" && !errors.Is(err, context.Canceled) {
					t.Fatal("output error lost", err)
				}
			default:
				if err == nil || out.Len() != 0 || r.File.Path != "" {
					t.Fatal("failed load emitted output", r, err)
				}
				if stage != "publisher" && !reflect.DeepEqual(r, outputReceipts{}) {
					t.Fatal("invalid load leaked receipt", r)
				}
				if stage == "read" || stage == "publisher" {
					if !errors.Is(err, failure) {
						t.Fatal(err)
					}
				}
				if stage == "missing" && !errors.Is(err, research.ErrHoldingDiagnosticNotFound) || stage == "wrong_pin" && !errors.Is(err, research.ErrHoldingDiagnosticHashMismatch) {
					t.Fatal(err)
				}
			}
			if r.File.Path != "" {
				raw, readErr := os.ReadFile(r.File.Path)
				if readErr != nil || !bytes.Equal(raw, d.ReportJSON) || r.File.SHA256 != d.ReportSHA256 || r.File.Bytes != int64(len(raw)) {
					t.Fatal("saved bytes differ from original", r, readErr)
				}
			} else if o.reportPath != "" {
				if _, statErr := os.Lstat(o.reportPath); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatal("failure published a file", statErr)
				}
			}
		})
	}
}

type publishFunc func(context.Context, string, func(io.Writer) error) (filesystem.ReportReceipt, error)

func (f publishFunc) WriteNew(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
	return f(ctx, path, encode)
}

func TestReportReadUsesOnlyOneJournalSelect(t *testing.T) {
	d := archivedDiagnostic(t)
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT diagnostic_id, schema_version, source_run_id, settings_sha256, report_sha256, report_json, recorded_at FROM research_holding_diagnostics WHERE diagnostic_id=\\$1").WithArgs(d.DiagnosticID).WillReturnRows(sqlmock.NewRows([]string{"id", "schema", "source", "settings", "hash", "json", "at"}).AddRow(d.DiagnosticID, d.Version, d.SourceRunID, d.SettingsSHA256, d.ReportSHA256, d.ReportJSON, d.RecordedAt))
	var out bytes.Buffer
	if _, err := execute(context.Background(), postgres.NewHoldingDiagnosticRepository(db), options{diagnosticID: d.DiagnosticID}, &out, nil); err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestArchivedByteCopyChecksBoundedWritesErrorsAndCancellation(t *testing.T) {
	for _, stage := range []string{"success", "error", "short", "negative_count", "excess_count", "canceled_before", "canceled_during", "canceled_last"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if stage == "canceled_before" {
				cancel()
			}
			raw := bytes.Repeat([]byte("x"), 65537)
			if stage == "canceled_last" {
				raw = raw[:1]
			}
			calls, written := 0, 0
			failure := errors.New("write failed")
			writer := writerFunc(func(p []byte) (int, error) {
				calls++
				if len(p) > 32768 {
					t.Fatal("unbounded archive write")
				}
				switch stage {
				case "error":
					return 0, failure
				case "short":
					return len(p) - 1, nil
				case "negative_count":
					return -1, nil
				case "excess_count":
					return len(p) + 1, nil
				case "canceled_during", "canceled_last":
					cancel()
				}
				written += len(p)
				return len(p), nil
			})
			err := writeArchivedBytes(ctx, writer, raw)
			if stage == "success" {
				if err != nil || calls != 3 || written != len(raw) {
					t.Fatal(calls, written, err)
				}
			} else if stage == "error" {
				if !errors.Is(err, failure) {
					t.Fatal(err)
				}
			} else if strings.HasPrefix(stage, "canceled_") {
				if !errors.Is(err, context.Canceled) || stage == "canceled_before" && calls != 0 || stage != "canceled_before" && calls != 1 {
					t.Fatal(calls, err)
				}
			} else if !errors.Is(err, io.ErrShortWrite) {
				t.Fatal(err)
			}
		})
	}
}

func TestReadPreflightAndReceiptsNeverRewriteEvidence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{path, dir, filepath.Join(dir, "missing", "report.json")} {
		var out, diag bytes.Buffer
		err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml", "-diagnostic-id", "archive_report_001", "-report-path", destination}, &out, &diag)
		if err == nil || strings.Contains(err.Error(), "configuration") || out.Len() != 0 || diag.Len() != 0 {
			t.Fatal("bad destination reached config", err)
		}
	}
	if _, err := execute(context.Background(), nil, options{reportPath: path}, io.Discard, nil); err == nil {
		t.Fatal("missing publisher accepted")
	}
	d := archivedDiagnostic(t)
	r := outputReceipts{DiagnosticID: d.DiagnosticID, SourceRunID: d.SourceRunID, RecordedAt: d.RecordedAt, SHA256: d.ReportSHA256, File: filesystem.ReportReceipt{Path: path, Bytes: int64(len(d.ReportJSON)), SHA256: d.ReportSHA256}}
	var receipt bytes.Buffer
	if err := writeReceipts(&receipt, r); err != nil || !strings.Contains(receipt.String(), fmt.Sprintf("id=%q", d.DiagnosticID)) || !strings.Contains(receipt.String(), "sha256="+d.ReportSHA256) || strings.Contains(receipt.String(), "diagnostic recorded") {
		t.Fatal(receipt.String(), err)
	}
	if err := writeReceipts(writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe }), r); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("receipt failure hidden", err)
	}
	if err := writeReceipts(writerFunc(func(p []byte) (int, error) { return len(p) - 1, nil }), r); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("short receipt write hidden", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, []string{"-config", "must-not-be-opened.yaml", "-diagnostic-id", d.DiagnosticID}, io.Discard, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled read reached config", err)
	}
}
