package research_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func TestRExpectancyGateNeverSubstitutesQuoteCurrency(t *testing.T) {
	for _, tc := range []struct {
		name, currency, r string
		covered           int
		pass              bool
		outcome           research.Outcome
	}{
		{"missing R despite high money", "1000000", "", 0, false, research.OutcomeInconclusive},
		{"below R despite high money", "1000000", "0.0499999999999999999999999999999999", 3, false, research.OutcomeRejected},
		{"exact R with tiny money", "0.000000000001", "0.05", 3, true, research.OutcomeCandidate},
		{"above R without money metric", "", "0.0500000000000000000000000000000001", 3, true, research.OutcomeCandidate},
		{"negative R", "1000000", "-0.1", 3, false, research.OutcomeRejected},
		{"zero R", "1000000", "0", 3, false, research.OutcomeRejected},
		{"partial R sample", "1000000", "10", 2, false, research.OutcomeInconclusive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := gateMetrics()
			m.Expectancy = tc.currency
			m.ExpectancyR = tc.r
			m.RiskNormalizedTrades = tc.covered
			p := research.ResultGatePolicy{Enabled: true, MinTrades: 3, ExpectancyUnit: research.ExpectancyUnitR, MinExpectancy: decimal.RequireFromString("0.05")}
			e, err := research.EvaluateMetricsGates(m, p)
			if err != nil || e.Passed != tc.pass || e.CandidateEligible != tc.pass {
				t.Fatalf("evaluation %+v %v", e, err)
			}
			d, err := research.DecideResultFromGates(m, p, e)
			if err != nil || d.Outcome != tc.outcome {
				t.Fatalf("decision %+v %v", d, err)
			}
			seen := 0
			for _, c := range e.Checks {
				if c.Name == "expectancy" {
					t.Fatal("R policy used currency check")
				}
				if c.Name == "expectancy_r" {
					seen++
					if c.Threshold != ">=0.05" {
						t.Fatalf("threshold lost precision %+v", c)
					}
				}
			}
			if seen != 1 {
				t.Fatal("missing explicit R check")
			}
		})
	}
}

func TestRExpectancyMetadataMustBeCoherentBeforeUseOrPersistence(t *testing.T) {
	for _, tc := range []struct {
		name, r string
		n       int
		valid   bool
	}{
		{"legacy absent", "", 0, true}, {"full positive", "0.1", 3, true}, {"partial signed", "-0.1", 2, true}, {"zero measured", "0", 3, true},
		{"unbacked value", "0.1", 0, false}, {"negative count", "", -1, false}, {"overcount", "0.1", 4, false}, {"missing value", "", 3, false},
		{"NaN", "NaN", 3, false}, {"infinity", "Inf", 3, false}, {"padded", " 0.1", 3, false}, {"whitespace", " ", 3, false},
		{"unbounded digits", strings.Repeat("1", 257), 3, false},
		{"large exponent", "1e2147483647", 3, false},
		{"tiny exponent", "1e-2147483647", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gateResult(t)
			r.Metrics.ExpectancyR = tc.r
			r.Metrics.RiskNormalizedTrades = tc.n
			err := research.ValidateResult(r)
			if (err == nil) != tc.valid {
				t.Fatalf("validation %v", err)
			}
			for _, unit := range []research.ExpectancyUnit{research.ExpectancyUnitR, research.ExpectancyUnitQuote, research.ExpectancyUnitLegacyQuote} {
				_, err := research.EvaluateMetricsGates(r.Metrics, research.ResultGatePolicy{Enabled: true, ExpectancyUnit: unit, MinExpectancy: decimal.RequireFromString("0.05")})
				if (err == nil) != tc.valid {
					t.Fatalf("unit %q validation %v", unit, err)
				}
			}
		})
	}
}

func TestExpectancyPolicyUnitsAndLegacyJSONCompatibility(t *testing.T) {
	legacy := research.ResultGatePolicy{Enabled: true, MinExpectancy: decimal.RequireFromString("0.05")}
	for _, unit := range []research.ExpectancyUnit{research.ExpectancyUnitLegacyQuote, research.ExpectancyUnitQuote, research.ExpectancyUnitR, "USD", "r"} {
		t.Run(string(unit), func(t *testing.T) {
			p := legacy
			p.ExpectancyUnit = unit
			err := research.ValidateResultGatePolicy(p)
			valid := unit == research.ExpectancyUnitLegacyQuote || unit == research.ExpectancyUnitQuote || unit == research.ExpectancyUnitR
			if (err == nil) != valid {
				t.Fatalf("unit %q accepted=%v", unit, err == nil)
			}
		})
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "expectancy_unit") {
		t.Fatal("legacy policy serialization changed")
	}
	var restored research.ResultGatePolicy
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	e, err := research.EvaluateMetricsGates(gateMetrics(), restored)
	if err != nil || !e.Passed {
		t.Fatalf("legacy currency semantics changed %+v %v", e, err)
	}
	m := gateMetrics()
	raw, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "expectancy_r") || strings.Contains(string(raw), "risk_normalized_trades") {
		t.Fatal("legacy metric serialization changed")
	}
	for _, dd := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		p := legacy
		p.MaxDrawdownPct = dd
		if err := research.ValidateResultGatePolicy(p); err == nil {
			t.Fatal("nonfinite policy accepted")
		}
	}
	for _, threshold := range []string{"1e257", "1e-257"} {
		p := legacy
		p.ExpectancyUnit = research.ExpectancyUnitR
		p.MinExpectancy = decimal.RequireFromString(threshold)
		if err := research.ValidateResultGatePolicy(p); err == nil {
			t.Fatal("unbounded R threshold exponent accepted")
		}
	}
}

func TestResultDecisionRejectsStaleOrForgedGateEvaluation(t *testing.T) {
	m := gateMetrics()
	m.ExpectancyR = "0.01"
	m.RiskNormalizedTrades = m.Trades
	p := research.ResultGatePolicy{Enabled: true, MinExpectancy: decimal.RequireFromString("0.05")}
	legacy, err := research.EvaluateMetricsGates(m, p)
	if err != nil || !legacy.Passed {
		t.Fatal(err)
	}
	p.ExpectancyUnit = research.ExpectancyUnitR
	if _, err := research.DecideResultFromGates(m, p, legacy); err == nil {
		t.Fatal("old currency pass authorized an R decision")
	}
	for _, field := range []string{"passed", "checks", "reasons", "enabled"} {
		t.Run(field, func(t *testing.T) {
			e, err := research.EvaluateMetricsGates(m, p)
			if err != nil {
				t.Fatal(err)
			}
			switch field {
			case "passed":
				e.Passed = true
			case "checks":
				e.Checks = nil
			case "reasons":
				e.Reasons = nil
			case "enabled":
				e.Enabled = false
			}
			d, err := research.DecideResultFromGates(m, p, e)
			if err == nil || d.Outcome != "" {
				t.Fatalf("forged decision %+v %v", d, err)
			}
		})
	}
}

func TestRExpectancyReportsRemainSeparateFromCurrency(t *testing.T) {
	input := testReportInput(t)
	input.Result.Metrics.ExpectancyR = "0.075"
	input.Result.Metrics.RiskNormalizedTrades = input.Result.Metrics.Trades
	r, err := research.BuildReport(input)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := research.RenderReportMarkdown(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "| Expectancy (R) | 0.075 |") || !strings.Contains(string(raw), "| Expectancy | "+input.Result.Metrics.Expectancy+" |") {
		t.Fatal("report mixed units", string(raw))
	}
	jsonRaw, err := research.RenderReportJSON(r)
	if err != nil {
		t.Fatal(err)
	}
	var loaded research.Report
	if err := json.Unmarshal(jsonRaw, &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Result.Metrics.ExpectancyR != "0.075" || loaded.Result.Metrics.RiskNormalizedTrades != input.Result.Metrics.Trades {
		t.Fatal("R evidence lost during report roundtrip")
	}
}
