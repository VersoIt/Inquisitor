package strategy_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/risk"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

func TestReservedPaperSizeFitsActualFillAtEveryModeledCostCorner(t *testing.T) {
	for _, side := range []risk.Side{risk.SideLong, risk.SideShort} {
		t.Run(string(side), func(t *testing.T) {
			f := testutil.PaperRisk(t)
			f.Policy.EntryCosts = &risk.EntryCostPolicy{Version: risk.EntryCostReserveV1, FeeBPS: decimal.NewFromInt(5)}
			f.Input.Market.Instrument.QuantityStep = decimal.RequireFromString("0.001")
			f.Input.Market.Instrument.MinOrderQuantity = f.Input.Market.Instrument.QuantityStep
			if side == risk.SideShort {
				f.Input.Intent.Side = side
				f.Input.Intent.StopLoss = decimal.NewFromInt(104)
				f.Input.Intent.TakeProfit = decimal.NewFromInt(92)
			}
			e := f.Evaluation(t)
			a, err := strategy.ResolvePaperAuthorization(strategy.PaperAuthorization{Grant: f.Approval.Grant, Evidence: f.Approval.Evidence}, f.Approval.Policy, risk.ModePaper, f.Regime.Symbol, f.Regime.Interval, f.Regime.Regime, f.Approval.Now)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := strategy.NewPaperSignalTicket(e, a, f.Approval.Now)
			if err != nil {
				t.Fatal(err)
			}
			if !ticket.Quantity.Equal(decimal.RequireFromString("0.598")) {
				t.Fatalf("fine-step quantity %s", ticket.Quantity)
			}
			for _, spread := range []int64{0, 5} {
				for _, slip := range []int64{0, 10} {
					for _, fee := range []int64{0, 5} {
						t.Run(fmt.Sprintf("spread_%d_slip_%d_fee_%d", spread, slip, fee), func(t *testing.T) {
							direction := backtest.DirectionLong
							if side == risk.SideShort {
								direction = backtest.DirectionShort
							}
							fill, err := backtest.EvaluateFill(backtest.FillInput{Direction: direction, Role: backtest.FillRoleEntry, Time: f.Approval.Now, MidPrice: e.Context.Input.Intent.EntryPrice, Quantity: ticket.Quantity, Liquidity: backtest.LiquidityTaker,
								Costs: backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(fee), TakerFeeBPS: decimal.NewFromInt(fee), SpreadBPS: decimal.NewFromInt(spread), SlippageBPS: decimal.NewFromInt(slip), SlippageConservativeFactor: decimal.NewFromInt(1)}})
							if err != nil {
								t.Fatal(err)
							}
							if err := strategy.CheckPaperSignalFillBudget(e, ticket, fill.ExecutedPrice, fill.Fee, fill.SpreadBPS, fill.SlippageBPS); err != nil {
								t.Fatal("modeled costs do not fit reserved size", err)
							}
							budget := e.Context.Input.Account.Equity.Mul(f.Policy.RiskPerTradePct).Shift(-2)
							if fill.ExecutedPrice.Sub(ticket.StopLoss).Abs().Mul(ticket.Quantity).Add(fill.Fee).GreaterThan(budget) {
								t.Fatal("actual entry loss exceeded budget")
							}
						})
					}
				}
			}
			// Reservation must not relax the hard actual-loss guard.
			price := e.Context.Input.Intent.EntryPrice
			feeAtLimit := e.Context.Input.Account.Equity.Mul(f.Policy.RiskPerTradePct).Shift(-2).Sub(price.Sub(ticket.StopLoss).Abs().Mul(ticket.Quantity))
			if err := strategy.CheckPaperSignalFillBudget(e, ticket, price, feeAtLimit, decimal.Zero, decimal.Zero); err != nil {
				t.Fatal("inclusive actual budget rejected", err)
			}
			if err := strategy.CheckPaperSignalFillBudget(e, ticket, price, feeAtLimit.Add(decimal.RequireFromString("1e-20")), decimal.Zero, decimal.Zero); err == nil {
				t.Fatal("actual budget overrun accepted")
			}
		})
	}
}

func TestVersionedPaperRiskRoundTripRetainsEvidenceAndRejectsTampering(t *testing.T) {
	f := testutil.PaperRisk(t)
	legacy := f.Evaluation(t)
	current := f.Policy.Clone()
	current.EntryCosts = &risk.EntryCostPolicy{Version: risk.EntryCostReserveV1, FeeBPS: decimal.NewFromInt(5)}
	if err := strategy.CheckPaperRiskPolicy(legacy, current); err == nil {
		t.Fatal("old sizing became a current fill permit")
	}
	if err := strategy.ValidatePaperRiskEvaluation(legacy); err != nil {
		t.Fatal("historical replay broken", err)
	}
	f.Policy = current
	e := f.Evaluation(t)
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var saved strategy.PaperRiskEvaluation
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if err := strategy.ValidatePaperRiskEvaluation(saved); err != nil {
		t.Fatal("versioned replay broken", err)
	}
	if !strategy.EquivalentPaperRiskEvaluation(e, saved) {
		t.Fatal("round trip changed evidence")
	}
	saved.Context.Policy.EntryCosts.FeeBPS = decimal.NewFromInt(6)
	if err := strategy.ValidatePaperRiskEvaluation(saved); err == nil {
		t.Fatal("changed reserve policy accepted")
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for i := range saved.Audit.Decision.Checks {
		if saved.Audit.Decision.Checks[i].Sizing != nil {
			saved.Audit.Decision.Checks[i].Sizing.EntryFeePerUnit = decimal.Zero
		}
	}
	if err := strategy.ValidatePaperRiskEvaluation(saved); err == nil {
		t.Fatal("changed reserve evidence accepted")
	}
}
