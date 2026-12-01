package research_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func purgedTemporalMetrics() research.Metrics {
	m := gateMetrics()
	m.Trades = 4
	m.GrossProfit = "7"
	m.ProfitFactor = "3.5"
	m.NetPnL = "5"
	m.Expectancy = "1.25"
	m.TotalFees = "0.8"
	m.PurgedSplitTrades = 1
	m.PurgedSplitNetPnL = "3"
	m.PurgedSplitFees = "0.3"
	m.WalkForwardPurgedTrades = 1
	m.WalkForwardPurgedNetPnL = "3"
	m.WalkForwardPurgedFees = "0.3"
	return withSyntheticRegimePerformance(m)
}

func TestTemporalResultMetadataMustReconcileCompleteLedger(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.Metrics)
		valid  bool
	}{
		{"coherent", func(*research.Metrics) {}, true},
		{"negative purged count", func(m *research.Metrics) { m.PurgedSplitTrades = -1 }, false},
		{"overcount", func(m *research.Metrics) { m.WalkForwardPurgedTrades = 5 }, false},
		{"unknown version", func(m *research.Metrics) { m.TemporalPartitionVersion = "unknown" }, false},
		{"missing version", func(m *research.Metrics) { m.TemporalPartitionVersion = "" }, false},
		{"missing purge PnL", func(m *research.Metrics) { m.PurgedSplitNetPnL = "" }, false},
		{"missing purge fees", func(m *research.Metrics) { m.PurgedSplitFees = "" }, false},
		{"double charged fees", func(m *research.Metrics) { m.PurgedSplitFees = "0.6" }, false},
		{"wrong total PnL", func(m *research.Metrics) { m.NetPnL = "6" }, false},
		{"wrong split PnL", func(m *research.Metrics) { m.InSampleNetPnL = "2" }, false},
		{"negative fees", func(m *research.Metrics) { m.OutOfSampleFees = "-0.1" }, false},
		{"NaN", func(m *research.Metrics) { m.WalkForwardNetPnL = "NaN" }, false},
		{"huge exponent", func(m *research.Metrics) { m.PurgedSplitNetPnL = "1e2147483647" }, false},
		{"phantom empty purge", func(m *research.Metrics) { m.PurgedSplitTrades = 0; m.OutOfSampleTrades++ }, false},
		{"overflow counts", func(m *research.Metrics) { m.InSampleTrades = math.MaxInt; m.OutOfSampleTrades = math.MaxInt }, false},
		{"unmarked OOS", func(m *research.Metrics) { m.OutOfSample = false }, false},
		{"missing WF", func(m *research.Metrics) { m.WalkForwardFolds = 0; m.WalkForwardPassedFolds = 0; m.WalkForward = false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gateResult(t)
			r.Metrics = purgedTemporalMetrics()
			tc.change(&r.Metrics)
			err := research.ValidateResult(r)
			if (err == nil) != tc.valid {
				t.Fatalf("validation %v", err)
			}
			for _, enabled := range []bool{false, true} {
				_, err = research.EvaluateMetricsGates(r.Metrics, research.ResultGatePolicy{Enabled: enabled, RequireOutOfSample: true, RequireWalkForward: true})
				if (err == nil) != tc.valid {
					t.Fatalf("direct metrics gate (enabled=%t) accepted invalid accounting: %v", enabled, err)
				}
			}
		})
	}
}

func TestLegacyTemporalMetricsRemainReadableButCannotPassCurrentGates(t *testing.T) {
	r := gateResult(t)
	m := r.Metrics
	m.TemporalPartitionVersion = ""
	m.InSampleFees = ""
	m.OutOfSampleFees = ""
	m.WalkForwardNetPnL = ""
	m.WalkForwardFees = ""
	r.Metrics = m
	if err := research.ValidateResult(r); err != nil {
		t.Fatal("legacy result is unreadable", err)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "temporal_partition_version") || strings.Contains(string(raw), "purged_") {
		t.Fatal("legacy JSON shape changed")
	}
	p := research.ResultGatePolicy{Enabled: true, RequireOutOfSample: true, RequireWalkForward: true, MinExpectancy: decimal.RequireFromString("0.05")}
	e, err := research.EvaluateResultGates(r, p)
	if err != nil || e.Passed || e.CandidateEligible {
		t.Fatalf("legacy flags passed current gates %+v %v", e, err)
	}
	d, err := research.DecideResultFromGates(m, p, e)
	if err != nil || d.Outcome != research.OutcomeInconclusive {
		t.Fatalf("unverified source became candidate %+v %v", d, err)
	}
}

func TestPurgedStatisticsSurviveReportsAndKeepFullPnLVisible(t *testing.T) {
	in := testReportInput(t)
	in.Result.Metrics = purgedTemporalMetrics()
	report, err := research.BuildReport(in)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := research.RenderReportMarkdown(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| Net PnL | 5 |", "| Split purged trades | 1 |", "| Split purged net PnL | 3 |", "| Split purged fees | 0.3 |", "| Walk-forward purged trades | 1 |"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("report missing %q", want)
		}
	}
	raw, err = research.RenderReportJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	var loaded research.Report
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	r := in.Result
	r.Metrics = loaded.Result.Metrics
	if err := research.ValidateResult(r); err != nil {
		t.Fatal("partition accounting lost on roundtrip", err)
	}
}
