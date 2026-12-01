package research

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/shopspring/decimal"
)

func TestTrendReplayCapturesInitialRiskBeforeDifferentFutureExits(t *testing.T) {
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	p := domain.TrendExperimentPlan{InitialEquity: decimal.NewFromInt(1000), RiskPerTradePct: decimal.RequireFromString("0.25"), QuantityStep: decimal.RequireFromString("0.001"), MinNotional: decimal.NewFromInt(1), MaxHoldingCandles: 2, DevelopmentStart: at}
	var first *domain.InitialStopRisk
	for _, scenario := range []string{"winner", "gap loss"} {
		t.Run(scenario, func(t *testing.T) {
			var candles []marketdata.Candle
			for i := 0; i < 5; i++ {
				open := at.Add(time.Duration(i) * time.Hour)
				candles = append(candles, marketdata.Candle{OpenTime: open, CloseTime: open.Add(time.Hour), Open: decimal.NewFromInt(100), High: decimal.NewFromInt(101), Low: decimal.NewFromInt(99), Close: decimal.NewFromInt(100)})
			}
			if scenario == "winner" {
				candles[3].Open = decimal.NewFromInt(110)
				candles[3].High = decimal.NewFromInt(115)
				candles[3].Low = decimal.NewFromInt(109)
				candles[3].Close = decimal.NewFromInt(112)
			} else {
				candles[3].Open = decimal.NewFromInt(80)
				candles[3].High = decimal.NewFromInt(85)
				candles[3].Low = decimal.NewFromInt(75)
				candles[3].Close = decimal.NewFromInt(80)
			}
			signalAt := func(index int) (strategy.Signal, error) {
				if index != 1 {
					return strategy.Signal{Type: strategy.SignalNoTrade}, nil
				}
				return strategy.Signal{Trade: &strategy.TradeSignal{Side: strategy.SideLong, CreatedAt: candles[index].CloseTime, StopLoss: decimal.NewFromInt(90), TakeProfit: decimal.NewFromInt(120)}}, nil
			}
			r, err := replayTrendPeriod(context.Background(), p, candles, candles[2].OpenTime, candles[4].CloseTime, backtest.CostModel{SlippageConservativeFactor: decimal.NewFromInt(1)}, signalAt)
			if err != nil || len(r.Trades) != 1 || r.Trades[0].InitialRisk == nil || r.RiskReturns == nil {
				t.Fatalf("missing captured risk %+v %v", r, err)
			}
			if err := validateTrendRiskReturns(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			risk := r.Trades[0].InitialRisk
			if !risk.EntryAt.Equal(candles[2].OpenTime) || !risk.Amount.Equal(decimal.RequireFromString("2.5")) || !risk.EntryPrice.Equal(decimal.NewFromInt(100)) {
				t.Fatal("wrong entry-time risk", risk)
			}
			if first == nil {
				copy := *risk
				first = &copy
			} else {
				a, _ := domain.ExperimentHash(first)
				b, _ := domain.ExperimentHash(risk)
				if a != b {
					t.Fatal("future exit changed initial-risk evidence")
				}
			}
			want := "1.2"
			if scenario == "gap loss" {
				want = "-2"
			}
			if r.RiskReturns.ExpectancyR != want || r.RiskReturns.Trades != 1 {
				t.Fatalf("wrong auto R %+v", r.RiskReturns)
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var loaded TrendExperimentPeriod
			if err := json.Unmarshal(raw, &loaded); err != nil {
				t.Fatal(err)
			}
			if err := validateTrendRiskReturns(context.Background(), loaded); err != nil {
				t.Fatal("risk report lost evidence on roundtrip", err)
			}
		})
	}
}

func enrichDiagnosticRisk(t *testing.T) DevelopmentDiagnosticInput {
	t.Helper()
	in := diagnosticFixture(t)
	for i := range in.Development.Trades {
		row := &in.Development.Trades[i]
		row.Stop = decimal.NewFromInt(90)
		risk, err := domain.NewInitialStopRisk(domain.InitialStopRiskInput{TradeID: row.Trade.Entry.Time.Format(time.RFC3339), Direction: backtest.DirectionLong, EntryAt: row.Trade.Entry.Time, EntryPrice: row.Trade.Entry.ExecutedPrice, StopLoss: row.Stop, Quantity: row.Trade.Entry.Quantity})
		if err != nil {
			t.Fatal(err)
		}
		row.InitialRisk = &risk
	}
	samples, err := trendRiskSamples(context.Background(), in.Development)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := domain.SummarizeRiskReturns(context.Background(), samples)
	if err != nil {
		t.Fatal(err)
	}
	in.Development.RiskReturns = &summary
	return in
}

func TestDevelopmentDiagnosticsValidateEnrichmentButDoNotBackfillLegacy(t *testing.T) {
	legacy := diagnosticFixture(t)
	before, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DiagnoseDevelopment(context.Background(), legacy); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(legacy)
	if string(before) != string(after) || strings.Contains(string(after), "\"InitialRisk\"") || strings.Contains(string(after), "\"RiskReturns\"") {
		t.Fatal("legacy diagnostics fabricated risk evidence")
	}
	valid := enrichDiagnosticRisk(t)
	if _, err := DiagnoseDevelopment(context.Background(), valid); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*DevelopmentDiagnosticInput)
	}{
		{"missing observation", func(in *DevelopmentDiagnosticInput) { in.Development.Trades[0].InitialRisk = nil }},
		{"missing summary", func(in *DevelopmentDiagnosticInput) { in.Development.RiskReturns = nil }},
		{"changed original stop", func(in *DevelopmentDiagnosticInput) { in.Development.Trades[0].Stop = decimal.NewFromInt(80) }},
		{"changed risk amount", func(in *DevelopmentDiagnosticInput) {
			in.Development.Trades[0].InitialRisk.Amount = decimal.NewFromInt(1)
		}},
		{"changed entry timestamp", func(in *DevelopmentDiagnosticInput) {
			in.Development.Trades[0].InitialRisk.EntryAt = in.Development.Trades[0].InitialRisk.EntryAt.Add(time.Minute)
		}},
		{"changed average", func(in *DevelopmentDiagnosticInput) { in.Development.RiskReturns.ExpectancyR = "999" }},
		{"changed fingerprint", func(in *DevelopmentDiagnosticInput) { in.Development.RiskReturns.LedgerSHA256 = "bad" }},
		{"changed count", func(in *DevelopmentDiagnosticInput) { in.Development.RiskReturns.Trades-- }},
		{"changed PnL", func(in *DevelopmentDiagnosticInput) { in.Development.RiskReturns.NetPnL = decimal.Zero }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := enrichDiagnosticRisk(t)
			tc.change(&in)
			if _, err := DiagnoseDevelopment(context.Background(), in); err == nil {
				t.Fatal("corrupt enriched report accepted")
			}
		})
	}
}
