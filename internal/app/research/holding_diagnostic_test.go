package research_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/research"
)

type diagnosticJournal struct {
	calls  int
	stored research.HoldingDiagnostic
	err    error
}

func (j *diagnosticJournal) RecordHoldingDiagnostic(_ context.Context, d research.HoldingDiagnostic) (research.HoldingDiagnosticReceipt, error) {
	j.calls++
	j.stored = d
	return research.HoldingDiagnosticReceipt{DiagnosticID: d.DiagnosticID, ReportSHA256: d.ReportSHA256, RecordedAt: d.RecordedAt, Inserted: true}, j.err
}

func (*diagnosticJournal) GetHoldingDiagnostic(context.Context, string) (research.HoldingDiagnostic, error) {
	return research.HoldingDiagnostic{}, research.ErrHoldingDiagnosticNotFound
}

func TestRecordHoldingDiagnosticRequiresAttestedCurrentReportAndNoTradingAuthority(t *testing.T) {
	for _, stage := range []string{"valid", "journal", "canceled", "no_snapshot", "legacy", "no_stability", "settings", "settings_source", "paper", "live", "no_journal", "bad_id", "no_time"} {
		t.Run(stage, func(t *testing.T) {
			f := newHoldingFixture(t)
			report, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			at := f.run.PlannedAt
			report.SourceSnapshot = &research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: at, Isolation: "repeatable read", ReadOnly: true}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			journal := &diagnosticJournal{}
			var port research.HoldingDiagnosticJournal = journal
			id := "diagnostic_record_001"
			failure := errors.New("journal failed")
			switch stage {
			case "journal":
				journal.err = failure
			case "canceled":
				cancel()
			case "no_snapshot":
				report.SourceSnapshot = nil
			case "legacy":
				report.Version = "legacy"
			case "no_stability":
				report.ParameterStability = nil
			case "settings":
				report.Settings.Quantity = report.Settings.Quantity.Add(report.Settings.Quantity)
			case "settings_source":
				report.Settings.RunID = "other_run_001"
			case "paper":
				report.PaperTradingAllowed = true
			case "live":
				report.LiveTradingAllowed = true
			case "no_journal":
				port = nil
			case "bad_id":
				id = "bad"
			case "no_time":
				at = time.Time{}
			}
			got, err := app.RecordHoldingDiagnostic(ctx, port, id, report, at)
			if stage == "valid" {
				var encoded bytes.Buffer
				if err := app.EncodeHoldingWalkForwardReport(&encoded, report); err != nil {
					t.Fatal(err)
				}
				if err != nil || journal.calls != 1 || got.DiagnosticID != id || !bytes.Equal(journal.stored.ReportJSON, encoded.Bytes()) || research.ValidateHoldingDiagnostic(journal.stored) != nil {
					t.Fatal(got, err)
				}
			} else {
				if err == nil || got != (research.HoldingDiagnosticReceipt{}) {
					t.Fatal("invalid or failed record leaked receipt", got, err)
				}
				wantCalls := 0
				if stage == "journal" {
					wantCalls = 1
				}
				if journal.calls != wantCalls {
					t.Fatal("invalid report reached persistence", stage)
				}
				if stage == "journal" && !errors.Is(err, failure) || stage == "canceled" && !errors.Is(err, context.Canceled) {
					t.Fatal("original error lost", err)
				}
			}
			if f.recorder.result.RunID != "" || f.runs.runs[0].Status != f.run.Status {
				t.Fatal("diagnostic modified research lifecycle")
			}
		})
	}
}
