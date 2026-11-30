package research

import (
	"fmt"
	"strings"
)

type ExpectancyUnit string

const maxRDecimalDigits = 256

const (
	// An absent unit retains historical quote-currency policy/hash semantics only.
	ExpectancyUnitLegacyQuote ExpectancyUnit = ""
	ExpectancyUnitQuote       ExpectancyUnit = "QUOTE"
	ExpectancyUnitR           ExpectancyUnit = "R"
)

func validateRExpectancyMetrics(m Metrics) []string {
	var problems []string
	if m.RiskNormalizedTrades < 0 || m.RiskNormalizedTrades > m.Trades {
		problems = append(problems, "metrics.risk_normalized_trades must be between zero and trades")
	}
	if m.ExpectancyR == "" {
		if m.RiskNormalizedTrades != 0 {
			problems = append(problems, "metrics.expectancy_r is required with risk-normalized trades")
		}
		return problems
	}
	if m.RiskNormalizedTrades == 0 {
		problems = append(problems, "metrics.expectancy_r requires risk-normalized trades")
	}
	if len(m.ExpectancyR) > maxRDecimalDigits || strings.ContainsAny(m.ExpectancyR, "eE") {
		return append(problems, "metrics.expectancy_r must be a bounded fixed-point decimal string")
	}
	if m.ExpectancyR != strings.TrimSpace(m.ExpectancyR) {
		problems = append(problems, "metrics.expectancy_r must be a trimmed decimal string")
	}
	problems = append(problems, validateOptionalDecimalMetric("metrics.expectancy_r", m.ExpectancyR, false)...)
	return problems
}

func expectancyGateChecks(m Metrics, p ResultGatePolicy) ([]ResultGateCheck, error) {
	if p.ExpectancyUnit != ExpectancyUnitR {
		check, err := decimalMetricGateCheck("expectancy", m.Expectancy, p.MinExpectancy, "gate_expectancy")
		return []ResultGateCheck{check}, err
	}
	check, err := decimalMetricGateCheck("expectancy_r", m.ExpectancyR, p.MinExpectancy, "gate_expectancy_r")
	if err != nil {
		return nil, err
	}
	covered := hasCompleteRExpectancy(m)
	coverage := ResultGateCheck{Name: "expectancy_r_coverage", Passed: covered,
		Observed: fmt.Sprintf("%d/%d", m.RiskNormalizedTrades, m.Trades), Threshold: "all evaluated trades",
		Reason: reasonIf(!covered, "gate_expectancy_r_coverage_incomplete")}
	return []ResultGateCheck{coverage, check}, nil
}

func hasCompleteRExpectancy(m Metrics) bool {
	return m.ExpectancyR != "" && m.Trades > 0 && m.RiskNormalizedTrades == m.Trades
}
