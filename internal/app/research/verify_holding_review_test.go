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
	"github.com/shopspring/decimal"
)

func reviewDiagnostic(t *testing.T, report app.HoldingWalkForwardResult) research.HoldingDiagnostic {
	t.Helper()
	if report.SourceSnapshot == nil {
		report.SourceSnapshot = &research.SourceReadSnapshot{Version: research.PostgresReadSnapshotVersion, ID: "10:15:11,13", StartedAt: report.SourceRun.PlannedAt, Isolation: "repeatable read", ReadOnly: true}
	}
	var raw bytes.Buffer
	if err := app.EncodeHoldingWalkForwardReport(&raw, report); err != nil {
		t.Fatal(err)
	}
	d, err := research.NewHoldingDiagnostic("review_consistency_001", raw.Bytes(), report.SourceRun.PlannedAt)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestHoldingReviewConsistencyAcceptsGeneratedPassFailureAndInconclusiveWithoutChangingArchive(t *testing.T) {
	for _, stage := range []string{"pass", "failed", "missing_policy", "disabled", "missing_R", "skipped"} {
		t.Run(stage, func(t *testing.T) {
			f := stableHoldingFixture(t)
			switch stage {
			case "failed":
				f.req.StabilityPolicy.MinNeighborRetentionPct = "60"
			case "missing_policy":
				f.req.StabilityPolicy = nil
			case "disabled":
				f.req.TestGates.Enabled = false
			case "missing_R":
				f.req.TestGates.ExpectancyUnit = research.ExpectancyUnitR
			case "skipped":
				for i := range f.candles.candles {
					c := &f.candles.candles[i]
					c.Open = decimal.NewFromInt(100)
					c.Close = decimal.NewFromInt(99)
					c.High = decimal.NewFromInt(101)
					c.Low = decimal.NewFromInt(98)
				}
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			d := reviewDiagnostic(t, r)
			before := bytes.Clone(d.ReportJSON)
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), d)
			if err != nil || proof.Version != app.HoldingReviewConsistencyVersion || proof.ReviewStatus != r.Validation.Status || proof.ReportSHA256 != d.ReportSHA256 || proof.DiagnosticID != d.DiagnosticID || proof.SettingsSHA256 != r.SettingsSHA256 || proof.Windows != len(r.Windows) {
				t.Fatal(proof, err)
			}
			if !bytes.Equal(before, d.ReportJSON) || f.recorder.result.RunID != "" {
				t.Fatal("verification rewrote archive or outcome")
			}
		})
	}
}

func TestHoldingReviewConsistencyRejectsCoherentlyRehashedFalseClaims(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*app.HoldingWalkForwardResult)
	}{
		{"settings_hash", func(r *app.HoldingWalkForwardResult) { r.SettingsSHA256 = strings.Repeat("a", 64) }},
		{"settings_source", func(r *app.HoldingWalkForwardResult) { r.Settings.RunID = "another_run_001" }},
		{"plan", func(r *app.HoldingWalkForwardResult) { r.Plan.TrainBars++ }},
		{"window_missing", func(r *app.HoldingWalkForwardResult) { r.Windows = r.Windows[:1] }},
		{"window_boundary", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Window.TestStart = r.Windows[0].Window.TestStart }},
		{"candidate_missing", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Training = r.Windows[1].Training[:1] }},
		{"candidate_reordered", func(r *app.HoldingWalkForwardResult) {
			a := r.Windows[1].Training
			r.Windows[1].Training[0], r.Windows[1].Training[1] = a[1], a[0]
		}},
		{"selection", func(r *app.HoldingWalkForwardResult) { r.Windows[1].SelectedHolding = 1 }},
		{"initial_equity", func(r *app.HoldingWalkForwardResult) {
			r.Windows[1].Training[0].Sample.Summary.InitialEquity = decimal.NewFromInt(1)
		}},
		{"summary_account", func(r *app.HoldingWalkForwardResult) {
			r.Windows[1].Training[0].Sample.Summary.NetPnL = decimal.NewFromInt(1)
		}},
		{"summary_count", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Training[0].Sample.Summary.Wins++ }},
		{"sample_time", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Training[0].Sample.Start = r.Plan.End }},
		{"coverage", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test.Coverage.Percent = 99 }},
		{"skipped_count", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test.Skipped.WindowBoundary = -1 }},
		{"metrics_projection", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test.Metrics.Expectancy = "999" }},
		{"missing_attribution", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test.Metrics.RegimePerformance = nil }},
		{"missing_outliers", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Training[0].Sample.Metrics.OutlierRobustness = nil }},
		{"negative_drawdown", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test.Summary.MaxDrawdown = decimal.NewFromInt(-1) }},
		{"forged_R", func(r *app.HoldingWalkForwardResult) {
			r.Windows[1].Test.Metrics.ExpectancyR = "10"
			r.Windows[1].Test.Metrics.RiskNormalizedTrades = r.Windows[1].Test.Metrics.Trades
		}},
		{"test_missing", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Test = nil }},
		{"test_policy", func(r *app.HoldingWalkForwardResult) { r.AppliedTestGates.Enabled = false }},
		{"gate_pass", func(r *app.HoldingWalkForwardResult) { r.Windows[1].TestGates.Passed = false }},
		{"gate_eligibility", func(r *app.HoldingWalkForwardResult) { r.Windows[1].TestGates.CandidateEligible = false }},
		{"gate_checks", func(r *app.HoldingWalkForwardResult) { r.Windows[1].TestGates.Checks = nil }},
		{"test_reason", func(r *app.HoldingWalkForwardResult) { r.Windows[1].Reason = "invented" }},
		{"test_pnl", func(r *app.HoldingWalkForwardResult) { r.TestNetPnL = r.TestNetPnL.Add(decimal.NewFromInt(1)) }},
		{"test_counters", func(r *app.HoldingWalkForwardResult) { r.PassedWindows++ }},
		{"legacy_gate_boolean", func(r *app.HoldingWalkForwardResult) { r.AllTestGatesPassed = false }},
		{"sensitivity", func(r *app.HoldingWalkForwardResult) { r.ParameterStability.Windows[1].Lower.NetPnL = "100" }},
		{"review_status", func(r *app.HoldingWalkForwardResult) { r.Validation.Status = research.HoldingChecksFailed }},
		{"review_missing", func(r *app.HoldingWalkForwardResult) { r.Validation = nil }},
		{"review_threshold", func(r *app.HoldingWalkForwardResult) { r.Validation.Stability.Policy.MinNeighborRetentionPct = "1" }},
		{"review_check", func(r *app.HoldingWalkForwardResult) {
			r.Validation.Stability.Windows[1].Checks[1].Status = research.HoldingChecksFailed
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := stableHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(&r)
			d := reviewDiagnostic(t, r)
			// A new correct content hash is not enough: derived claims must still agree.
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), d)
			if err == nil || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("forged claim verified", proof, err)
			}
		})
	}
}

func TestHoldingReviewConsistencyRejectsAmbiguousAndResourceHostileJSON(t *testing.T) {
	f := stableHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	d := reviewDiagnostic(t, r)
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"nested_duplicate", bytes.Replace(d.ReportJSON, []byte(`"TrainBars": 3`), []byte(`"TrainBars": 3, "trainBars": 3`), 1)},
		{"unicode_duplicate", bytes.Replace(d.ReportJSON, []byte(`"TestBars": 3`), []byte(`"TestBars": 3, "Te\u017ftBars": 3`), 1)},
		{"unknown_field", bytes.Replace(d.ReportJSON, []byte(`"TrainBars": 3`), []byte(`"TrainBars": 3, "Unknown": true`), 1)},
		{"decimal_exponent", bytes.Replace(d.ReportJSON, []byte(`"GrossProfit": "5"`), []byte(`"GrossProfit": "1e2147483647"`), 1)},
		{"metric_exponent", bytes.Replace(d.ReportJSON, []byte(`"expectancy": "10"`), []byte(`"expectancy": "1e2147483647"`), 1)},
		{"long_scalar", bytes.Replace(d.ReportJSON, []byte(`"Limitations": [`), []byte(`"Limitations": ["`+strings.Repeat("x", 4097)+`",`), 1)},
		{"deep_json", bytes.Replace(d.ReportJSON, []byte(`"Limitations": [`), []byte(`"Limitations": [`+strings.Repeat("[", 34)+`0`+strings.Repeat("]", 34)+`,`), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Equal(tc.raw, d.ReportJSON) {
				t.Fatal("fixture did not mutate JSON")
			}
			changed, err := research.NewHoldingDiagnostic(d.DiagnosticID, tc.raw, d.RecordedAt)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), changed)
			if err == nil || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("unsafe JSON verified", proof, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if proof, err := app.VerifyHoldingReviewConsistency(ctx, d); !errors.Is(err, context.Canceled) || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
		t.Fatal(proof, err)
	}
	bad := d
	bad.ReportSHA256 = strings.Repeat("0", 64)
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), bad); err == nil {
		t.Fatal("invalid archive hash verified")
	}
	large := bytes.Replace(d.ReportJSON, []byte(`"Windows": [`), []byte(`"Window\u017f": [`+strings.Repeat(`{},`, 101)), 1)
	bounded, err := research.NewHoldingDiagnostic(d.DiagnosticID, large, d.RecordedAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), bounded); err == nil || !strings.Contains(err.Error(), "array exceeds verification limit") {
		t.Fatal("Unicode alias bypassed pre-decode window bound", err)
	}
}

func TestHoldingReviewConsistencyScopeDoesNotCertifyUnstoredTrainTrades(t *testing.T) {
	f := stableHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	// An internally consistent claim is not market provenance. Ledger fingerprints
	// are only shape-checked in v1; no train ledger exists in this artifact to replay.
	r.Windows[0].Training[0].Sample.LedgerSHA256 = strings.Repeat("a", 64)
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err != nil {
		t.Fatal("scope unexpectedly claims ledger reconstruction", err)
	}
}
