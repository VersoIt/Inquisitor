package research_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/research"
)

func diagnosticEnvelope(t *testing.T) map[string]any {
	t.Helper()
	at := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	run, err := research.NewPlannedRun(research.PlanInput{RunID: "diagnostic_source", HypothesisName: "diagnostic", HypothesisVersion: "v1", HypothesisContentSHA256: strings.Repeat("a", 64), Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at.Add(-time.Hour), WindowEnd: at, PlannedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"Version": research.HoldingWalkForwardVersion, "SourceRun": run, "SettingsSHA256": strings.Repeat("b", 64), "SourceSnapshot": research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: at, Isolation: "repeatable read", ReadOnly: true}, "ParameterStability": research.HoldingParameterStability{Version: research.HoldingParameterStabilityVersion}, "PaperTradingAllowed": false, "LiveTradingAllowed": false}
}

func envelopeBytes(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestHoldingDiagnosticOwnsExactBytesAndCanonicalizesOnlyTime(t *testing.T) {
	raw := append(envelopeBytes(t, diagnosticEnvelope(t)), '\n')
	at := time.Date(2026, 12, 6, 12, 0, 0, 123456789, time.FixedZone("offset", 3*3600))
	got, err := research.NewHoldingDiagnostic("diagnostic_001", raw, at)
	if err != nil || research.ValidateHoldingDiagnostic(got) != nil || !bytes.Equal(got.ReportJSON, raw) || !got.RecordedAt.Equal(at.Truncate(time.Microsecond)) || got.RecordedAt.Location() != time.UTC {
		t.Fatal(got, err)
	}
	before := string(got.ReportJSON)
	raw[0] = '!'
	if string(got.ReportJSON) != before {
		t.Fatal("diagnostic aliases caller report")
	}
	for _, change := range []func(*research.HoldingDiagnostic){
		func(d *research.HoldingDiagnostic) { d.Version = "legacy" },
		func(d *research.HoldingDiagnostic) { d.SourceRunID = "other_run_001" },
		func(d *research.HoldingDiagnostic) { d.SettingsSHA256 = strings.Repeat("c", 64) },
		func(d *research.HoldingDiagnostic) { d.ReportSHA256 = strings.Repeat("c", 64) },
		func(d *research.HoldingDiagnostic) { d.DiagnosticID = "short" },
		func(d *research.HoldingDiagnostic) { d.RecordedAt = time.Time{} },
		func(d *research.HoldingDiagnostic) { d.RecordedAt = d.RecordedAt.Add(time.Nanosecond) },
		func(d *research.HoldingDiagnostic) { d.ReportJSON = append(d.ReportJSON, ' ') },
	} {
		copy := got
		change(&copy)
		if research.ValidateHoldingDiagnostic(copy) == nil {
			t.Fatal("modified record metadata accepted")
		}
	}
}

func TestHoldingDiagnosticRejectsMissingLegacyAndTradingAuthorityEnvelopes(t *testing.T) {
	for _, field := range []string{"Version", "SourceRun", "SettingsSHA256", "SourceSnapshot", "ParameterStability", "PaperTradingAllowed", "LiveTradingAllowed"} {
		for _, null := range []bool{false, true} {
			t.Run(field+map[bool]string{false: "_missing", true: "_null"}[null], func(t *testing.T) {
				fields := diagnosticEnvelope(t)
				if null {
					fields[field] = nil
				} else {
					delete(fields, field)
				}
				got, err := research.NewHoldingDiagnostic("diagnostic_001", envelopeBytes(t, fields), time.Now())
				if err == nil || !reflect.DeepEqual(got, research.HoldingDiagnostic{}) {
					t.Fatal("incomplete envelope accepted", field, err)
				}
			})
		}
	}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"Version", "legacy"}, {"Version", 1}, {"SettingsSHA256", strings.Repeat("B", 64)}, {"SettingsSHA256", ""},
		{"PaperTradingAllowed", true}, {"LiveTradingAllowed", true}, {"LiveTradingAllowed", "false"},
		{"SourceRun", research.Run{}}, {"ParameterStability", research.HoldingParameterStability{Version: "legacy"}},
		{"SourceSnapshot", research.SourceReadSnapshot{}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			fields := diagnosticEnvelope(t)
			fields[tc.field] = tc.value
			if _, err := research.NewHoldingDiagnostic("diagnostic_001", envelopeBytes(t, fields), time.Now()); err == nil {
				t.Fatal("unsafe envelope accepted", tc)
			}
		})
	}
}

func TestHoldingDiagnosticRejectsAmbiguousMalformedAndUnboundedJSON(t *testing.T) {
	valid := envelopeBytes(t, diagnosticEnvelope(t))
	for _, raw := range [][]byte{nil, []byte("null"), []byte("[]"), []byte("{"), []byte("{}{}"), append(append([]byte(nil), valid...), 'x'), append(append([]byte(nil), valid...), []byte("\n{}")...), bytes.Replace(valid, []byte("{"), []byte(`{"Version":"duplicate",`), 1), bytes.Replace(valid, []byte("{"), []byte(`{"liveTradingAllowed":true,`), 1), {0xff}, make([]byte, research.MaxHoldingDiagnosticBytes+1)} {
		if _, err := research.NewHoldingDiagnostic("diagnostic_001", raw, time.Now()); err == nil {
			t.Fatal("malformed or ambiguous JSON accepted")
		}
	}
	for _, id := range []string{"", "short", " diagnostic_001", "diagnostic/001", strings.Repeat("a", 129)} {
		if _, err := research.NewHoldingDiagnostic(id, valid, time.Now()); err == nil {
			t.Fatal("invalid identity accepted", id)
		}
	}
	for _, at := range []time.Time{time.Time{}, time.Time{}.Add(time.Nanosecond)} {
		if _, err := research.NewHoldingDiagnostic("diagnostic_001", valid, at); err == nil {
			t.Fatal("missing or normalized-zero recording time accepted")
		}
	}
}

func TestReadSnapshotValidationRejectsInvalidModesAndIDs(t *testing.T) {
	valid := research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: time.Now(), Isolation: "repeatable read", ReadOnly: true}
	for _, id := range []string{"10:15:11,13", "10:10:", "0:18446744073709551615:"} {
		copy := valid
		copy.ID = id
		if err := research.ValidateSourceReadSnapshot(copy); err != nil {
			t.Fatal(id, err)
		}
	}
	for _, change := range []func(*research.SourceReadSnapshot){
		func(s *research.SourceReadSnapshot) { s.Version = "legacy" },
		func(s *research.SourceReadSnapshot) { s.StartedAt = time.Time{} },
		func(s *research.SourceReadSnapshot) { s.Isolation = "read committed" },
		func(s *research.SourceReadSnapshot) { s.ReadOnly = false },
	} {
		copy := valid
		change(&copy)
		if research.ValidateSourceReadSnapshot(copy) == nil {
			t.Fatal("invalid snapshot mode accepted")
		}
	}
	for _, id := range []string{"", "::", "1:0:", "1:5:0", "1:5:5", "1:5:2,2", "1:5:3,2", "1:5:2,", "1:5:NaN", "1:18446744073709551616:", strings.Repeat("1", 65537)} {
		copy := valid
		copy.ID = id
		if research.ValidateSourceReadSnapshot(copy) == nil {
			t.Fatal("invalid snapshot ID accepted", id[:min(len(id), 20)])
		}
	}
}
