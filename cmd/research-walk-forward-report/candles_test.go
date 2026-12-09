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
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/shopspring/decimal"
)

func TestRequiredSourceCandlesVerifyOriginalBytesAndRejectRehashedContradictions(t *testing.T) {
	for _, stage := range []string{"verified", "legacy", "missing", "reference_price", "open_candle", "unsafe_numeric", "stdout_failure", "publisher_failure"} {
		t.Run(stage, func(t *testing.T) {
			d := sourceCandleDiagnostic(t)
			if stage == "legacy" {
				d = modeledExecutionDiagnostic(t)
			}
			if stage == "missing" || stage == "reference_price" || stage == "open_candle" {
				var r app.HoldingWalkForwardResult
				if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
					t.Fatal(err)
				}
				switch stage {
				case "missing":
					r.CandleArchive = nil
				case "open_candle":
					r.CandleArchive.Candles[0].IsClosed = false
				case "reference_price":
					r.CandleArchive.Candles[0].Open = decimal.RequireFromString("100.5")
					a, err := research.NewHoldingCandleArchive(context.Background(), r.SourceRun, r.CandleArchive.Candles)
					if err != nil {
						t.Fatal(err)
					}
					r.CandleArchive = &a
				}
				d = encodeStatisticsDiagnostic(t, r, d.DiagnosticID, d.RecordedAt)
			}
			if stage == "unsafe_numeric" {
				raw := bytes.Replace(d.ReportJSON, []byte(`"Open": "100"`), []byte(`"Open": "1e2147483647"`), 1)
				if bytes.Equal(raw, d.ReportJSON) {
					t.Fatal("unsafe numeric fixture did not mutate")
				}
				var err error
				d, err = research.NewHoldingDiagnostic(d.DiagnosticID, raw, d.RecordedAt)
				if err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout_failure" {
				writer = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			o := options{diagnosticID: d.DiagnosticID, reportPath: filepath.Join(t.TempDir(), "candles.json"), verifyReview: true, requireSourceCandles: true}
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
						t.Fatal("verified evidence changed", err)
					}
				} else if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal(err)
				}
				if r.Review == nil || r.Review.SourceCandles != 1440 || r.Review.CandleReferenceTrades != 6 || r.Review.CandleArchiveVersion != research.HoldingCandleArchiveVersion {
					t.Fatal("source receipt lost", r.Review)
				}
				var diag bytes.Buffer
				if err := writeReceipts(&diag, r); err != nil || !strings.Contains(diag.String(), `candle_archive_sha256="`+r.Review.CandleArchiveSHA256+`" source_candles=1440 candle_reference_trades=6`) {
					t.Fatal(diag.String(), err)
				}
			} else if err == nil || out.Len() != 0 || !reflect.DeepEqual(r, outputReceipts{}) {
				t.Fatal("unverified source data published", r, err)
			}
			if stage == "verified" || stage == "stdout_failure" {
				raw, err := os.ReadFile(o.reportPath)
				if err != nil || !bytes.Equal(raw, d.ReportJSON) {
					t.Fatal("published archive bytes changed", err)
				}
			} else if _, err := os.Lstat(o.reportPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid source claim created file", err)
			}
		})
	}
	for _, flag := range []string{"", "-verify-review=false"} {
		args := []string{"-config", "must-not-be-read", "-diagnostic-id", "archive_report_001", "-require-source-candles"}
		if flag != "" {
			args = append(args, flag)
		}
		var out, diag bytes.Buffer
		if err := run(context.Background(), args, &out, &diag); err == nil || !strings.Contains(err.Error(), "requires verify-review") || out.Len() != 0 || diag.Len() != 0 {
			t.Fatal("invalid strict flags reached config/output", err)
		}
	}
	if _, err := execute(context.Background(), nil, options{requireSourceCandles: true}, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "requires verify-review") {
		t.Fatal("invalid strict call reached storage", err)
	}
}
