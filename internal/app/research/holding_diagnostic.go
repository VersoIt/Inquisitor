package research

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	domain "github.com/VersoIt/Inquisitor/internal/research"
)

func EncodeHoldingWalkForwardReport(out io.Writer, report HoldingWalkForwardResult) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

// RecordHoldingDiagnostic stores only a newly generated diagnostic. It does not
// import files, update the source run, or create trusted validation/approval.
func RecordHoldingDiagnostic(ctx context.Context, journal domain.HoldingDiagnosticJournal, id string, report HoldingWalkForwardResult, at time.Time) (domain.HoldingDiagnosticReceipt, error) {
	if err := ctx.Err(); err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	if journal == nil {
		return domain.HoldingDiagnosticReceipt{}, fmt.Errorf("holding diagnostic journal is required")
	}
	if err := domain.ValidateHoldingDiagnosticID(id); err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	if report.Settings.RunID != report.SourceRun.RunID {
		return domain.HoldingDiagnosticReceipt{}, fmt.Errorf("diagnostic settings must match source run")
	}
	if err := validateHoldingWalkForwardRequest(report.Settings); err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	fingerprint, err := holdingSettingsFingerprint(report.SourceRun, report.Settings)
	if err != nil || fingerprint != report.SettingsSHA256 {
		return domain.HoldingDiagnosticReceipt{}, fmt.Errorf("diagnostic settings fingerprint mismatch")
	}
	var buffer diagnosticReportBuffer
	if err := EncodeHoldingWalkForwardReport(&buffer, report); err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	d, err := domain.NewHoldingDiagnostic(id, buffer.Bytes(), at)
	if err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	receipt, err := journal.RecordHoldingDiagnostic(ctx, d)
	if err != nil {
		return domain.HoldingDiagnosticReceipt{}, err
	}
	return receipt, nil
}

type diagnosticReportBuffer struct{ bytes.Buffer }

func (b *diagnosticReportBuffer) Write(p []byte) (int, error) {
	if len(p) > domain.MaxHoldingDiagnosticBytes-b.Len() {
		return 0, fmt.Errorf("diagnostic report exceeds byte limit")
	}
	return b.Buffer.Write(p)
}
