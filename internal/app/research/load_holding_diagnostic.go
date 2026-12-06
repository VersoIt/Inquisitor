package research

import (
	"context"
	"fmt"
	"slices"

	domain "github.com/VersoIt/Inquisitor/internal/research"
)

// LoadHoldingDiagnostic validates archive identity and integrity, not current
// market data or strategy performance. It never evaluates or records research.
func LoadHoldingDiagnostic(ctx context.Context, reader domain.HoldingDiagnosticReader, id, expectedSHA256 string) (domain.HoldingDiagnostic, error) {
	if err := ctx.Err(); err != nil {
		return domain.HoldingDiagnostic{}, err
	}
	if err := domain.ValidateHoldingDiagnosticID(id); err != nil {
		return domain.HoldingDiagnostic{}, err
	}
	if expectedSHA256 != "" {
		if err := domain.ValidateHoldingDiagnosticSHA256(expectedSHA256); err != nil {
			return domain.HoldingDiagnostic{}, err
		}
	}
	if reader == nil {
		return domain.HoldingDiagnostic{}, fmt.Errorf("holding diagnostic reader is required")
	}
	d, err := reader.GetHoldingDiagnostic(ctx, id)
	if err != nil {
		return domain.HoldingDiagnostic{}, err
	}
	if err := ctx.Err(); err != nil {
		return domain.HoldingDiagnostic{}, err
	}
	if d.DiagnosticID != id {
		return domain.HoldingDiagnostic{}, fmt.Errorf("holding diagnostic reader returned a different ID")
	}
	if len(d.ReportJSON) == 0 || len(d.ReportJSON) > domain.MaxHoldingDiagnosticBytes {
		return domain.HoldingDiagnostic{}, fmt.Errorf("archived holding diagnostic exceeds report byte bounds")
	}
	d.ReportJSON = slices.Clone(d.ReportJSON)
	if err := domain.ValidateHoldingDiagnostic(d); err != nil {
		return domain.HoldingDiagnostic{}, fmt.Errorf("invalid archived holding diagnostic: %w", err)
	}
	if expectedSHA256 != "" && d.ReportSHA256 != expectedSHA256 {
		return domain.HoldingDiagnostic{}, domain.ErrHoldingDiagnosticHashMismatch
	}
	if err := ctx.Err(); err != nil {
		return domain.HoldingDiagnostic{}, err
	}
	return d, nil
}
