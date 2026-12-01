package research_test

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func riskSample(t *testing.T, id string, d backtest.Direction, entry, exit, stop, q string, costs backtest.CostModel) research.RiskAdjustedTrade {
	t.Helper()
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	trade, err := backtest.EvaluateRoundTrip(backtest.RoundTripInput{Direction: d, EntryTime: at, ExitTime: at.Add(time.Hour), EntryMidPrice: decimal.RequireFromString(entry), ExitMidPrice: decimal.RequireFromString(exit), Quantity: decimal.RequireFromString(q), Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	risk, err := research.NewInitialStopRisk(research.InitialStopRiskInput{TradeID: id, Direction: d, EntryAt: trade.Entry.Time, EntryPrice: trade.Entry.ExecutedPrice, StopLoss: decimal.RequireFromString(stop), Quantity: trade.Entry.Quantity})
	if err != nil {
		t.Fatal(err)
	}
	return research.RiskAdjustedTrade{Risk: risk, Trade: trade}
}
func zeroRiskCosts() backtest.CostModel {
	return backtest.CostModel{SlippageConservativeFactor: decimal.NewFromInt(1)}
}

func TestRiskReturnMeanIsPerTradeNotPooledMoney(t *testing.T) {
	for _, tc := range []struct {
		name      string
		samples   []research.RiskAdjustedTrade
		want, net string
	}{
		{"unequal risk", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "200", "210", "190", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "200", "190", "100", "1", zeroRiskCosts())}, "0.45", "0"},
		{"money win but R loss", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "200", "210", "100", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "100", "99", "99", "1", zeroRiskCosts())}, "-0.45", "9"},
		{"long gap loss", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "50", "90", "1", zeroRiskCosts())}, "-5", "-50"},
		{"short gap loss", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionShort, "100", "150", "110", "1", zeroRiskCosts())}, "-5", "-50"},
		{"breakeven", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "100", "90", "1", zeroRiskCosts())}, "0", "0"},
		{"mean rounds positive", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "101", "99", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "100", "100", "99", "1", zeroRiskCosts()), riskSample(t, "c", backtest.DirectionLong, "100", "100", "99", "1", zeroRiskCosts())}, "0.33333333333333333333333333333333", "1"},
		{"mean rounds negative", []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "99", "99", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "100", "100", "99", "1", zeroRiskCosts()), riskSample(t, "c", backtest.DirectionLong, "100", "100", "99", "1", zeroRiskCosts())}, "-0.33333333333333333333333333333334", "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := research.SummarizeRiskReturns(context.Background(), tc.samples)
			if err != nil || s.ExpectancyR != tc.want || !s.NetPnL.Equal(decimal.RequireFromString(tc.net)) || s.Trades != len(tc.samples) || s.RoundedTrades != 0 {
				t.Fatalf("summary %+v %v", s, err)
			}
			if err := research.ValidateRiskReturnSummary(context.Background(), s, tc.samples); err != nil {
				t.Fatal(err)
			}
			m, derived, err := research.MetricsWithRiskReturns(context.Background(), research.Metrics{Trades: len(tc.samples), NetPnL: tc.net, Expectancy: "123.456"}, tc.samples)
			if err != nil || m.ExpectancyR != tc.want || m.Expectancy != "123.456" || derived.LedgerSHA256 != s.LedgerSHA256 {
				t.Fatalf("projection %+v %v", m, err)
			}
			if tc.name == "money win but R loss" {
				g, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, ExpectancyUnit: research.ExpectancyUnitR, MinExpectancy: decimal.RequireFromString("0.05")})
				if err != nil || g.Passed {
					t.Fatal("cash profit hid a losing R mean", err)
				}
			}
		})
	}
}

func TestRiskReturnsUseExecutedEntryAndAllRecordedCosts(t *testing.T) {
	costs := backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(2), SlippageBPS: decimal.NewFromInt(3), SlippageConservativeFactor: decimal.RequireFromString("1.5")}
	for _, d := range []backtest.Direction{backtest.DirectionLong, backtest.DirectionShort} {
		t.Run(string(d), func(t *testing.T) {
			exit, stop := "120", "90"
			if d == backtest.DirectionShort {
				exit, stop = "80", "110"
			}
			var first string
			for _, q := range []string{"0.000000000000000000000001", "0.001", "1", "1000000"} {
				sample := riskSample(t, "trade", d, "100", exit, stop, q, costs)
				expectedRisk := sample.Trade.Entry.ExecutedPrice.Sub(decimal.RequireFromString(stop)).Abs().Mul(decimal.RequireFromString(q))
				if !sample.Risk.Amount.Equal(expectedRisk) {
					t.Fatal("initial risk is not executed-entry stop risk")
				}
				s, err := research.SummarizeRiskReturns(context.Background(), []research.RiskAdjustedTrade{sample})
				if err != nil {
					t.Fatal(err)
				}
				if first == "" {
					first = s.ExpectancyR
				} else if first != s.ExpectancyR {
					t.Fatal("R changed when only quantity scaled")
				}
				exact := new(big.Rat).Quo(sample.Trade.NetPnL.Rat(), sample.Risk.Amount.Rat())
				actual := decimal.RequireFromString(s.ExpectancyR).Rat()
				if actual.Cmp(exact) > 0 {
					t.Fatal("R rounded above true cost-inclusive return")
				}
				gap := new(big.Rat).Sub(exact, actual)
				if gap.Cmp(decimal.New(1, -research.RiskReturnDecimalPlaces).Rat()) >= 0 {
					t.Fatal("excessive R precision loss")
				}
				if !sample.Trade.Fees.IsPositive() || sample.Trade.NetPnL.Equal(sample.Trade.GrossPnL) {
					t.Fatal("fee fixture does not test costs")
				}
			}
		})
	}
}

func TestRiskReturnFloorCannotManufactureThresholdPass(t *testing.T) {
	for _, tc := range []struct {
		name, exit, stop, want string
		pass                   bool
	}{
		{"below boundary", "100.049999999999999999999999999999999999", "99", "0.04999999999999999999999999999999", false},
		{"exact boundary", "100.05", "99", "0.05", true},
		{"positive repeating", "101", "97", "0.33333333333333333333333333333333", true},
		{"negative repeating", "99", "97", "-0.33333333333333333333333333333334", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample := riskSample(t, "trade", backtest.DirectionLong, "100", tc.exit, tc.stop, "1", zeroRiskCosts())
			m, s, err := research.MetricsWithRiskReturns(context.Background(), research.Metrics{Trades: 1, NetPnL: sample.Trade.NetPnL.String()}, []research.RiskAdjustedTrade{sample})
			if err != nil || s.ExpectancyR != tc.want {
				t.Fatalf("summary %+v %v", s, err)
			}
			e, err := research.EvaluateMetricsGates(m, research.ResultGatePolicy{Enabled: true, MinExpectancy: decimal.RequireFromString("0.05"), ExpectancyUnit: research.ExpectancyUnitR})
			if err != nil || e.Passed != tc.pass {
				t.Fatalf("threshold %+v %v", e, err)
			}
		})
	}
}

func TestInitialRiskRejectsUnsafeCaptureAndCorruptAmounts(t *testing.T) {
	base := riskSample(t, "trade", backtest.DirectionLong, "100", "110", "90", "1", zeroRiskCosts()).Risk
	for _, tc := range []struct {
		name   string
		change func(*research.InitialStopRisk)
	}{
		{"unknown version", func(r *research.InitialStopRisk) { r.Version = "other" }}, {"missing identity", func(r *research.InitialStopRisk) { r.TradeID = "" }}, {"padded identity", func(r *research.InitialStopRisk) { r.TradeID = " padded " }}, {"unbounded identity", func(r *research.InitialStopRisk) { r.TradeID = strings.Repeat("a", 257) }},
		{"unknown side", func(r *research.InitialStopRisk) { r.Direction = "SIDEWAYS" }}, {"missing time", func(r *research.InitialStopRisk) { r.EntryAt = time.Time{} }}, {"non-UTC", func(r *research.InitialStopRisk) { r.EntryAt = r.EntryAt.In(time.FixedZone("local", 3600)) }}, {"submicrosecond", func(r *research.InitialStopRisk) { r.EntryAt = r.EntryAt.Add(time.Nanosecond) }},
		{"zero entry", func(r *research.InitialStopRisk) { r.EntryPrice = decimal.Zero }}, {"zero stop", func(r *research.InitialStopRisk) { r.StopLoss = decimal.Zero }}, {"zero quantity", func(r *research.InitialStopRisk) { r.Quantity = decimal.Zero }}, {"zero distance", func(r *research.InitialStopRisk) { r.StopLoss = r.EntryPrice }}, {"profitable side stop", func(r *research.InitialStopRisk) { r.StopLoss = decimal.NewFromInt(101) }},
		{"zero amount", func(r *research.InitialStopRisk) { r.Amount = decimal.Zero }}, {"changed amount", func(r *research.InitialStopRisk) { r.Amount = r.Amount.Add(decimal.NewFromInt(1)) }}, {"huge exponent", func(r *research.InitialStopRisk) { r.EntryPrice = decimal.New(1, 2147483647) }}, {"huge coefficient", func(r *research.InitialStopRisk) {
			r.Quantity = decimal.NewFromBigInt(new(big.Int).Lsh(big.NewInt(1), 2049), 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.change(&r)
			if err := research.ValidateInitialStopRisk(r); err == nil {
				t.Fatal("unsafe risk accepted")
			}
		})
	}
	for _, d := range []backtest.Direction{backtest.DirectionLong, backtest.DirectionShort} {
		stop := "90"
		if d == backtest.DirectionShort {
			stop = "110"
		}
		r, err := research.NewInitialStopRisk(research.InitialStopRiskInput{TradeID: "new", Direction: d, EntryAt: base.EntryAt, EntryPrice: base.EntryPrice, StopLoss: decimal.RequireFromString(stop), Quantity: base.Quantity})
		if err != nil || !r.Amount.Equal(base.Amount) {
			t.Fatal("directional risk capture failed", err)
		}
	}
	if got, err := research.NewInitialStopRisk(research.InitialStopRiskInput{}); err == nil || !reflect.DeepEqual(got, research.InitialStopRisk{}) {
		t.Fatal("invalid capture returned usable risk")
	}
}

func TestRiskReturnLedgerRejectsCorruptTradeAndPartialProjection(t *testing.T) {
	base := riskSample(t, "trade", backtest.DirectionLong, "100", "110", "90", "1", zeroRiskCosts())
	for _, tc := range []struct {
		name   string
		change func(*research.RiskAdjustedTrade)
	}{
		{"foreign side", func(s *research.RiskAdjustedTrade) { s.Trade.Direction = backtest.DirectionShort }}, {"entry time", func(s *research.RiskAdjustedTrade) { s.Trade.Entry.Time = s.Trade.Entry.Time.Add(time.Minute) }}, {"entry quantity", func(s *research.RiskAdjustedTrade) { s.Trade.Entry.Quantity = decimal.NewFromInt(2) }}, {"executed entry", func(s *research.RiskAdjustedTrade) { s.Trade.Entry.ExecutedPrice = decimal.NewFromInt(101) }},
		{"exit before entry", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.Time = s.Trade.Entry.Time.Add(-time.Hour) }}, {"exit quantity", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.Quantity = decimal.NewFromInt(2) }}, {"missing mid", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.MidPrice = decimal.Zero }}, {"inconsistent notional", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.Notional = decimal.NewFromInt(1) }}, {"negative fee", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.Fee = decimal.NewFromInt(-1) }},
		{"inconsistent fee", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.Fee = decimal.NewFromInt(1) }}, {"negative bps", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.SlippageBPS = decimal.NewFromInt(-1) }}, {"impossible impact", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.SpreadBPS = decimal.NewFromInt(10000) }}, {"unrecorded price impact", func(s *research.RiskAdjustedTrade) { s.Trade.Exit.SlippageBPS = decimal.NewFromInt(2) }},
		{"forged PnL", func(s *research.RiskAdjustedTrade) {
			s.Trade.GrossPnL = decimal.NewFromInt(50)
			s.Trade.NetPnL = decimal.NewFromInt(50)
		}}, {"fee total", func(s *research.RiskAdjustedTrade) { s.Trade.Fees = decimal.NewFromInt(1) }}, {"net total", func(s *research.RiskAdjustedTrade) { s.Trade.NetPnL = decimal.Zero }}, {"unbounded incidental return", func(s *research.RiskAdjustedTrade) { s.Trade.Return = decimal.New(1, -2147483647) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			tc.change(&s)
			got, err := research.SummarizeRiskReturns(context.Background(), []research.RiskAdjustedTrade{s})
			if err == nil || !reflect.DeepEqual(got, research.RiskReturnSummary{}) {
				t.Fatal("invalid trade returned a usable summary")
			}
		})
	}
	if _, err := research.SummarizeRiskReturns(context.Background(), []research.RiskAdjustedTrade{base, base}); err == nil {
		t.Fatal("duplicate identities counted twice")
	}
	for _, m := range []research.Metrics{{Trades: 2, NetPnL: "10"}, {Trades: 1, NetPnL: "999"}, {Trades: 1}, {Trades: 1, NetPnL: "NaN"}, {Trades: 1, NetPnL: "1e2147483647"}, {Trades: 1, NetPnL: "10", ExpectancyR: "100", RiskNormalizedTrades: 1}} {
		got, s, err := research.MetricsWithRiskReturns(context.Background(), m, []research.RiskAdjustedTrade{base})
		if err == nil || !reflect.DeepEqual(got, research.Metrics{}) || !reflect.DeepEqual(s, research.RiskReturnSummary{}) {
			t.Fatal("foreign/partial metric ledger accepted")
		}
	}
}

func TestRiskReturnSummaryIntegrityCancellationAndEmptyLedger(t *testing.T) {
	samples := []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "101", "97", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "100", "99", "97", "1", zeroRiskCosts())}
	s, err := research.SummarizeRiskReturns(context.Background(), samples)
	if err != nil || s.ExpectancyR != "-0.00000000000000000000000000000001" || s.RoundedTrades != 2 {
		t.Fatalf("signed flooring %+v %v", s, err)
	}
	for _, change := range []func(*research.RiskReturnSummary){func(s *research.RiskReturnSummary) { s.Version = "other" }, func(s *research.RiskReturnSummary) { s.LedgerSHA256 = "other" }, func(s *research.RiskReturnSummary) { s.Trades++ }, func(s *research.RiskReturnSummary) { s.RoundedTrades++ }, func(s *research.RiskReturnSummary) { s.ExpectancyR = "0" }, func(s *research.RiskReturnSummary) { s.NetPnL = decimal.NewFromInt(1) }, func(s *research.RiskReturnSummary) { s.SumR = decimal.Zero }} {
		bad := s
		change(&bad)
		if err := research.ValidateRiskReturnSummary(context.Background(), bad, samples); err == nil {
			t.Fatal("changed summary accepted")
		}
	}
	reversed, err := research.SummarizeRiskReturns(context.Background(), []research.RiskAdjustedTrade{samples[1], samples[0]})
	if err != nil || reversed.ExpectancyR != s.ExpectancyR || !reversed.SumR.Equal(s.SumR) || reversed.LedgerSHA256 == s.LedgerSHA256 {
		t.Fatal("mean is not permutation-invariant or ledger fingerprint lost order")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var loaded research.RiskReturnSummary
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	if err := research.ValidateRiskReturnSummary(context.Background(), loaded, samples); err != nil {
		t.Fatal(err)
	}
	empty, err := research.SummarizeRiskReturns(context.Background(), nil)
	if err != nil || empty.Trades != 0 || empty.ExpectancyR != "" || empty.Version == "" {
		t.Fatal("empty ledger fabricated a mean", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := research.SummarizeRiskReturns(ctx, samples); !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.RiskReturnSummary{}) {
		t.Fatal("cancelled call returned evidence")
	}
	if _, err := research.SummarizeRiskReturns(context.Background(), make([]research.RiskAdjustedTrade, research.MaxRiskReturnTrades+1)); err == nil {
		t.Fatal("oversized ledger accepted")
	}
}

func TestRiskReturnArithmeticDoesNotUseGlobalDivisionPrecision(t *testing.T) {
	sample := riskSample(t, "trade", backtest.DirectionLong, "100", "101", "97", "1", zeroRiskCosts())
	original := decimal.DivisionPrecision
	defer func() { decimal.DivisionPrecision = original }()
	for _, p := range []int{0, 2, 16, 50} {
		decimal.DivisionPrecision = p
		s, err := research.SummarizeRiskReturns(context.Background(), []research.RiskAdjustedTrade{sample})
		if err != nil || s.ExpectancyR != "0.33333333333333333333333333333333" {
			t.Fatal("global precision changed R", err)
		}
	}
}

type cancelAtRiskCheck struct {
	context.Context
	remaining int
	cancel    context.CancelFunc
}

func (c *cancelAtRiskCheck) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestRiskReturnCancellationDiscardsAlreadyCalculatedObservations(t *testing.T) {
	samples := []research.RiskAdjustedTrade{riskSample(t, "a", backtest.DirectionLong, "100", "101", "99", "1", zeroRiskCosts()), riskSample(t, "b", backtest.DirectionLong, "100", "102", "99", "1", zeroRiskCosts())}
	for _, stage := range []int{2, 3, 4} {
		ctx, cancel := context.WithCancel(context.Background())
		controlled := &cancelAtRiskCheck{Context: ctx, remaining: stage, cancel: cancel}
		got, err := research.SummarizeRiskReturns(controlled, samples)
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.RiskReturnSummary{}) {
			t.Fatal("partial or cancelled evidence escaped")
		}
	}
}
