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

func attributedTrade(t *testing.T, r regime.Regime, direction backtest.Direction, exit string, feeBPS int) research.RegimeTrade {
	t.Helper()
	costs, err := backtest.NewCostModel(0, feeBPS, 0, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	trade, err := backtest.EvaluateRoundTrip(backtest.RoundTripInput{Direction: direction, EntryTime: at, ExitTime: at.Add(time.Hour), EntryMidPrice: decimal.NewFromInt(100), ExitMidPrice: decimal.RequireFromString(exit), Quantity: decimal.NewFromInt(1), EntryLiquidity: backtest.LiquidityTaker, ExitLiquidity: backtest.LiquidityTaker, Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	return research.RegimeTrade{Trade: trade, EntryRegime: r}
}

func regimeMetrics(t *testing.T) research.Metrics {
	t.Helper()
	trades := []research.RegimeTrade{
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "110", 10),
		attributedTrade(t, regime.RegimeRange, backtest.DirectionLong, "100", 0),
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "98", 10),
		attributedTrade(t, regime.RegimeTrendDown, backtest.DirectionShort, "90", 10),
	}
	p, err := research.SummarizeRegimePerformance(context.Background(), trades)
	if err != nil {
		t.Fatal(err)
	}
	return research.Metrics{Trades: 4, NetPnL: "17.402", TotalFees: "0.598", GrossProfit: "19.6", GrossLoss: "2.198", RegimePerformance: &p, RegimeAnalysisIncluded: true, FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true}
}

func TestRegimePerformanceSeparatesEntryRegimesAndReconcilesCosts(t *testing.T) {
	m := regimeMetrics(t)
	want := []research.RegimeResult{
		{Regime: regime.RegimeRange, Trades: 1, Breakeven: 1, NetPnL: "0", TotalFees: "0", GrossProfit: "0", GrossLoss: "0"},
		{Regime: regime.RegimeTrendDown, Trades: 1, Wins: 1, NetPnL: "9.81", TotalFees: "0.19", GrossProfit: "9.81", GrossLoss: "0"},
		{Regime: regime.RegimeTrendUp, Trades: 2, Wins: 1, Losses: 1, NetPnL: "7.592", TotalFees: "0.408", GrossProfit: "9.79", GrossLoss: "2.198"},
	}
	if m.RegimePerformance.Version != research.RegimePerformanceVersion || !reflect.DeepEqual(m.RegimePerformance.Groups, want) {
		t.Fatalf("groups %+v", m.RegimePerformance)
	}
	r := gateResult(t)
	r.Outcome, r.Metrics = research.OutcomeInconclusive, m
	if err := research.ValidateResult(r); err != nil {
		t.Fatal("producer totals do not reconcile", err)
	}
}

func TestRegimeStatisticsUseNetOutcomesAndExplicitPrecision(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		group                    research.RegimeResult
		expectancy, rate, factor string
		defined                  bool
	}{
		{"mixed after fees", research.RegimeResult{Regime: regime.RegimeTrendUp, Trades: 4, Wins: 2, Losses: 1, Breakeven: 1, GrossProfit: "6", GrossLoss: "2", NetPnL: "4", TotalFees: "1"}, "1", "50", "3", true},
		{"all winners", research.RegimeResult{Regime: regime.RegimeRange, Trades: 2, Wins: 2, GrossProfit: "3", GrossLoss: "0", NetPnL: "3", TotalFees: "1"}, "1.5", "100", "0", false},
		{"all flat", research.RegimeResult{Regime: regime.RegimeRange, Trades: 2, Breakeven: 2, GrossProfit: "0", GrossLoss: "0", NetPnL: "0", TotalFees: "0"}, "0", "0", "0", false},
		{"signed repeating mean", research.RegimeResult{Regime: regime.RegimeTrendDown, Trades: 3, Losses: 1, Breakeven: 2, GrossProfit: "0", GrossLoss: "1", NetPnL: "-1", TotalFees: "0"}, "-0.33333333333333333333333333333333", "0", "0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := tc.group.Statistics()
			if err != nil || s.ExpectancyQuote.String() != tc.expectancy || s.WinRatePct.String() != tc.rate || s.ProfitFactor.String() != tc.factor || s.ProfitFactorDefined != tc.defined {
				t.Fatalf("statistics %+v %v", s, err)
			}
		})
	}
}

func TestRegimeProducerIsDeterministicAndDoesNotMutateInput(t *testing.T) {
	trades := []research.RegimeTrade{
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "110", 10),
		attributedTrade(t, regime.RegimeRange, backtest.DirectionLong, "98", 10),
	}
	before, _ := json.Marshal(trades)
	first, err := research.SummarizeRegimePerformance(context.Background(), trades)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(trades)
	if string(before) != string(after) {
		t.Fatal("producer mutated source trades")
	}
	slices.Reverse(trades)
	second, err := research.SummarizeRegimePerformance(context.Background(), trades)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("input ordering changed additive regime statistics", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := research.SummarizeRegimePerformance(ctx, trades)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.RegimePerformance{}) {
		t.Fatal("canceled producer returned usable evidence", err)
	}
}

func TestRegimeCancellationDiscardsAlreadyAggregatedOutcomes(t *testing.T) {
	trades := []research.RegimeTrade{
		attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "110", 10),
		attributedTrade(t, regime.RegimeRange, backtest.DirectionLong, "98", 10),
	}
	for _, stage := range []int{2, 3, 4} {
		ctx, cancel := context.WithCancel(context.Background())
		controlled := &cancelAtRiskCheck{Context: ctx, remaining: stage, cancel: cancel}
		got, err := research.SummarizeRegimePerformance(controlled, trades)
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.RegimePerformance{}) {
			t.Fatal("partial or canceled regime evidence escaped")
		}
	}
}

func TestRegimeClassificationUsesNetRatherThanPreCostPriceMovement(t *testing.T) {
	for _, tc := range []struct {
		exit, net          string
		wins, losses, flat int
	}{
		{"100.1", "-0.1001", 0, 1, 0},
		{"100", "-0.2", 0, 1, 0},
		{"101", "0.799", 1, 0, 0},
	} {
		t.Run(tc.exit, func(t *testing.T) {
			trade := attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, tc.exit, 10)
			p, err := research.SummarizeRegimePerformance(context.Background(), []research.RegimeTrade{trade})
			if err != nil || len(p.Groups) != 1 {
				t.Fatal(p, err)
			}
			g := p.Groups[0]
			if g.NetPnL != tc.net || g.Wins != tc.wins || g.Losses != tc.losses || g.Breakeven != tc.flat {
				t.Fatal("pre-cost movement determined outcome", g)
			}
		})
	}
}

func TestRegimeProducerRejectsMalformedAttributionAndTrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.RegimeTrade)
	}{
		{"unknown", func(s *research.RegimeTrade) { s.EntryRegime = "UNKNOWN" }},
		{"noncanonical", func(s *research.RegimeTrade) { s.EntryRegime = "trend_up" }},
		{"missing entry time", func(s *research.RegimeTrade) { s.Trade.Entry.Time = time.Time{} }},
		{"backward time", func(s *research.RegimeTrade) { s.Trade.Exit.Time = s.Trade.Entry.Time.Add(-time.Second) }},
		{"wrong net", func(s *research.RegimeTrade) { s.Trade.NetPnL = decimal.NewFromInt(999) }},
		{"negative fees", func(s *research.RegimeTrade) { s.Trade.Fees = decimal.NewFromInt(-1) }},
		{"huge exponent", func(s *research.RegimeTrade) { s.Trade.NetPnL = decimal.New(1, math.MaxInt32) }},
		{"tiny exponent", func(s *research.RegimeTrade) { s.Trade.GrossPnL = decimal.New(1, math.MinInt32) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := attributedTrade(t, regime.RegimeTrendUp, backtest.DirectionLong, "110", 10)
			tc.change(&s)
			got, err := research.SummarizeRegimePerformance(context.Background(), []research.RegimeTrade{s})
			if err == nil || !reflect.DeepEqual(got, research.RegimePerformance{}) {
				t.Fatal("invalid producer returned usable evidence", err)
			}
		})
	}
}

func TestRegimeEvidenceRejectsInconsistentMetadataAtEveryBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.Metrics)
	}{
		{"unknown version", func(m *research.Metrics) { m.RegimePerformance.Version = "unknown" }},
		{"missing version", func(m *research.Metrics) { m.RegimePerformance.Version = "" }},
		{"uncovered trades", func(m *research.Metrics) { m.RegimePerformance.Groups = m.RegimePerformance.Groups[:2] }},
		{"duplicate group", func(m *research.Metrics) { m.RegimePerformance.Groups[1].Regime = m.RegimePerformance.Groups[0].Regime }},
		{"unsorted groups", func(m *research.Metrics) { slices.Reverse(m.RegimePerformance.Groups) }},
		{"unknown regime", func(m *research.Metrics) { m.RegimePerformance.Groups[0].Regime = "UNKNOWN" }},
		{"negative count", func(m *research.Metrics) { m.RegimePerformance.Groups[0].Trades = -1 }},
		{"overflow count", func(m *research.Metrics) { m.RegimePerformance.Groups[0].Wins = math.MaxInt }},
		{"phantom win", func(m *research.Metrics) { g := &m.RegimePerformance.Groups[0]; g.Wins, g.Breakeven = 1, 0 }},
		{"wrong group PnL", func(m *research.Metrics) { m.RegimePerformance.Groups[1].NetPnL = "0" }},
		{"wrong total PnL", func(m *research.Metrics) { m.NetPnL = "0" }},
		{"wrong total gross", func(m *research.Metrics) { m.GrossProfit = "20" }},
		{"double fees", func(m *research.Metrics) { m.RegimePerformance.Groups[0].TotalFees = "1" }},
		{"missing fees", func(m *research.Metrics) { m.RegimePerformance.Groups[1].TotalFees = "" }},
		{"negative fees", func(m *research.Metrics) { m.RegimePerformance.Groups[1].TotalFees = "-1" }},
		{"NaN", func(m *research.Metrics) { m.RegimePerformance.Groups[1].NetPnL = "NaN" }},
		{"large exponent", func(m *research.Metrics) { m.RegimePerformance.Groups[1].NetPnL = "1e2147483647" }},
		{"unbounded text", func(m *research.Metrics) { m.RegimePerformance.Groups[1].NetPnL = strings.Repeat("1", 1025) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gateResult(t)
			r.Outcome, r.Metrics = research.OutcomeInconclusive, regimeMetrics(t)
			tc.change(&r.Metrics)
			if err := research.ValidateResult(r); err == nil {
				t.Fatal("result accepted invalid evidence")
			}
			for _, enabled := range []bool{false, true} {
				if _, err := research.EvaluateMetricsGates(r.Metrics, research.ResultGatePolicy{Enabled: enabled}); err == nil {
					t.Fatal("direct gate accepted invalid evidence")
				}
			}
			in := testReportInput(t)
			in.Result = r
			in.Result.RunID = in.Run.RunID
			if _, err := research.BuildReport(in); err == nil {
				t.Fatal("report accepted invalid evidence")
			}
			if _, err := research.RenderReportJSON(research.Report{SchemaVersion: research.ReportSchemaVersion, GeneratedAt: in.GeneratedAt, Run: research.ReportRun{RunID: r.RunID}, Result: research.ReportResult{Summary: r.Summary, RecordedAt: r.RecordedAt, Metrics: r.Metrics}}); err == nil {
				t.Fatal("rendered raw report accepted invalid evidence")
			}
		})
	}
}

func TestLegacyRegimeCoverageIsReadableButCannotAuthorizeCurrentGates(t *testing.T) {
	r := gateResult(t)
	r.Metrics.RegimePerformance = nil
	if err := research.ValidateResult(r); err != nil {
		t.Fatal("legacy result no longer readable", err)
	}
	raw, _ := json.Marshal(r.Metrics)
	if strings.Contains(string(raw), "regime_performance") {
		t.Fatal("legacy JSON changed")
	}
	p := research.ResultGatePolicy{Enabled: true, RequireRegimeAnalysis: true}
	e, err := research.EvaluateMetricsGates(r.Metrics, p)
	if err != nil || e.Passed || !containsString(e.Reasons, "gate_regime_analysis_missing") {
		t.Fatal("coverage flag passed as performance", e, err)
	}
	d, err := research.DecideResultFromGates(r.Metrics, p, e)
	if err != nil || d.Outcome != research.OutcomeInconclusive || !containsString(d.Reasons, "validation_incomplete:regime_analysis") {
		t.Fatal("legacy evidence became candidate", d, err)
	}
}

func TestEmptyRegimeEvidenceCannotClaimAnalysisOrAuthorize(t *testing.T) {
	p, err := research.SummarizeRegimePerformance(context.Background(), nil)
	if err != nil || p.Version != research.RegimePerformanceVersion || len(p.Groups) != 0 {
		t.Fatal("empty producer", p, err)
	}
	m := research.Metrics{RegimePerformance: &p, RegimeAnalysisIncluded: true, NetPnL: "0", GrossProfit: "0", GrossLoss: "0", TotalFees: "0"}
	e, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, RequireRegimeAnalysis: true})
	if err != nil || e.Passed {
		t.Fatal("empty ledger authorized analysis", e, err)
	}
}

func TestRegimeReportsRetainEvidenceWithoutAliasingSource(t *testing.T) {
	in := testReportInput(t)
	in.Result.Metrics = regimeMetrics(t)
	report, err := research.BuildReport(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Result.Metrics.RegimePerformance.Groups[0].NetPnL = "999"
	if report.Result.Metrics.RegimePerformance.Groups[0].NetPnL != "0" {
		t.Fatal("report aliased source evidence")
	}
	raw, err := research.RenderReportMarkdown(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Entry Regime Performance", "entry-regime-net-v1", "expectancy is quote currency, not R", "| TREND_DOWN | 1 | 1 | 0 | 0 | 9.81 | 0.19 | 100 | undefined (no losses) | 9.81 |"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("report missing %q", want)
		}
	}
	raw, err = research.RenderReportJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	var loaded research.Report
	if err := json.Unmarshal(raw, &loaded); err != nil || !reflect.DeepEqual(loaded.Result.Metrics.RegimePerformance, report.Result.Metrics.RegimePerformance) {
		t.Fatal("regime evidence lost on JSON round trip", err)
	}
}

func TestNewResultOwnsItsRegimeEvidence(t *testing.T) {
	r := gateResult(t)
	in := research.ResultInput{RunID: r.RunID, FinalStatus: r.FinalStatus, Outcome: r.Outcome, Summary: r.Summary, Metrics: r.Metrics, Reasons: r.Reasons, RecordedAt: r.RecordedAt}
	owned, err := research.NewResult(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Metrics.RegimePerformance.Version = "mutated"
	in.Metrics.RegimePerformance.Groups[0].NetPnL = "999"
	if owned.Metrics.RegimePerformance.Version != research.RegimePerformanceVersion || owned.Metrics.RegimePerformance.Groups[0].NetPnL != "2" {
		t.Fatal("constructed result aliases caller evidence")
	}
}
