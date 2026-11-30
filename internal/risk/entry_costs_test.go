package risk_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/risk"
	"github.com/shopspring/decimal"
)

func entryCostPolicy() risk.Policy {
	p := validPolicy()
	p.EntryCosts = &risk.EntryCostPolicy{Version: risk.EntryCostReserveV1, FeeBPS: decimal.NewFromInt(5)}
	return p
}

func sizingEvidence(t *testing.T, d risk.Decision) *risk.EntryCostSizing {
	t.Helper()
	for _, c := range d.Checks {
		if c.Sizing != nil {
			return c.Sizing
		}
	}
	t.Fatal("sizing evidence missing")
	return nil
}

func setEquity(in *risk.EvaluationInput, value decimal.Decimal) {
	in.Account.Equity = value
	in.Account.DayStartEquity = value
	in.Account.WeekStartEquity = value
	in.Account.PeakEquity = value
}

func TestEntryCostsSizeBothDirectionsAndExactStepBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*risk.Policy, *risk.EvaluationInput)
	}{
		{"long", "0.598", func(*risk.Policy, *risk.EvaluationInput) {}},
		{"long target beyond envelope", "0.598", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.TakeProfit = decimal.RequireFromString("100.126")
			in.Market.Instrument.TickSize = decimal.RequireFromString("0.001")
		}},
		{"short target beyond envelope", "0.598", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.Side = risk.SideShort
			in.Intent.StopLoss = decimal.NewFromInt(104)
			in.Intent.TakeProfit = decimal.RequireFromString("99.874")
			in.Market.Instrument.TickSize = decimal.RequireFromString("0.001")
		}},
		{"short", "0.598", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.Side = risk.SideShort
			in.Intent.StopLoss = decimal.NewFromInt(104)
			in.Intent.TakeProfit = decimal.NewFromInt(92)
		}},
		{"hypothesis tighter", "0.239", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.HypothesisMaxRiskPct = decimal.RequireFromString("0.1")
		}},
		{"non power of ten step", "0.597", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.003")
			in.Market.Instrument.MinOrderQuantity = in.Market.Instrument.QuantityStep
		}},
		{"zero costs exact budget", "0.625", func(p *risk.Policy, in *risk.EvaluationInput) {
			p.EntryCosts.FeeBPS = decimal.Zero
			p.MaxSpreadBPS = decimal.Zero
			p.MaxSlippageBPS = decimal.Zero
			in.Market.SpreadBPS = decimal.Zero
			in.Market.ExpectedSlippageBPS = decimal.Zero
		}},
		{"just below next step", "0.1", func(p *risk.Policy, in *risk.EvaluationInput) {
			p.EntryCosts.FeeBPS = decimal.Zero
			p.MaxSpreadBPS = decimal.Zero
			p.MaxSlippageBPS = decimal.Zero
			in.Market.SpreadBPS = decimal.Zero
			in.Market.ExpectedSlippageBPS = decimal.Zero
			in.Intent.StopLoss = decimal.NewFromInt(90)
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.1")
			setEquity(in, decimal.RequireFromString("799.99999999999999996"))
		}},
		{"inclusive next step", "0.2", func(p *risk.Policy, in *risk.EvaluationInput) {
			p.EntryCosts.FeeBPS = decimal.Zero
			p.MaxSpreadBPS = decimal.Zero
			p.MaxSlippageBPS = decimal.Zero
			in.Market.SpreadBPS = decimal.Zero
			in.Market.ExpectedSlippageBPS = decimal.Zero
			in.Intent.StopLoss = decimal.NewFromInt(90)
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.1")
			setEquity(in, decimal.NewFromInt(800))
		}},
		{"tiny prices and budget", "0.000000024", func(_ *risk.Policy, in *risk.EvaluationInput) {
			setEquity(in, decimal.RequireFromString("1e-18"))
			in.Intent.EntryPrice = decimal.RequireFromString("1e-12")
			in.Intent.StopLoss = decimal.RequireFromString("9e-13")
			in.Intent.TakeProfit = decimal.RequireFromString("1.2e-12")
			in.Market.Instrument.TickSize = decimal.RequireFromString("1e-15")
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("1e-9")
			in.Market.Instrument.MinOrderQuantity = in.Market.Instrument.QuantityStep
			in.Market.Instrument.MinNotional = decimal.Zero
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := entryCostPolicy()
			in := validInput()
			in.Intent.StopLoss = decimal.NewFromInt(96)
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.001")
			in.Market.Instrument.MinOrderQuantity = in.Market.Instrument.QuantityStep
			tc.change(&p, &in)
			got, err := mustEngine(t, p).Evaluate(in)
			if err != nil || !got.Approved {
				t.Fatalf("sizing failed %+v %v", got, err)
			}
			assertDecimal(t, "quantity", got.FinalQuantity, tc.want)
			s := sizingEvidence(t, got)
			if !s.ReservedLoss.Equal(s.Quantity.Mul(s.LossPerUnit)) || s.ReservedLoss.GreaterThan(s.Budget) || s.Quantity.Add(s.QuantityStep).Mul(s.LossPerUnit).LessThanOrEqual(s.Budget) {
				t.Fatal("quantity is unsafe or not maximal")
			}
			if !got.MaxLoss.Equal(got.FinalQuantity.Mul(in.Intent.EntryPrice.Sub(in.Intent.StopLoss).Abs())) {
				t.Fatal("reference max_loss semantics changed")
			}
			if tc.name == "long" || tc.name == "short" {
				assertDecimal(t, "fee per unit", s.EntryFeePerUnit, "0.0500625")
				assertDecimal(t, "reserved loss", s.ReservedLoss, "2.496687375")
			}
		})
	}
}

func TestEntryCostSafetyAndPolicyBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, check string
		change      func(*risk.Policy, *risk.EvaluationInput)
	}{
		{"long target reached", "entry_costs_reserved", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.TakeProfit = decimal.RequireFromString("100.125")
			in.Market.Instrument.TickSize = decimal.RequireFromString("0.001")
		}},
		{"short target reached", "entry_costs_reserved", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Intent.Side = risk.SideShort
			in.Intent.StopLoss = decimal.NewFromInt(104)
			in.Intent.TakeProfit = decimal.RequireFromString("99.875")
			in.Market.Instrument.TickSize = decimal.RequireFromString("0.001")
		}},
		{"minimum lot no longer fits", "quantity_valid", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Market.Instrument.QuantityStep = decimal.NewFromInt(1)
			in.Market.Instrument.MinOrderQuantity = decimal.NewFromInt(1)
		}},
		{"minimum notional envelope", "min_notional", func(_ *risk.Policy, in *risk.EvaluationInput) {
			in.Market.Instrument.MinNotional = decimal.RequireFromString("59.8")
		}},
		{"portfolio envelope", "portfolio_exposure", func(p *risk.Policy, in *risk.EvaluationInput) {
			p.MaxPortfolioExposurePct = decimal.RequireFromString("5.98")
			p.MaxCorrelatedExposurePct = p.MaxPortfolioExposurePct
		}},
		{"correlated envelope", "correlated_exposure", func(p *risk.Policy, in *risk.EvaluationInput) {
			p.MaxCorrelatedExposurePct = decimal.RequireFromString("5.98")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := entryCostPolicy()
			in := validInput()
			in.Intent.StopLoss = decimal.NewFromInt(96)
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.001")
			tc.change(&p, &in)
			got, err := mustEngine(t, p).Evaluate(in)
			if err != nil || got.Approved || !got.FinalQuantity.IsZero() || !got.MaxLoss.IsZero() {
				t.Fatalf("unsafe sizing %+v %v", got, err)
			}
			assertCheckFailed(t, got.Checks, tc.check)
		})
	}
	for _, change := range []func(*risk.Policy){
		func(p *risk.Policy) { p.EntryCosts.Version = "unknown" }, func(p *risk.Policy) { p.EntryCosts.FeeBPS = decimal.NewFromInt(-1) }, func(p *risk.Policy) { p.EntryCosts.FeeBPS = decimal.NewFromInt(10000) }, func(p *risk.Policy) { p.MaxSpreadBPS = decimal.NewFromInt(20000) }, func(p *risk.Policy) { p.MaxSlippageBPS = decimal.NewFromInt(10000) }, func(p *risk.Policy) { p.AllowedMode = risk.ModeLive },
	} {
		p := entryCostPolicy()
		change(&p)
		if _, err := risk.NewTradeRiskEngine(p); err == nil {
			t.Fatal("invalid cost reserve policy accepted")
		}
	}
}

func TestEntryCostSizingIsMonotonicAndScaleInvariant(t *testing.T) {
	for _, field := range []string{"fee", "spread", "slippage"} {
		t.Run(field, func(t *testing.T) {
			previous := decimal.NewFromInt(100)
			for _, v := range []int64{0, 1, 5, 10, 50} {
				p := entryCostPolicy()
				in := validInput()
				in.Intent.StopLoss = decimal.NewFromInt(96)
				in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.001")
				in.Market.SpreadBPS = decimal.Zero
				in.Market.ExpectedSlippageBPS = decimal.Zero
				switch field {
				case "fee":
					p.EntryCosts.FeeBPS = decimal.NewFromInt(v)
				case "spread":
					p.MaxSpreadBPS = decimal.NewFromInt(v)
				case "slippage":
					p.MaxSlippageBPS = decimal.NewFromInt(v)
				}
				got, err := mustEngine(t, p).Evaluate(in)
				if err != nil || !got.Approved || got.FinalQuantity.GreaterThan(previous) {
					t.Fatalf("increasing costs increased size %+v %v", got, err)
				}
				previous = got.FinalQuantity
			}
		})
	}
	for _, factor := range []string{"0.00000001", "1", "100000000"} {
		t.Run("scale_"+factor, func(t *testing.T) {
			p := entryCostPolicy()
			in := validInput()
			in.Intent.StopLoss = decimal.NewFromInt(96)
			in.Market.Instrument.QuantityStep = decimal.RequireFromString("0.001")
			scale := decimal.RequireFromString(factor)
			setEquity(&in, in.Account.Equity.Mul(scale))
			in.Intent.EntryPrice = in.Intent.EntryPrice.Mul(scale)
			in.Intent.StopLoss = in.Intent.StopLoss.Mul(scale)
			in.Intent.TakeProfit = in.Intent.TakeProfit.Mul(scale)
			in.Market.Instrument.TickSize = in.Market.Instrument.TickSize.Mul(scale)
			in.Market.Instrument.MinNotional = in.Market.Instrument.MinNotional.Mul(scale)
			got, err := mustEngine(t, p).Evaluate(in)
			if err != nil || !got.Approved {
				t.Fatalf("scale changed eligibility %+v %v", got, err)
			}
			assertDecimal(t, "scale-invariant quantity", got.FinalQuantity, "0.598")
		})
	}
}

func TestEntryCostSnapshotsOwnPolicyAndAuditEvidence(t *testing.T) {
	p := entryCostPolicy()
	engine := mustEngine(t, p)
	p.EntryCosts.FeeBPS = decimal.NewFromInt(99)
	snapshot := engine.PolicySnapshot()
	snapshot.EntryCosts.Version = "changed"
	snapshot.EntryCosts.FeeBPS = decimal.NewFromInt(100)
	if !engine.PolicySnapshot().EntryCosts.FeeBPS.Equal(decimal.NewFromInt(5)) || engine.PolicySnapshot().EntryCosts.Version != risk.EntryCostReserveV1 {
		t.Fatal("policy aliases constructor/snapshot")
	}
	in := validInput()
	got, err := engine.Evaluate(in)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := risk.NewDecisionAuditRecord(risk.DecisionAuditInput{DecisionID: "entry_cost_audit", Decision: got, Intent: in.Intent, Runtime: in.Runtime, RecordedAt: in.EvaluatedAt})
	if err != nil {
		t.Fatal(err)
	}
	sizingEvidence(t, got).Budget = decimal.NewFromInt(999)
	if err := risk.ValidateDecisionAuditRecord(audit); err != nil {
		t.Fatal("audit aliases caller evidence", err)
	}
	raw, err := json.Marshal(audit)
	if err != nil {
		t.Fatal(err)
	}
	var decoded risk.DecisionAuditRecord
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := risk.ValidateDecisionAuditRecord(decoded); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"quantity", "reserved loss", "loss per unit", "step", "stop distance", "prices", "version", "missing", "duplicate"} {
		t.Run(field, func(t *testing.T) {
			var changed risk.DecisionAuditRecord
			if err := json.Unmarshal(raw, &changed); err != nil {
				t.Fatal(err)
			}
			s := sizingEvidence(t, changed.Decision)
			switch field {
			case "quantity":
				s.Quantity = s.Quantity.Add(s.QuantityStep)
			case "reserved loss":
				s.ReservedLoss = decimal.Zero
			case "loss per unit":
				s.LossPerUnit = decimal.NewFromInt(1)
			case "step":
				s.QuantityStep = decimal.Zero
			case "stop distance":
				s.StopDistance = decimal.NewFromInt(1)
			case "prices":
				s.MaxEntryPrice = s.MaxEntryPrice.Add(decimal.NewFromInt(1))
			case "version":
				s.Version = "other"
			case "missing":
				for i := range changed.Decision.Checks {
					changed.Decision.Checks[i].Sizing = nil
				}
			case "duplicate":
				changed.Decision.Checks = append(changed.Decision.Checks, risk.Check{Name: "entry_costs_reserved", Passed: true, Sizing: s})
			}
			if err := risk.ValidateDecisionAuditRecord(changed); err == nil {
				t.Fatal("tampered evidence accepted")
			}
		})
	}
}

func TestEntryCostNilPolicyPreservesLegacyDecisionShape(t *testing.T) {
	p := validPolicy()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "EntryCosts") {
		t.Fatal("legacy policy JSON changed")
	}
	got, err := mustEngine(t, p).Evaluate(validInput())
	if err != nil || !got.Approved {
		t.Fatal(err)
	}
	assertDecimal(t, "legacy quantity", got.FinalQuantity, "0.25")
	for _, c := range got.Checks {
		if c.Sizing != nil || c.Name == "entry_costs_reserved" {
			t.Fatal("legacy decision acquired new evidence")
		}
	}
	encoded, err := json.Marshal(got.Checks)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "sizing") {
		t.Fatal(fmt.Sprintf("legacy checks JSON changed: %s", encoded))
	}
}

func TestEntryCostPolicyKeepsStrictLossAndDrawdownBoundariesExact(t *testing.T) {
	for _, tc := range []struct {
		name, check string
		allowed     bool
		change      func(*risk.EvaluationInput)
	}{
		{"tiny daily below", "daily_loss_available", true, func(in *risk.EvaluationInput) {
			in.Account.DayStartEquity = decimal.RequireFromString("1e-18")
			in.Account.DailyLoss = decimal.RequireFromString("0.000000000000000000009999999999999999999")
		}},
		{"tiny daily equal", "daily_loss_available", false, func(in *risk.EvaluationInput) {
			in.Account.DayStartEquity = decimal.RequireFromString("1e-18")
			in.Account.DailyLoss = decimal.RequireFromString("1e-20")
		}},
		{"tiny weekly equal", "weekly_loss_available", false, func(in *risk.EvaluationInput) {
			in.Account.WeekStartEquity = decimal.RequireFromString("1e-18")
			in.Account.WeeklyLoss = decimal.RequireFromString("3e-20")
		}},
		{"drawdown just below", "drawdown_available", true, func(in *risk.EvaluationInput) {
			in.Account.Equity = decimal.RequireFromString("920.00000000000000000001")
		}},
		{"drawdown equal", "drawdown_available", false, func(in *risk.EvaluationInput) { in.Account.Equity = decimal.NewFromInt(920) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := entryCostPolicy()
			in := validInput()
			tc.change(&in)
			got, err := mustEngine(t, p).Evaluate(in)
			if err != nil || got.Approved != tc.allowed {
				t.Fatalf("exact boundary %+v %v", got, err)
			}
			if !tc.allowed {
				assertCheckFailed(t, got.Checks, tc.check)
			}
		})
	}
}
