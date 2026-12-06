package research_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/research"
)

type diagnosticReaderFunc func(context.Context, string) (research.HoldingDiagnostic, error)

func (f diagnosticReaderFunc) GetHoldingDiagnostic(ctx context.Context, id string) (research.HoldingDiagnostic, error) {
	return f(ctx, id)
}

func diagnosticLoadFixture(t *testing.T) research.HoldingDiagnostic {
	t.Helper()
	f := newHoldingFixture(t)
	report, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	report.SourceSnapshot = &research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: f.run.PlannedAt, Isolation: "repeatable read", ReadOnly: true}
	var raw bytes.Buffer
	if err := app.EncodeHoldingWalkForwardReport(&raw, report); err != nil {
		t.Fatal(err)
	}
	d, err := research.NewHoldingDiagnostic("diagnostic_load_001", raw.Bytes(), f.run.PlannedAt)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLoadHoldingDiagnosticValidatesBeforeReadAndRejectsBadEvidence(t *testing.T) {
	for _, stage := range []string{"valid", "pinned", "id", "pin_syntax", "no_reader", "canceled_before", "canceled_after", "read", "missing", "wrong_id", "bad_hash", "bad_schema", "bad_payload", "wrong_pin", "empty_payload", "oversize_payload"} {
		t.Run(stage, func(t *testing.T) {
			d := diagnosticLoadFixture(t)
			id, pin := d.DiagnosticID, ""
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			failure := errors.New("archive read failed")
			calls := 0
			var reader research.HoldingDiagnosticReader = diagnosticReaderFunc(func(_ context.Context, requested string) (research.HoldingDiagnostic, error) {
				calls++
				if requested != d.DiagnosticID {
					t.Fatal("wrong lookup ID")
				}
				switch stage {
				case "canceled_after":
					cancel()
				case "read":
					return d, failure
				case "missing":
					return research.HoldingDiagnostic{}, research.ErrHoldingDiagnosticNotFound
				case "wrong_id":
					d.DiagnosticID = "another_diagnostic"
				case "bad_hash":
					d.ReportSHA256 = strings.Repeat("0", 64)
				case "bad_schema":
					d.Version = "legacy"
				case "bad_payload":
					d.ReportJSON = append(bytes.Clone(d.ReportJSON), ' ')
				case "empty_payload":
					d.ReportJSON = nil
				case "oversize_payload":
					d.ReportJSON = make([]byte, research.MaxHoldingDiagnosticBytes+1)
				}
				return d, nil
			})
			switch stage {
			case "pinned":
				pin = d.ReportSHA256
			case "id":
				id = "bad"
			case "pin_syntax":
				pin = strings.Repeat("A", 64)
			case "no_reader":
				reader = nil
			case "canceled_before":
				cancel()
			case "wrong_pin":
				pin = strings.Repeat("0", 64)
			}
			got, err := app.LoadHoldingDiagnostic(ctx, reader, id, pin)
			if stage == "valid" || stage == "pinned" {
				if err != nil || calls != 1 || !reflect.DeepEqual(got, d) {
					t.Fatal(got, err)
				}
				before := bytes.Clone(got.ReportJSON)
				d.ReportJSON[0] = '!'
				if !bytes.Equal(got.ReportJSON, before) {
					t.Fatal("loaded report aliases reader memory")
				}
				return
			}
			if err == nil || !reflect.DeepEqual(got, research.HoldingDiagnostic{}) {
				t.Fatal("invalid load leaked evidence", got, err)
			}
			wantCalls := 1
			if stage == "id" || stage == "pin_syntax" || stage == "no_reader" || stage == "canceled_before" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatal("invalid request reached reader", calls)
			}
			if stage == "read" && !errors.Is(err, failure) || stage == "missing" && !errors.Is(err, research.ErrHoldingDiagnosticNotFound) || strings.HasPrefix(stage, "canceled_") && !errors.Is(err, context.Canceled) || stage == "wrong_pin" && !errors.Is(err, research.ErrHoldingDiagnosticHashMismatch) {
				t.Fatal("original load failure lost", err)
			}
		})
	}
}
