package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

const InitialStopRiskVersion = "executed-entry-stop-risk-v1"
const RiskReturnVersion = "risk-returns-floor32-v1"
const RiskReturnDecimalPlaces int32 = 32
const MaxRiskReturnTrades = 100000

type InitialStopRiskInput struct {
	TradeID                        string
	Direction                      backtest.Direction
	EntryAt                        time.Time
	EntryPrice, StopLoss, Quantity decimal.Decimal
}

type InitialStopRisk struct {
	Version, TradeID                       string
	Direction                              backtest.Direction
	EntryAt                                time.Time
	EntryPrice, StopLoss, Quantity, Amount decimal.Decimal
}

type RiskAdjustedTrade struct {
	Risk  InitialStopRisk
	Trade backtest.RoundTrip
}

type RiskReturnSummary struct {
	Version, LedgerSHA256 string
	Trades, RoundedTrades int
	SumR, NetPnL          decimal.Decimal
	ExpectancyR           string `json:",omitempty"`
}

// NewInitialStopRisk captures modeled price risk at entry, before an exit exists.
// Fees and realized execution costs belong in the eventual net-PnL numerator.
func NewInitialStopRisk(in InitialStopRiskInput) (InitialStopRisk, error) {
	r := InitialStopRisk{Version: InitialStopRiskVersion, TradeID: in.TradeID, Direction: in.Direction, EntryAt: in.EntryAt, EntryPrice: in.EntryPrice, StopLoss: in.StopLoss, Quantity: in.Quantity}
	if err := validateInitialRiskBasis(r); err != nil {
		return InitialStopRisk{}, err
	}
	r.Amount = r.EntryPrice.Sub(r.StopLoss).Abs().Mul(r.Quantity)
	if err := ValidateInitialStopRisk(r); err != nil {
		return InitialStopRisk{}, err
	}
	return r, nil
}

func riskDecimalBounded(d decimal.Decimal) bool {
	return d.Exponent() >= -128 && d.Exponent() <= 128 && d.Coefficient().BitLen() <= 2048
}

func riskSummaryDecimalBounded(d decimal.Decimal) bool {
	// Summation can align a 256-place exponent span and add up to 100,000 rows.
	return d.Exponent() >= -128 && d.Exponent() <= 128 && d.Coefficient().BitLen() <= 3072
}

func riskTimeValid(at time.Time) bool {
	_, offset := at.Zone()
	return !at.IsZero() && at.Year() >= 1 && at.Year() <= 9999 && offset == 0 && at.Equal(at.Truncate(time.Microsecond))
}

func validateInitialRiskBasis(r InitialStopRisk) error {
	if r.Version != InitialStopRiskVersion || r.TradeID == "" || r.TradeID != strings.TrimSpace(r.TradeID) || len(r.TradeID) > 256 || !backtest.KnownDirection(r.Direction) || !riskTimeValid(r.EntryAt) {
		return fmt.Errorf("initial stop risk requires versioned identity, direction and UTC entry time")
	}
	for _, v := range []decimal.Decimal{r.EntryPrice, r.StopLoss, r.Quantity} {
		if !riskDecimalBounded(v) || !v.IsPositive() {
			return fmt.Errorf("initial stop risk requires bounded positive prices and quantity")
		}
	}
	if r.Direction == backtest.DirectionLong && !r.StopLoss.LessThan(r.EntryPrice) || r.Direction == backtest.DirectionShort && !r.StopLoss.GreaterThan(r.EntryPrice) {
		return fmt.Errorf("initial stop must be on the loss side of executed entry")
	}
	return nil
}

func ValidateInitialStopRisk(r InitialStopRisk) error {
	if err := validateInitialRiskBasis(r); err != nil {
		return err
	}
	if !riskDecimalBounded(r.Amount) || !r.Amount.IsPositive() || !r.Amount.Equal(r.EntryPrice.Sub(r.StopLoss).Abs().Mul(r.Quantity)) {
		return fmt.Errorf("initial risk amount differs from original stop distance times quantity")
	}
	return nil
}

func validateRiskFill(f backtest.Fill, direction backtest.Direction, entry bool) error {
	if !riskTimeValid(f.Time) {
		return fmt.Errorf("risk-return fill requires UTC time at microsecond precision")
	}
	for _, v := range []decimal.Decimal{f.MidPrice, f.ExecutedPrice, f.Quantity, f.Notional, f.Fee, f.FeeBPS, f.SpreadBPS, f.SlippageBPS} {
		if !riskDecimalBounded(v) {
			return fmt.Errorf("risk-return fill numeric bounds exceeded")
		}
	}
	if !f.MidPrice.IsPositive() || !f.ExecutedPrice.IsPositive() || !f.Quantity.IsPositive() || f.Fee.IsNegative() || f.FeeBPS.IsNegative() || f.SpreadBPS.IsNegative() || f.SlippageBPS.IsNegative() {
		return fmt.Errorf("risk-return fill prices, quantity or costs are invalid")
	}
	impact := f.SpreadBPS.Add(f.SlippageBPS).Shift(-4)
	if !impact.LessThan(decimal.NewFromInt(1)) {
		return fmt.Errorf("risk-return fill price impact is invalid")
	}
	factor := decimal.NewFromInt(1).Sub(impact)
	if direction == backtest.DirectionLong && entry || direction == backtest.DirectionShort && !entry {
		factor = decimal.NewFromInt(1).Add(impact)
	}
	if !f.ExecutedPrice.Equal(f.MidPrice.Mul(factor)) || !f.Notional.Equal(f.ExecutedPrice.Mul(f.Quantity)) || !f.Fee.Equal(f.Notional.Mul(f.FeeBPS).Shift(-4)) {
		return fmt.Errorf("risk-return fill price, notional or fees do not reconcile")
	}
	return nil
}

func ValidateRiskAdjustedTrade(s RiskAdjustedTrade) error {
	if err := ValidateInitialStopRisk(s.Risk); err != nil {
		return err
	}
	r, t := s.Risk, s.Trade
	if t.Direction != r.Direction || !t.Entry.Time.Equal(r.EntryAt) || !t.Entry.ExecutedPrice.Equal(r.EntryPrice) || !t.Entry.Quantity.Equal(r.Quantity) {
		return fmt.Errorf("trade differs from captured entry risk")
	}
	if err := validateRiskFill(t.Entry, t.Direction, true); err != nil {
		return err
	}
	if err := validateRiskFill(t.Exit, t.Direction, false); err != nil {
		return err
	}
	if t.Exit.Time.Before(t.Entry.Time) || !t.Exit.Quantity.Equal(t.Entry.Quantity) {
		return fmt.Errorf("risk-return trade chronology or quantity is invalid")
	}
	for _, v := range []decimal.Decimal{t.GrossPnL, t.Fees, t.NetPnL, t.Return} {
		if !riskDecimalBounded(v) {
			return fmt.Errorf("risk-return trade numeric bounds exceeded")
		}
	}
	gross := t.Exit.ExecutedPrice.Sub(t.Entry.ExecutedPrice).Mul(t.Entry.Quantity)
	if t.Direction == backtest.DirectionShort {
		gross = gross.Neg()
	}
	if !t.GrossPnL.Equal(gross) || !t.Fees.Equal(t.Entry.Fee.Add(t.Exit.Fee)) || !t.NetPnL.Equal(gross.Sub(t.Fees)) {
		return fmt.Errorf("risk-return trade net PnL does not reconcile with fills")
	}
	return nil
}

// Floor each signed ratio before aggregation: rounding must never turn a value
// just below a research threshold into a passing value. No global Div precision.
func floorRiskRatio(n, d decimal.Decimal) (decimal.Decimal, bool) {
	q, rem := n.QuoRem(d, RiskReturnDecimalPlaces)
	if !rem.IsZero() && n.IsNegative() {
		q = q.Sub(decimal.New(1, -RiskReturnDecimalPlaces))
	}
	return q, !rem.IsZero()
}

func SummarizeRiskReturns(ctx context.Context, samples []RiskAdjustedTrade) (RiskReturnSummary, error) {
	if err := ctx.Err(); err != nil {
		return RiskReturnSummary{}, err
	}
	if len(samples) > MaxRiskReturnTrades {
		return RiskReturnSummary{}, fmt.Errorf("risk-return ledger exceeds safety limit")
	}
	out := RiskReturnSummary{Version: RiskReturnVersion, Trades: len(samples)}
	seen := make(map[string]struct{}, len(samples))
	hash := sha256.New()
	_, _ = hash.Write([]byte(RiskReturnVersion + "\n"))
	encoder := json.NewEncoder(hash)
	for i, s := range samples {
		if err := ctx.Err(); err != nil {
			return RiskReturnSummary{}, err
		}
		if err := ValidateRiskAdjustedTrade(s); err != nil {
			return RiskReturnSummary{}, fmt.Errorf("risk-return trade %d: %w", i, err)
		}
		if _, ok := seen[s.Risk.TradeID]; ok {
			return RiskReturnSummary{}, fmt.Errorf("duplicate risk-return trade identity")
		}
		seen[s.Risk.TradeID] = struct{}{}
		r, rounded := floorRiskRatio(s.Trade.NetPnL, s.Risk.Amount)
		out.SumR = out.SumR.Add(r)
		out.NetPnL = out.NetPnL.Add(s.Trade.NetPnL)
		if rounded {
			out.RoundedTrades++
		}
		if err := encoder.Encode(s); err != nil {
			return RiskReturnSummary{}, err
		}
	}
	if out.Trades > 0 {
		mean, _ := floorRiskRatio(out.SumR, decimal.NewFromInt(int64(out.Trades)))
		out.ExpectancyR = mean.String()
	}
	out.LedgerSHA256 = hex.EncodeToString(hash.Sum(nil))
	if problems := validateRExpectancyMetrics(Metrics{Trades: out.Trades, ExpectancyR: out.ExpectancyR, RiskNormalizedTrades: out.Trades}); len(problems) > 0 {
		return RiskReturnSummary{}, fmt.Errorf("derived R metrics exceed supported range: %s", strings.Join(problems, "; "))
	}
	if err := ctx.Err(); err != nil {
		return RiskReturnSummary{}, err
	}
	return out, nil
}

func ValidateRiskReturnSummary(ctx context.Context, stored RiskReturnSummary, samples []RiskAdjustedTrade) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !riskSummaryDecimalBounded(stored.SumR) || !riskSummaryDecimalBounded(stored.NetPnL) {
		return fmt.Errorf("stored risk-return summary numeric bounds exceeded")
	}
	expected, err := SummarizeRiskReturns(ctx, samples)
	if err != nil {
		return err
	}
	if stored.Version != expected.Version || stored.LedgerSHA256 != expected.LedgerSHA256 || stored.Trades != expected.Trades || stored.RoundedTrades != expected.RoundedTrades || !stored.SumR.Equal(expected.SumR) || !stored.NetPnL.Equal(expected.NetPnL) || stored.ExpectancyR != expected.ExpectancyR {
		return fmt.Errorf("risk-return summary differs from captured ledger")
	}
	return nil
}

// MetricsWithRiskReturns derives R rather than accepting a precomputed average.
// It binds the samples to the full trade count and monetary net-PnL total.
func MetricsWithRiskReturns(ctx context.Context, m Metrics, samples []RiskAdjustedTrade) (Metrics, RiskReturnSummary, error) {
	if err := ctx.Err(); err != nil {
		return Metrics{}, RiskReturnSummary{}, err
	}
	if m.Trades != len(samples) || len(m.NetPnL) > 1024 {
		return Metrics{}, RiskReturnSummary{}, fmt.Errorf("risk-return metric count or PnL is invalid")
	}
	s, err := SummarizeRiskReturns(ctx, samples)
	if err != nil {
		return Metrics{}, RiskReturnSummary{}, err
	}
	pnl, present, err := parseGateDecimal("net_pnl", m.NetPnL)
	if err != nil || !riskSummaryDecimalBounded(pnl) || (!present && s.Trades > 0) || !pnl.Equal(s.NetPnL) {
		return Metrics{}, RiskReturnSummary{}, fmt.Errorf("risk-return metrics do not reconcile with monetary PnL")
	}
	if problems := validateRExpectancyMetrics(m); len(problems) > 0 {
		return Metrics{}, RiskReturnSummary{}, fmt.Errorf("existing R evidence is malformed")
	}
	if m.ExpectancyR != "" && (m.ExpectancyR != s.ExpectancyR || m.RiskNormalizedTrades != s.Trades) {
		return Metrics{}, RiskReturnSummary{}, fmt.Errorf("existing R evidence conflicts with captured ledger")
	}
	m.ExpectancyR = s.ExpectancyR
	m.RiskNormalizedTrades = s.Trades
	if err := ctx.Err(); err != nil {
		return Metrics{}, RiskReturnSummary{}, err
	}
	return m, s, nil
}
