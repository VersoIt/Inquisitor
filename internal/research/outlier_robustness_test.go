package research_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func outlierTrades(t *testing.T, exits ...string) []backtest.RoundTrip {
	t.Helper()
	trades := make([]backtest.RoundTrip, len(exits))
	for i, exit := range exits {
		trades[i] = attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, exit, 0).Trade
	}
	return trades
}

func outlierMetrics(t *testing.T, trades []backtest.RoundTrip, cutoff time.Time) research.Metrics {
	t.Helper()
	equity := decimal.NewFromInt(1000)
	s, err := backtest.SummarizeRoundTrips(equity, trades)
	if err != nil {
		t.Fatal(err)
	}
	p, err := research.SummarizeOutlierRobustness(context.Background(), trades, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	m := research.Metrics{Trades: s.Trades, NetPnL: s.NetPnL.String(), TotalFees: s.TotalFees.String(), GrossProfit: s.GrossProfit.String(), GrossLoss: s.GrossLoss.String(), FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true, RegimeAnalysisIncluded: true, OutlierRobustness: &p}
	if !cutoff.IsZero() {
		partition, err := backtest.SummarizeRoundTripsBySplit(equity, trades, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		m.OutOfSample, m.TemporalPartitionVersion = true, partition.PartitionVersion
		m.InSampleTrades, m.OutOfSampleTrades = partition.InSample.Trades, partition.OutOfSample.Trades
		m.InSampleNetPnL, m.InSampleFees = partition.InSample.NetPnL.String(), partition.InSample.TotalFees.String()
		m.OutOfSampleNetPnL, m.OutOfSampleFees = partition.OutOfSample.NetPnL.String(), partition.OutOfSample.TotalFees.String()
		if p := partition.Purged; p != nil {
			m.PurgedSplitTrades, m.PurgedSplitNetPnL, m.PurgedSplitFees = p.Trades, p.NetPnL.String(), p.TotalFees.String()
		}
	}
	return m
}

func TestOutlierGateUsesExactNetRemainderNotOriginalProfit(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		exits                []string
		net, best, remainder string
		pass                 bool
	}{
		{"several profitable outcomes", []string{"103", "102", "99"}, "4", "3", "1", true},
		{"one lucky trade", []string{"110", "95", "96"}, "1", "10", "-9", false},
		{"exactly zero remainder", []string{"102", "101", "99"}, "2", "2", "0", false},
		{"tiny positive remainder", []string{"101", "100.00000000000000000000000000000001"}, "1.00000000000000000000000000000001", "1", "0.00000000000000000000000000000001", true},
		{"tiny negative remainder", []string{"101", "99.99999999999999999999999999999999"}, "0.99999999999999999999999999999999", "1", "-0.00000000000000000000000000000001", false},
		{"single winner", []string{"110"}, "10", "10", "0", false},
		{"all losses", []string{"99", "98"}, "-3", "-1", "-2", false},
		{"all zero", []string{"100", "100"}, "0", "0", "0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := outlierMetrics(t, outlierTrades(t, tc.exits...), time.Time{})
			s := m.OutlierRobustness.Full
			r, err := s.WithoutBest()
			if err != nil || s.NetPnL != tc.net || s.BestNetPnL != tc.best || r.NetPnL.String() != tc.remainder || r.Trades != len(tc.exits)-1 {
				t.Fatal("diagnostic", s, r, err)
			}
			p := research.ResultGatePolicy{Enabled: true, RequireOutlierRobustness: true}
			e, err := research.EvaluateMetricsGates(m, p)
			if err != nil || e.Passed != tc.pass || e.CandidateEligible != tc.pass {
				t.Fatal("gate did not use exact remainder", e, err)
			}
			d, err := research.DecideResultFromGates(m, p, e)
			want := research.OutcomeRejected
			if tc.pass {
				want = research.OutcomeCandidate
			}
			if err != nil || d.Outcome != want {
				t.Fatal("decision", d, err)
			}
		})
	}
}

func TestOutlierRemovalPreservesNetFeeAccountingForLongAndShort(t *testing.T) {
	for _, tc := range []struct {
		direction                   backtest.Direction
		exits                       []string
		remainingNet, remainingFees string
	}{
		{backtest.DirectionLong, []string{"110", "102"}, "1.798", "0.202"},
		{backtest.DirectionShort, []string{"90", "99"}, "0.801", "0.199"},
	} {
		t.Run(string(tc.direction), func(t *testing.T) {
			trades := []backtest.RoundTrip{
				attributedTrade(t, regime.RegimeTrendUp, tc.direction, tc.exits[0], 10).Trade,
				attributedTrade(t, regime.RegimeTrendUp, tc.direction, tc.exits[1], 10).Trade,
			}
			p, err := research.SummarizeOutlierRobustness(context.Background(), trades, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Full.WithoutBest()
			if err != nil || r.NetPnL.String() != tc.remainingNet || r.TotalFees.String() != tc.remainingFees {
				t.Fatal("fees were lost or deducted twice", r, err)
			}
		})
	}
}

func TestOutlierOOSDoesNotBorrowTrainingWinsOrCrossBoundaryOutcomes(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name           string
		exits          []string
		crossing, pass bool
	}{
		{"crossing train trade excluded", []string{"200", "102", "101"}, true, true},
		{"train gain hides OOS outlier", []string{"200", "110", "91"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trades := outlierTrades(t, tc.exits...)
			trades[0].Entry.Time, trades[0].Exit.Time = at.Add(-2*time.Hour), at
			if tc.crossing {
				trades[0].Exit.Time = at.Add(time.Hour)
			}
			trades[1].Entry.Time, trades[1].Exit.Time = at, at.Add(time.Hour)
			trades[2].Entry.Time, trades[2].Exit.Time = at.Add(time.Hour), at.Add(2*time.Hour)
			m := outlierMetrics(t, trades, at.In(time.FixedZone("local", 3*3600)))
			if m.OutlierRobustness.OutOfSample.Trades != 2 || tc.crossing && m.PurgedSplitTrades != 1 {
				t.Fatal("OOS classification differs from purged split")
			}
			e, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, RequireOutlierRobustness: true, RequireOutOfSample: true})
			if err != nil || e.Passed != tc.pass {
				t.Fatal(e, err)
			}
			if !tc.pass && !containsString(e.Reasons, "gate_single_trade_dependency:out_of_sample") {
				t.Fatal("OOS failure was hidden", e.Reasons)
			}
		})
	}
}

func TestOutlierTiesAreDeterministicAndSourceIsNotMutated(t *testing.T) {
	trades := []backtest.RoundTrip{
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "100", 10).Trade,
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "99.8", 0).Trade,
	}
	before, _ := json.Marshal(trades)
	first, err := research.SummarizeOutlierRobustness(context.Background(), trades, time.Time{})
	if err != nil || first.Full.BestNetPnL != "-0.2" || first.Full.BestFees != "0.2" {
		t.Fatal(first, err)
	}
	after, _ := json.Marshal(trades)
	if string(before) != string(after) {
		t.Fatal("source ledger mutated")
	}
	slices.Reverse(trades)
	second, err := research.SummarizeOutlierRobustness(context.Background(), trades, time.Time{})
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("equal-net tie depends on source order", err)
	}
}

func TestOutlierEvidenceRejectsMalformedAccountingBeforeUseOrPersistence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.Metrics)
	}{
		{"version", func(m *research.Metrics) { m.OutlierRobustness.Version = "unknown" }},
		{"missing version", func(m *research.Metrics) { m.OutlierRobustness.Version = "" }},
		{"wrong count", func(m *research.Metrics) { m.OutlierRobustness.Full.Trades++ }},
		{"negative count", func(m *research.Metrics) { m.OutlierRobustness.Full.Trades = -1 }},
		{"phantom empty sample", func(m *research.Metrics) { m.OutlierRobustness.Full.Trades = 0 }},
		{"singleton has another best", func(m *research.Metrics) { m.OutlierRobustness.Full.Trades = 1 }},
		{"overflow count", func(m *research.Metrics) { m.OutlierRobustness.Full.Trades = math.MaxInt }},
		{"missing best", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = "" }},
		{"best below mean", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = "0" }},
		{"wrong PnL", func(m *research.Metrics) { m.OutlierRobustness.Full.NetPnL = "3" }},
		{"wrong fees", func(m *research.Metrics) { m.OutlierRobustness.Full.TotalFees = "1" }},
		{"missing fees", func(m *research.Metrics) { m.OutlierRobustness.Full.BestFees = "" }},
		{"negative fee", func(m *research.Metrics) { m.OutlierRobustness.Full.BestFees = "-1" }},
		{"fee exceeds total", func(m *research.Metrics) { m.OutlierRobustness.Full.BestFees = "1" }},
		{"NaN", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = "NaN" }},
		{"huge exponent", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = "1e2147483647" }},
		{"padded money", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = " 3" }},
		{"unbounded text", func(m *research.Metrics) { m.OutlierRobustness.Full.BestNetPnL = strings.Repeat("1", 1025) }},
		{"unexpected OOS", func(m *research.Metrics) { m.OutlierRobustness.OutOfSample = &m.OutlierRobustness.Full }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gateResult(t)
			r.Outcome, r.Metrics = research.OutcomeInconclusive, outlierMetrics(t, outlierTrades(t, "103", "102", "99"), time.Time{})
			tc.change(&r.Metrics)
			if err := research.ValidateResult(r); err == nil {
				t.Fatal("result accepted malformed evidence")
			}
			for _, enabled := range []bool{false, true} {
				if _, err := research.EvaluateMetricsGates(r.Metrics, research.ResultGatePolicy{Enabled: enabled}); err == nil {
					t.Fatal("direct gate accepted malformed evidence")
				}
			}
			in := testReportInput(t)
			in.Result.Metrics = r.Metrics
			if _, err := research.BuildReport(in); err == nil {
				t.Fatal("report accepted malformed evidence")
			}
		})
	}
}

func TestOutlierLegacyEvidenceStaysReadableButCurrentGateIsIncomplete(t *testing.T) {
	r := gateResult(t)
	if err := research.ValidateResult(r); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r.Metrics)
	if strings.Contains(string(raw), "outlier_robustness") {
		t.Fatal("legacy JSON changed")
	}
	p := research.ResultGatePolicy{Enabled: true, RequireOutlierRobustness: true}
	e, err := research.EvaluateMetricsGates(r.Metrics, p)
	if err != nil || e.Passed || !containsString(e.Reasons, "gate_outlier_evidence_missing") {
		t.Fatal(e, err)
	}
	d, err := research.DecideResultFromGates(r.Metrics, p, e)
	if err != nil || d.Outcome != research.OutcomeInconclusive {
		t.Fatal(d, err)
	}
	raw, _ = json.Marshal(research.ResultGatePolicy{Enabled: true})
	if strings.Contains(string(raw), "require_outlier_robustness") {
		t.Fatal("legacy policy serialization changed")
	}
}

func TestOutlierProducerCancellationDiscardsPartialCalculations(t *testing.T) {
	for _, stage := range []int{1, 2, 3, 4} {
		ctx, cancel := context.WithCancel(context.Background())
		controlled := &cancelAtRiskCheck{Context: ctx, remaining: stage, cancel: cancel}
		got, err := research.SummarizeOutlierRobustness(controlled, outlierTrades(t, "103", "102"), time.Time{})
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.OutlierRobustness{}) {
			t.Fatal("canceled or partial evidence escaped", err)
		}
	}
}

func TestOutlierProducerRejectsUntrustworthyTradeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*backtest.RoundTrip)
	}{
		{"missing entry", func(t *backtest.RoundTrip) { t.Entry.Time = time.Time{} }},
		{"backward exit", func(t *backtest.RoundTrip) { t.Exit.Time = t.Entry.Time.Add(-time.Hour) }},
		{"wrong net", func(t *backtest.RoundTrip) { t.NetPnL = decimal.NewFromInt(99) }},
		{"wrong price-based PnL", func(t *backtest.RoundTrip) { t.NetPnL, t.GrossPnL = decimal.NewFromInt(99), decimal.NewFromInt(99) }},
		{"wrong fee sum", func(t *backtest.RoundTrip) { t.Entry.Fee = decimal.NewFromInt(1) }},
		{"rebate masquerades as cost", func(t *backtest.RoundTrip) { t.Entry.Fee, t.Exit.Fee = decimal.NewFromInt(-1), decimal.NewFromInt(1) }},
		{"giant net exponent", func(t *backtest.RoundTrip) { t.NetPnL = decimal.New(1, math.MaxInt32) }},
		{"giant fill-fee exponent", func(t *backtest.RoundTrip) { t.Entry.Fee = decimal.New(1, math.MinInt32) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trade := outlierTrades(t, "103")[0]
			tc.change(&trade)
			got, err := research.SummarizeOutlierRobustness(context.Background(), []backtest.RoundTrip{trade}, time.Time{})
			if err == nil || !reflect.DeepEqual(got, research.OutlierRobustness{}) {
				t.Fatal("invalid producer returned usable evidence", err)
			}
		})
	}
}

func TestOutlierOOSMetadataCannotInventAnotherScopeOrLargerMaximum(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, change := range []func(*research.Metrics){
		func(m *research.Metrics) { m.OutlierRobustness.OutOfSample = nil },
		func(m *research.Metrics) { m.OutlierRobustness.OutOfSample.BestNetPnL = "11" },
		func(m *research.Metrics) { m.OutlierRobustness.OutOfSample.Trades++ },
		func(m *research.Metrics) { m.OutlierRobustness.OutOfSample.NetPnL = "6" },
		func(m *research.Metrics) { m.TemporalPartitionVersion = "" },
	} {
		trades := outlierTrades(t, "110", "103", "102")
		trades[0].Entry.Time, trades[0].Exit.Time = at.Add(-time.Hour), at
		m := outlierMetrics(t, trades, at)
		change(&m)
		if _, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, RequireOutlierRobustness: true, RequireOutOfSample: true}); err == nil {
			t.Fatal("incoherent OOS metadata accepted")
		}
	}
}

func TestEmptyOutlierSampleCannotAuthorize(t *testing.T) {
	m := outlierMetrics(t, nil, time.Time{})
	if s := m.OutlierRobustness.Full; s.Trades != 0 || s.NetPnL != "0" || s.TotalFees != "0" || s.BestNetPnL != "" || s.BestFees != "" {
		t.Fatal("empty diagnostic invented a best trade", s)
	}
	e, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, RequireOutlierRobustness: true})
	if err != nil || e.Passed {
		t.Fatal("empty diagnostic passed", e, err)
	}
}

func TestOutlierReportsAndResultCopiesOwnAndPreserveEvidence(t *testing.T) {
	for _, best := range []string{"3", "4"} {
		t.Run(best, func(t *testing.T) {
			at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
			in := testReportInput(t)
			in.Result.Metrics = outlierMetrics(t, outlierTrades(t, "103", "102", "99"), at)
			in.Result.Metrics.OutlierRobustness.Full.BestNetPnL = best
			in.Result.Metrics.OutlierRobustness.OutOfSample.BestNetPnL = best
			report, err := research.BuildReport(in)
			if err != nil {
				t.Fatal(err)
			}
			owned, err := research.NewResult(research.ResultInput{RunID: in.Result.RunID, FinalStatus: in.Result.FinalStatus, Outcome: in.Result.Outcome, Summary: in.Result.Summary, Metrics: in.Result.Metrics, Reasons: in.Result.Reasons, RecordedAt: in.Result.RecordedAt})
			if err != nil {
				t.Fatal(err)
			}
			in.Result.Metrics.OutlierRobustness.Full.BestNetPnL = "999"
			in.Result.Metrics.OutlierRobustness.OutOfSample.BestNetPnL = "999"
			if report.Result.Metrics.OutlierRobustness.Full.BestNetPnL != best || owned.Metrics.OutlierRobustness.OutOfSample.BestNetPnL != best {
				t.Fatal("report/result aliases mutable source evidence")
			}
			if containsString(report.Safety.BlockingValidationGaps, "outlier_robustness_failed") != (best == "4") {
				t.Fatal("report safety hid a failed removal check")
			}
			raw, err := research.RenderReportMarkdown(report)
			if err != nil || !strings.Contains(string(raw), "## Outlier Sensitivity") || !strings.Contains(string(raw), "Fixed-ledger removal, not a replay") || !strings.Contains(string(raw), "| Out of sample | 3 | 4 | "+best+" | 2 |") {
				t.Fatal("Markdown omitted outlier accounting", err)
			}
			raw, err = research.RenderReportJSON(report)
			if err != nil {
				t.Fatal(err)
			}
			var loaded research.Report
			if err := json.Unmarshal(raw, &loaded); err != nil || !reflect.DeepEqual(loaded.Result.Metrics.OutlierRobustness, report.Result.Metrics.OutlierRobustness) {
				t.Fatal("JSON round trip lost evidence", err)
			}
			loaded.Result.Metrics.OutlierRobustness.Full.BestFees = "NaN"
			if _, err := research.RenderReportJSON(loaded); err == nil {
				t.Fatal("raw JSON report accepted invalid outlier metadata")
			}
			if _, err := research.RenderReportMarkdown(loaded); err == nil {
				t.Fatal("raw Markdown report accepted invalid outlier metadata")
			}
		})
	}
}
