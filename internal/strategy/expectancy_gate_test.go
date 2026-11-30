package strategy_test

import (
	"encoding/json"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func TestConfiguredPaperApprovalRejectsCurrencyOnlyExpectancy(t *testing.T) {
	f := testutil.PaperApproval(t)
	c := config.Config{Research: config.ResearchConfig{MinTrades: 100, MinProfitFactor: 1.15, MinExpectancyR: 0.05, MaxDrawdownPct: 15, RequireOutOfSample: true, RequireWalkForward: true, RequireRegimeAnalysis: true}}
	policy, err := c.PaperApprovalPolicy()
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce a legacy persisted result with monetary expectancy but no R data.
	raw, err := json.Marshal(f.Evidence.Result.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "expectancy_r")
	delete(fields, "risk_normalized_trades")
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	f.Evidence.Result.Metrics = research.Metrics{}
	if err := json.Unmarshal(raw, &f.Evidence.Result.Metrics); err != nil {
		t.Fatal(err)
	}
	if err := strategy.CheckPaperApprovalEvidence(f.Grant, f.Evidence, policy, f.Now); err == nil {
		t.Fatal("currency-only expectancy was accepted as proof of the configured R threshold")
	}
}

func TestPaperApprovalUsesRThresholdAndRequiresRPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, currency, r string
		coverage          int
		unit              research.ExpectancyUnit
		valid             bool
	}{
		{"low R despite high currency", "1000000", "0.0499999999999999999999999999999999", 100, research.ExpectancyUnitR, false},
		{"exact R with tiny currency", "0.000000000001", "0.05", 100, research.ExpectancyUnitR, true},
		{"partial sample", "1000000", "10", 99, research.ExpectancyUnitR, false},
		{"legacy policy", "1000000", "0.1", 100, research.ExpectancyUnitLegacyQuote, false},
		{"explicit currency policy", "1000000", "0.1", 100, research.ExpectancyUnitQuote, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testutil.PaperApproval(t)
			f.Policy.ExpectancyUnit = tc.unit
			f.Evidence.Result.Metrics.Expectancy = tc.currency
			f.Evidence.Result.Metrics.ExpectancyR = tc.r
			f.Evidence.Result.Metrics.RiskNormalizedTrades = tc.coverage
			err := strategy.CheckPaperApprovalEvidence(f.Grant, f.Evidence, f.Policy, f.Now)
			if (err == nil) != tc.valid {
				t.Fatalf("approval %v", err)
			}
		})
	}
}
