package research

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const HoldingDiagnosticVersion = "holding-walk-forward-diagnostic-v1"
const MaxHoldingDiagnosticBytes = 128 << 20

var ErrHoldingDiagnosticConflict = errors.New("holding diagnostic ID already has different evidence")
var ErrHoldingDiagnosticNotFound = errors.New("holding diagnostic not found")
var ErrHoldingDiagnosticHashMismatch = errors.New("holding diagnostic does not match expected SHA256")

// HoldingDiagnostic preserves exact report bytes. Envelope validation does not
// revalidate strategy performance, data provenance or trading admission.
type HoldingDiagnostic struct {
	DiagnosticID   string
	Version        string
	SourceRunID    string
	SettingsSHA256 string
	ReportSHA256   string
	ReportJSON     []byte
	RecordedAt     time.Time
}

type HoldingDiagnosticReceipt struct {
	DiagnosticID string
	ReportSHA256 string
	RecordedAt   time.Time
	Inserted     bool
}

type HoldingDiagnosticReader interface {
	GetHoldingDiagnostic(context.Context, string) (HoldingDiagnostic, error)
}

type HoldingDiagnosticJournal interface {
	HoldingDiagnosticReader
	RecordHoldingDiagnostic(context.Context, HoldingDiagnostic) (HoldingDiagnosticReceipt, error)
}

func ValidateHoldingDiagnosticID(id string) error {
	if !runIDPattern.MatchString(id) {
		return fmt.Errorf("diagnostic ID must be 8-128 url-safe characters")
	}
	return nil
}

func ValidateHoldingDiagnosticSHA256(value string) error {
	if !sha256HexPattern.MatchString(value) {
		return fmt.Errorf("diagnostic SHA256 must be 64 lowercase hex characters")
	}
	return nil
}

func NewHoldingDiagnostic(id string, report []byte, at time.Time) (HoldingDiagnostic, error) {
	if err := ValidateHoldingDiagnosticID(id); err != nil {
		return HoldingDiagnostic{}, err
	}
	runID, settings, err := holdingDiagnosticEnvelope(report)
	if err != nil {
		return HoldingDiagnostic{}, err
	}
	recordedAt := at.UTC().Truncate(time.Microsecond)
	if recordedAt.IsZero() {
		return HoldingDiagnostic{}, fmt.Errorf("diagnostic recording time is required")
	}
	digest := sha256.Sum256(report)
	return HoldingDiagnostic{DiagnosticID: id, Version: HoldingDiagnosticVersion, SourceRunID: runID, SettingsSHA256: settings, ReportSHA256: hex.EncodeToString(digest[:]), ReportJSON: slices.Clone(report), RecordedAt: recordedAt}, nil
}

func ValidateHoldingDiagnostic(d HoldingDiagnostic) error {
	if err := ValidateHoldingDiagnosticID(d.DiagnosticID); err != nil {
		return err
	}
	if d.Version != HoldingDiagnosticVersion || d.RecordedAt.IsZero() || !d.RecordedAt.Equal(d.RecordedAt.Truncate(time.Microsecond)) {
		return fmt.Errorf("diagnostic version or recording time is invalid")
	}
	runID, settings, err := holdingDiagnosticEnvelope(d.ReportJSON)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(d.ReportJSON)
	if d.SourceRunID != runID || d.SettingsSHA256 != settings || d.ReportSHA256 != hex.EncodeToString(digest[:]) {
		return fmt.Errorf("diagnostic metadata does not match exact report bytes")
	}
	return nil
}

func holdingDiagnosticEnvelope(raw []byte) (string, string, error) {
	if len(raw) == 0 || len(raw) > MaxHoldingDiagnosticBytes || !utf8.Valid(raw) {
		return "", "", fmt.Errorf("diagnostic requires bounded UTF-8 report JSON")
	}
	// Parse top-level fields explicitly: duplicate envelope keys cannot silently
	// change identity or permissions through last-key-wins decoding.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return "", "", fmt.Errorf("diagnostic report must be a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	seen := make(map[string]bool)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return "", "", err
		}
		name, ok := key.(string)
		folded := strings.ToLower(name)
		if !ok || seen[folded] {
			return "", "", fmt.Errorf("duplicate or invalid diagnostic report key")
		}
		seen[folded] = true
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return "", "", err
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return "", "", err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", "", fmt.Errorf("trailing diagnostic report data")
	}
	var version, settings string
	var run Run
	var snapshot *SourceReadSnapshot
	var stability *struct {
		Version string `json:"version"`
	}
	var paper, live *bool
	for _, field := range []struct {
		name   string
		target any
	}{{"Version", &version}, {"SourceRun", &run}, {"SettingsSHA256", &settings}, {"SourceSnapshot", &snapshot}, {"ParameterStability", &stability}, {"PaperTradingAllowed", &paper}, {"LiveTradingAllowed", &live}} {
		if err := json.Unmarshal(fields[field.name], field.target); err != nil {
			return "", "", fmt.Errorf("invalid diagnostic envelope field %s: %w", field.name, err)
		}
	}
	if version != HoldingWalkForwardVersion || !sha256HexPattern.MatchString(settings) || snapshot == nil || stability == nil || stability.Version != HoldingParameterStabilityVersion || paper == nil || live == nil || *paper || *live {
		return "", "", fmt.Errorf("diagnostic requires current evidence and explicit no-trading permissions")
	}
	if err := ValidateRun(run); err != nil {
		return "", "", err
	}
	if err := ValidateSourceReadSnapshot(*snapshot); err != nil {
		return "", "", err
	}
	return run.RunID, settings, nil
}
