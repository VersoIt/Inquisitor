package research_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func activityMetrics(t *testing.T) research.Metrics {
	t.Helper()
	at := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var trades []backtest.RoundTrip
	for i, close := range []int64{98, 105} {
		entry := at.Add(time.Duration(i*2) * time.Minute)
		trade, err := backtest.EvaluateRoundTripFixed(context.Background(), backtest.RoundTripInput{Direction: backtest.DirectionLong, EntryTime: entry, ExitTime: entry.Add(time.Minute), EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.NewFromInt(close), Quantity: decimal.NewFromInt(1), Costs: backtest.CostModel{SlippageConservativeFactor: decimal.NewFromInt(1)}})
		if err != nil {
			t.Fatal(err)
		}
		trades = append(trades, trade)
	}
	a, err := backtest.AnalyzeTradeActivity(context.Background(), decimal.NewFromInt(1000), at, at.Add(4*time.Minute), trades)
	if err != nil {
		t.Fatal(err)
	}
	return research.Metrics{TradeActivity: &a, Trades: 2, GrossProfit: "5", GrossLoss: "2", TotalFees: "0", NetPnL: "3", InitialEquity: "1000", FinalEquity: "1003", FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true, RegimeAnalysisIncluded: true}
}

func TestTradeActivityEvidenceIsValidatedEvenWithDisabledGates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*research.Metrics)
	}{
		{"count", func(m *research.Metrics) { m.Trades++ }},
		{"net", func(m *research.Metrics) { m.NetPnL = "999" }},
		{"equity", func(m *research.Metrics) { m.FinalEquity = "999" }},
		{"fees", func(m *research.Metrics) { m.TotalFees = "1" }},
		{"duration", func(m *research.Metrics) { m.TradeActivity.ExposureNS = 0 }},
		{"version", func(m *research.Metrics) { m.TradeActivity.Version = "future-v99" }},
		{"unsafe_numeric", func(m *research.Metrics) { m.TradeActivity.NetPnL = decimal.New(1, 1000000000) }},
		{"unsafe_root", func(m *research.Metrics) { m.InitialEquity = "1e2147483647" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := activityMetrics(t)
			tc.mutate(&m)
			if _, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{}); err == nil {
				t.Fatal("invalid activity bypassed disabled gate validation")
			}
		})
	}
	m := activityMetrics(t)
	with, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	m.TradeActivity = nil
	without, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{})
	if err != nil || !reflect.DeepEqual(with, without) {
		t.Fatal("descriptive activity changed gate decisions", with, without, err)
	}
}

func TestResultClonesTradeActivityAndPreservesLegacyOmission(t *testing.T) {
	m := activityMetrics(t)
	input := research.ResultInput{RunID: "activity_result_001", FinalStatus: research.StatusCompleted, Outcome: research.OutcomeInconclusive, Summary: "Synthetic activity result", RecordedAt: m.TradeActivity.End, Metrics: m}
	r, err := research.NewResult(input)
	if err != nil {
		t.Fatal(err)
	}
	*m.TradeActivity.AverageWinQuote = decimal.NewFromInt(999)
	m.TradeActivity.ExposureNS = 0
	if err := research.ValidateResult(r); err != nil || r.Metrics.TradeActivity.AverageWinQuote.String() != "5" {
		t.Fatal("result aliases caller activity", err)
	}
	input.Metrics.TradeActivity = nil
	if legacy, err := research.NewResult(input); err != nil || legacy.Metrics.TradeActivity != nil {
		t.Fatal("legacy result acquired synthetic evidence", err)
	}
}

func TestTradeActivityReportsRenderJSONMarkdownAndPreserveCloning(t *testing.T) {
	input := testReportInput(t)
	input.Result.Metrics = activityMetrics(t)
	input.Run.WindowStart, input.Run.WindowEnd = input.Result.Metrics.TradeActivity.Start, input.Result.Metrics.TradeActivity.End
	input.Run.PlannedAt, input.Result.RecordedAt, input.GeneratedAt = input.Run.WindowEnd, input.Run.WindowEnd, input.Run.WindowEnd
	input.Result.Outcome, input.Result.FinalStatus = research.OutcomeInconclusive, research.StatusCompleted
	input.Run.Status = research.StatusCompleted
	report, err := research.BuildReport(input)
	if err != nil {
		t.Fatal(err)
	}
	*input.Result.Metrics.TradeActivity.AverageWinQuote = decimal.NewFromInt(999)
	for _, format := range []research.ReportFormat{research.ReportFormatJSON, research.ReportFormatMarkdown} {
		var data []byte
		if format == research.ReportFormatJSON {
			data, err = research.RenderReportJSON(report)
		} else {
			data, err = research.RenderReportMarkdown(report)
		}
		if err != nil || strings.Contains(string(data), "999") {
			t.Fatal("report aliases caller or cannot render activity", err)
		}
		if format == research.ReportFormatMarkdown {
			for _, required := range []string{"## Trade Activity", "| Average win (quote) | 5 |", "| Exposure | 50% |", "not marked-equity risk or trading approval"} {
				if !strings.Contains(string(data), required) {
					t.Fatal("markdown omitted activity contract", required)
				}
			}
		} else if !strings.Contains(string(data), `"trade_activity"`) || !strings.Contains(string(data), `"exposure_ns"`) {
			t.Fatal("JSON omitted activity")
		}
	}
	corrupt := report
	corrupt.Result.Metrics.TradeActivity = backtest.CloneTradeActivity(report.Result.Metrics.TradeActivity)
	corrupt.Result.Metrics.TradeActivity.NetPnL = decimal.New(1, 1000000000)
	if _, err := research.RenderReportMarkdown(corrupt); err == nil {
		t.Fatal("raw report bypassed activity validation before formatting")
	}
}
