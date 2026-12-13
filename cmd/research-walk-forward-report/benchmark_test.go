package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/shopspring/decimal"
)

func TestVerifiedBenchmarkExportRequiresBothPathsBeforePublication(t *testing.T) {
	d := tradeActivityDiagnostic(t)
	var report app.HoldingWalkForwardResult
	if err := json.Unmarshal(d.ReportJSON, &report); err != nil {
		t.Fatal(err)
	}
	report.Settings.BenchmarkVersion = backtest.BenchmarkVersion
	report.SettingsSHA256 = statisticsSettingsHash(t, report)
	// Every candle opens at 100 and closes at 101. Both paths earn one unit,
	// although one holds for a single bar and the other for the entire window.
	one := decimal.NewFromInt(1)
	path := backtest.BenchmarkPath{Trades: 1, MidPnL: one, NetPnL: one, NetReturnPct: decimal.New(1, -1)}
	for i := range report.Windows {
		w := &report.Windows[i]
		w.TestBenchmark = &backtest.BenchmarkComparison{Version: backtest.BenchmarkVersion, Start: w.Test.Start, End: w.Test.End, Bars: 480, InitialEquity: decimal.NewFromInt(1000), Quantity: one, Strategy: path, BuyAndHold: path}
	}
	for _, stage := range []string{"valid", "forged"} {
		t.Run(stage, func(t *testing.T) {
			b := report.Windows[1].TestBenchmark
			if stage == "forged" {
				b.BuyAndHold.MaxDrawdownPct = one
				b.DrawdownDifferencePP = one.Neg()
			}
			archive := encodeStatisticsDiagnostic(t, report, "archive_benchmark_001", d.RecordedAt)
			o := options{diagnosticID: archive.DiagnosticID, verifyReview: true, reportPath: filepath.Join(t.TempDir(), "checked.json")}
			var out, receipt bytes.Buffer
			r, err := execute(context.Background(), readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) { return archive, nil }), o, &out, filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes))
			if stage == "forged" {
				if err == nil || !strings.Contains(err.Error(), "benchmark mismatch") || r.Review != nil || out.Len() != 0 {
					t.Fatal("forged comparison exported", err)
				}
				if _, err := os.Stat(o.reportPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unexpected file", err)
				}
				return
			}
			if err != nil || !bytes.Equal(out.Bytes(), archive.ReportJSON) {
				t.Fatal("archive changed", err)
			}
			if err := writeReceipts(&receipt, r); err != nil || !strings.Contains(receipt.String(), `benchmark_version="`+backtest.BenchmarkVersion+`" benchmark_windows=2`) {
				t.Fatal("receipt missing comparison coverage", err, receipt.String())
			}
		})
	}
}
