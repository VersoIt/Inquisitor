package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func TestRequiredModeledExecutionRejectsLegacyAndRehashedContradictionsBeforePublication(t *testing.T) {
	for _, stage := range []string{"verified", "legacy", "train_fee_rate", "test_return", "stripped", "unknown", "missing_train", "stdout_failure", "publisher_failure"} {
		t.Run(stage, func(t *testing.T) {
			d := modeledExecutionDiagnostic(t)
			if stage == "legacy" {
				d = capturedTrainDiagnostic(t)
			}
			if stage == "train_fee_rate" || stage == "test_return" || stage == "stripped" || stage == "unknown" || stage == "missing_train" {
				var r app.HoldingWalkForwardResult
				if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
					t.Fatal(err)
				}
				var rows []research.RegimeTrade
				var hash *string
				switch stage {
				case "train_fee_rate":
					c := &r.Windows[1].Training[1]
					c.Ledger.Rows[0].Trade.Entry.FeeBPS = decimal.NewFromInt(9)
					rows, hash = c.Ledger.Rows, &c.Sample.LedgerSHA256
				case "test_return":
					r.Windows[1].TestTrades[0].Trade.Return = decimal.NewFromInt(999)
					rows, hash = r.Windows[1].TestTrades, &r.Windows[1].Test.LedgerSHA256
				case "stripped":
					r.Settings.ExecutionVersion = ""
				case "unknown":
					r.Settings.ExecutionVersion = "future-v99"
				case "missing_train":
					r.Settings.TrainLedgerVersion = ""
				}
				if hash != nil {
					h := sha256.New()
					_, _ = h.Write([]byte(research.HoldingWalkForwardVersion + "\n" + app.BoundedWindowVersion + "\n"))
					for _, row := range rows {
						if err := json.NewEncoder(h).Encode(row); err != nil {
							t.Fatal(err)
						}
					}
					*hash = hex.EncodeToString(h.Sum(nil))
				}
				r.SettingsSHA256 = statisticsSettingsHash(t, r)
				d = encodeStatisticsDiagnostic(t, r, d.DiagnosticID, d.RecordedAt)
			}
			o := options{diagnosticID: d.DiagnosticID, reportPath: filepath.Join(t.TempDir(), "execution.json"), verifyReview: true, requireModeledExecution: true}
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout_failure" {
				writer = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			publisher := publishFunc(func(ctx context.Context, path string, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
				if stage == "publisher_failure" {
					return filesystem.ReportReceipt{}, io.ErrClosedPipe
				}
				return filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes).WriteNew(ctx, path, encode)
			})
			r, err := execute(context.Background(), readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) { return d, nil }), o, writer, publisher)
			if stage == "verified" || stage == "stdout_failure" || stage == "publisher_failure" {
				if stage == "verified" {
					if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
						t.Fatal(err)
					}
				} else if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal(err)
				}
				if r.Review == nil || r.Review.ExecutionVersion != backtest.FixedExecutionVersion || r.Review.ExecutionTrades != 6 || r.Review.TrainSummaries != 4 || r.Review.TestSummaries != 2 {
					t.Fatal("modeled execution receipt lost", r)
				}
				var diag bytes.Buffer
				if err := writeReceipts(&diag, r); err != nil || !strings.Contains(diag.String(), `execution_version="`+backtest.FixedExecutionVersion+`" execution_trades=6`) {
					t.Fatal(diag.String(), err)
				}
			} else if err == nil || out.Len() != 0 || !reflect.DeepEqual(r, outputReceipts{}) {
				t.Fatal("unverified execution published evidence", r, err)
			}
			if stage == "verified" || stage == "stdout_failure" {
				raw, err := os.ReadFile(o.reportPath)
				if err != nil || !bytes.Equal(raw, d.ReportJSON) {
					t.Fatal("published evidence changed", err)
				}
			} else if _, err := os.Lstat(o.reportPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("failed verification/publication created file", err)
			}
		})
	}
	for _, flag := range []string{"-verify-review=false", ""} {
		args := []string{"-config", "must-not-be-read", "-diagnostic-id", "archive_report_001", "-require-modeled-execution"}
		if flag != "" {
			args = append(args, flag)
		}
		var out, diag bytes.Buffer
		if err := run(context.Background(), args, &out, &diag); err == nil || !strings.Contains(err.Error(), "requires verify-review") || out.Len() != 0 || diag.Len() != 0 {
			t.Fatal("invalid strict flags reached config/output", err)
		}
	}
	if _, err := execute(context.Background(), nil, options{requireModeledExecution: true}, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "requires verify-review") {
		t.Fatal("invalid strict call reached storage", err)
	}
}
