package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/shopspring/decimal"
)

func TestRequiredTrainLedgersFailClosedBeforeAnyReportPublication(t *testing.T) {
	for _, stage := range []string{"verified", "empty", "legacy", "missing_loser", "late_missing", "forged_statistics", "unmarked", "unknown_version", "stdout_failure"} {
		t.Run(stage, func(t *testing.T) {
			d := capturedTrainDiagnostic(t)
			if stage == "legacy" {
				d = fixedStatisticsDiagnostic(t)
			}
			if stage != "verified" && stage != "legacy" && stage != "stdout_failure" {
				if stage == "empty" {
					d = archivedDiagnostic(t)
				}
				var r app.HoldingWalkForwardResult
				if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
					t.Fatal(err)
				}
				switch stage {
				case "empty":
					r.Settings.SummaryVersion, r.Settings.TrainLedgerVersion = backtest.FixedSummaryVersion, app.HoldingTrainLedgerVersion
					for i := range r.Windows {
						for j := range r.Windows[i].Training {
							r.Windows[i].Training[j].Ledger = &app.HoldingTrainLedger{}
						}
					}
				case "missing_loser":
					r.Windows[0].Training[1].Ledger = nil
				case "late_missing":
					r.Windows[1].Training[1].Ledger = nil
				case "forged_statistics":
					s := &r.Windows[0].Training[1].Sample
					s.Summary.Expectancy, s.Metrics.Expectancy = decimal.RequireFromString("0.5"), "0.5"
				case "unmarked":
					r.Settings.TrainLedgerVersion = ""
				case "unknown_version":
					r.Settings.TrainLedgerVersion = "future-v99"
				}
				r.SettingsSHA256 = statisticsSettingsHash(t, r)
				d = encodeStatisticsDiagnostic(t, r, d.DiagnosticID, d.RecordedAt)
			}
			path := filepath.Join(t.TempDir(), "train-verified.json")
			o := options{diagnosticID: d.DiagnosticID, reportPath: path, verifyReview: true, requireTestStatistics: true, requireTrainLedgers: true}
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout_failure" {
				writer = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			r, err := execute(context.Background(), readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) { return d, nil }), o, writer, filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes))
			success := stage == "verified" || stage == "empty" || stage == "stdout_failure"
			if success {
				if stage == "stdout_failure" {
					if !errors.Is(err, io.ErrClosedPipe) {
						t.Fatal(err)
					}
				} else if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
					t.Fatal("verified bytes changed", err)
				}
				wantRows := 4
				if stage == "empty" {
					wantRows = 0
				}
				if r.Review == nil || r.Review.TrainLedgerVersion != app.HoldingTrainLedgerVersion || r.Review.TrainSummaries != 4 || r.Review.TrainTrades != wantRows {
					t.Fatal("train coverage receipt lost", r.Review)
				}
				var diag bytes.Buffer
				if err := writeReceipts(&diag, r); err != nil || !strings.Contains(diag.String(), `train_ledger_version="`+app.HoldingTrainLedgerVersion+`"`) || !strings.Contains(diag.String(), "train_summaries=4") {
					t.Fatal(diag.String(), err)
				}
				file, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(file, d.ReportJSON) {
					t.Fatal("published evidence lost", err)
				}
			} else {
				if err == nil || out.Len() != 0 || !reflect.DeepEqual(r, outputReceipts{}) {
					t.Fatal("false train evidence published", r, err)
				}
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("false train evidence created file", err)
				}
			}
		})
	}
	for _, flags := range [][]string{{"-require-train-ledgers"}, {"-require-train-ledgers", "-verify-review=false"}} {
		args := append([]string{"-config", "must-not-be-read", "-diagnostic-id", "archive_report_001"}, flags...)
		var out, diag bytes.Buffer
		if err := run(context.Background(), args, &out, &diag); err == nil || !strings.Contains(err.Error(), "requires verify-review") || out.Len() != 0 || diag.Len() != 0 {
			t.Fatal("invalid strict flags reached config/output", err)
		}
	}
	if _, err := execute(context.Background(), nil, options{requireTrainLedgers: true}, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "requires verify-review") {
		t.Fatal("invalid strict call reached storage", err)
	}
}
