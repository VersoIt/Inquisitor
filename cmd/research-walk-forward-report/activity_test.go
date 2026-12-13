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
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/shopspring/decimal"
)

func TestActivityVerificationFailsBeforePublicationAndRetainsScopedReceipts(t *testing.T) {
	for _, stage := range []string{"verified", "legacy", "forged_duration", "unsafe_numeric", "stdout_failure"} {
		t.Run(stage, func(t *testing.T) {
			d := tradeActivityDiagnostic(t)
			if stage == "legacy" {
				d = sourceCandleDiagnostic(t)
			}
			if stage == "forged_duration" || stage == "unsafe_numeric" {
				var r app.HoldingWalkForwardResult
				if err := json.Unmarshal(d.ReportJSON, &r); err != nil {
					t.Fatal(err)
				}
				a := r.Windows[0].Training[0].Sample.Metrics.TradeActivity
				if stage == "forged_duration" {
					a.ExposureNS = int64(2 * time.Minute)
					a.MinTradeDurationNS, a.MaxTradeDurationNS = a.ExposureNS, a.ExposureNS
					mean := decimal.NewFromInt(a.ExposureNS)
					a.AverageTradeDurationNS = &mean
					a.ExposurePct = mean.Mul(decimal.NewFromInt(100)).DivRound(decimal.NewFromInt(int64(a.End.Sub(a.Start))), 32)
					if err := backtest.ValidateTradeActivity(*a); err != nil {
						t.Fatal("tamper not self-consistent", err)
					}
					d = encodeStatisticsDiagnostic(t, r, d.DiagnosticID, d.RecordedAt)
				} else {
					from := []byte(`"exposure_pct": "` + a.ExposurePct.String() + `"`)
					raw := bytes.Replace(d.ReportJSON, from, []byte(`"exposure_pct": "1e2147483647"`), 1)
					if bytes.Equal(raw, d.ReportJSON) {
						t.Fatal("unsafe activity fixture did not mutate")
					}
					var err error
					d, err = research.NewHoldingDiagnostic(d.DiagnosticID, raw, d.RecordedAt)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			var out bytes.Buffer
			var writer io.Writer = &out
			if stage == "stdout_failure" {
				writer = writerFunc(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
			}
			o := options{diagnosticID: d.DiagnosticID, verifyReview: true, reportPath: filepath.Join(t.TempDir(), "activity.json")}
			r, err := execute(context.Background(), readerFunc(func(context.Context, string) (research.HoldingDiagnostic, error) { return d, nil }), o, writer, filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes))
			if stage == "forged_duration" || stage == "unsafe_numeric" {
				if err == nil || out.Len() != 0 || !reflect.DeepEqual(r, outputReceipts{}) {
					t.Fatal("forged activity published evidence", r, err)
				}
				if _, err := os.Lstat(o.reportPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("failed verification created file", err)
				}
				return
			}
			if stage == "stdout_failure" {
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal(err)
				}
			} else if err != nil || !bytes.Equal(out.Bytes(), d.ReportJSON) {
				t.Fatal("activity export changed bytes", err)
			}
			want := 6
			if stage == "legacy" {
				want = 0
			}
			if r.Review == nil || r.Review.ActivitySamples != want {
				t.Fatal("activity coverage invented or lost", r.Review)
			}
			var diag bytes.Buffer
			if err := writeReceipts(&diag, r); err != nil || !strings.Contains(diag.String(), "activity_samples=") {
				t.Fatal(diag.String(), err)
			}
			raw, err := os.ReadFile(o.reportPath)
			if err != nil || !bytes.Equal(raw, d.ReportJSON) {
				t.Fatal("saved activity artifact changed", err)
			}
		})
	}
}
