package research

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

const HoldingStabilityPolicyVersion = "unit-holding-stability-policy-v1"
const HoldingStabilityEvaluationVersion = "unit-holding-stability-evaluation-v1"
const HoldingWalkForwardReviewVersion = "holding-grid-review-v1"
const MaxHoldingStabilityPolicyBytes = 8192

type HoldingReviewStatus string

const (
	HoldingChecksPassed HoldingReviewStatus = "CHECKS_PASSED"
	HoldingChecksFailed HoldingReviewStatus = "CHECKS_FAILED"
	HoldingInconclusive HoldingReviewStatus = "INCONCLUSIVE"
)

type HoldingStabilityPolicy struct {
	Version                 string `json:"version"`
	MinWindows              int    `json:"min_windows"`
	MinNeighborRetentionPct string `json:"min_neighbor_retention_pct"`
	MaxSelectionChangeBPS   int    `json:"max_selection_change_bps"`
}

func ValidateHoldingStabilityPolicy(p HoldingStabilityPolicy) error {
	if p.Version != HoldingStabilityPolicyVersion || p.MinWindows < 2 || p.MinWindows > MaxHoldingWalkForwardWindows || p.MaxSelectionChangeBPS < 0 || p.MaxSelectionChangeBPS > 10000 {
		return fmt.Errorf("invalid holding stability policy version/window/change bounds")
	}
	n, err := fixedPointMetricDecimal("minimum neighbor retention", p.MinNeighborRetentionPct)
	if err != nil || len(p.MinNeighborRetentionPct) > 256 || n.Exponent() < -128 || !n.IsPositive() || n.GreaterThan(decimal.NewFromInt(100)) {
		return fmt.Errorf("minimum neighbor retention must be fixed-point in (0,100], with at most 128 fractional places")
	}
	return nil
}

// ParseHoldingStabilityPolicy requires every canonical field, including an
// explicitly declared zero change allowance. Duplicates/unknown/null fields fail.
func ParseHoldingStabilityPolicy(raw []byte) (HoldingStabilityPolicy, error) {
	if len(raw) == 0 || len(raw) > MaxHoldingStabilityPolicyBytes || !utf8.Valid(raw) {
		return HoldingStabilityPolicy{}, fmt.Errorf("stability policy requires bounded UTF-8 JSON")
	}
	var p HoldingStabilityPolicy
	targets := map[string]any{"version": &p.Version, "min_windows": &p.MinWindows, "min_neighbor_retention_pct": &p.MinNeighborRetentionPct, "max_selection_change_bps": &p.MaxSelectionChangeBPS}
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return HoldingStabilityPolicy{}, fmt.Errorf("stability policy must be a JSON object")
	}
	seen := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return HoldingStabilityPolicy{}, err
		}
		name, ok := key.(string)
		if !ok || targets[name] == nil || seen[name] {
			return HoldingStabilityPolicy{}, fmt.Errorf("unknown or duplicate stability policy field")
		}
		seen[name] = true
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return HoldingStabilityPolicy{}, err
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return HoldingStabilityPolicy{}, fmt.Errorf("stability policy fields cannot be null")
		}
		if err := json.Unmarshal(value, targets[name]); err != nil {
			return HoldingStabilityPolicy{}, err
		}
	}
	if _, err := d.Token(); err != nil {
		return HoldingStabilityPolicy{}, err
	}
	if len(seen) != len(targets) {
		return HoldingStabilityPolicy{}, fmt.Errorf("all stability policy fields must be explicit")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return HoldingStabilityPolicy{}, fmt.Errorf("trailing stability policy data")
	}
	if err := ValidateHoldingStabilityPolicy(p); err != nil {
		return HoldingStabilityPolicy{}, err
	}
	return p, nil
}

type HoldingReviewCheck struct {
	Name      string              `json:"name"`
	Status    HoldingReviewStatus `json:"status"`
	Observed  string              `json:"observed,omitempty"`
	Threshold string              `json:"threshold,omitempty"`
	Reason    string              `json:"reason,omitempty"`
}

type HoldingStabilityWindowCheck struct {
	WindowIndex int                  `json:"window_index"`
	Status      HoldingReviewStatus  `json:"status"`
	Checks      []HoldingReviewCheck `json:"checks"`
}

type HoldingStabilityEvaluation struct {
	Version string                        `json:"version"`
	Policy  HoldingStabilityPolicy        `json:"policy"`
	Status  HoldingReviewStatus           `json:"status"`
	Checks  []HoldingReviewCheck          `json:"checks"`
	Windows []HoldingStabilityWindowCheck `json:"windows"`
}

type HoldingWalkForwardReview struct {
	Version   string                      `json:"version"`
	Status    HoldingReviewStatus         `json:"status"`
	Checks    []HoldingReviewCheck        `json:"checks"`
	Stability *HoldingStabilityEvaluation `json:"stability,omitempty"`
}

// EvaluateHoldingWalkForwardReview recomputes train evidence instead of trusting
// exported sensitivity fields. Test statuses never enter train-neighbor checks.
// This scoped review cannot replace persisted approval or full validation.
func EvaluateHoldingWalkForwardReview(ctx context.Context, plan HoldingWalkForwardPlan, training []HoldingWindowTraining, policy *HoldingStabilityPolicy, testStatuses []HoldingReviewStatus) (HoldingWalkForwardReview, error) {
	if err := ctx.Err(); err != nil {
		return HoldingWalkForwardReview{}, err
	}
	if policy != nil {
		if err := ValidateHoldingStabilityPolicy(*policy); err != nil {
			return HoldingWalkForwardReview{}, err
		}
	}
	sensitivity, err := BuildHoldingParameterStability(ctx, plan, training)
	if err != nil {
		return HoldingWalkForwardReview{}, err
	}
	if len(testStatuses) != len(sensitivity.Windows) {
		return HoldingWalkForwardReview{}, fmt.Errorf("review must cover every planned test window")
	}
	for i, status := range testStatuses {
		if status != HoldingChecksPassed && status != HoldingChecksFailed && status != HoldingInconclusive {
			return HoldingWalkForwardReview{}, fmt.Errorf("invalid test review status")
		}
		if sensitivity.Windows[i].SelectedHolding == 0 && status != HoldingInconclusive {
			return HoldingWalkForwardReview{}, fmt.Errorf("test cannot be checked without a train selection")
		}
	}
	testStatus := combineHoldingStatuses(testStatuses...)
	result := HoldingWalkForwardReview{Version: HoldingWalkForwardReviewVersion, Checks: []HoldingReviewCheck{{Name: "all_test_windows", Status: testStatus, Reason: holdingCheckReason(testStatus, "test_windows_failed", "test_windows_unchecked_or_missing")}}}
	stabilityStatus := HoldingInconclusive
	if policy != nil {
		evaluation, err := evaluateHoldingStability(ctx, sensitivity, *policy)
		if err != nil {
			return HoldingWalkForwardReview{}, err
		}
		result.Stability, stabilityStatus = &evaluation, evaluation.Status
	}
	reason := holdingCheckReason(stabilityStatus, "holding_stability_checks_failed", "holding_stability_evidence_incomplete")
	if policy == nil {
		reason = "holding_stability_policy_missing"
	}
	result.Checks = append(result.Checks, HoldingReviewCheck{Name: "holding_stability", Status: stabilityStatus, Reason: reason})
	result.Status = combineHoldingStatuses(testStatus, stabilityStatus)
	if err := ctx.Err(); err != nil {
		return HoldingWalkForwardReview{}, err
	}
	return result, nil
}

func evaluateHoldingStability(ctx context.Context, s HoldingParameterStability, p HoldingStabilityPolicy) (HoldingStabilityEvaluation, error) {
	result := HoldingStabilityEvaluation{Version: HoldingStabilityEvaluationVersion, Policy: p}
	windowCount := HoldingChecksPassed
	if len(s.Windows) < p.MinWindows {
		windowCount = HoldingInconclusive
	}
	result.Checks = append(result.Checks, HoldingReviewCheck{Name: "minimum_windows", Status: windowCount, Observed: strconv.Itoa(len(s.Windows)), Threshold: ">=" + strconv.Itoa(p.MinWindows), Reason: holdingCheckReason(windowCount, "", "insufficient_windows")})
	changes := HoldingInconclusive
	if s.UnassessedTransitions == 0 && s.ConsecutiveSelectedPairs == len(s.Windows)-1 {
		changes = HoldingChecksPassed
		if s.SelectionChanges*10000 > p.MaxSelectionChangeBPS*s.ConsecutiveSelectedPairs {
			changes = HoldingChecksFailed
		}
	}
	result.Checks = append(result.Checks, HoldingReviewCheck{Name: "selection_change_rate", Status: changes, Observed: fmt.Sprintf("%d/%d", s.SelectionChanges, s.ConsecutiveSelectedPairs), Threshold: fmt.Sprintf("<=%d/10000", p.MaxSelectionChangeBPS), Reason: holdingCheckReason(changes, "selection_changes_exceed_policy", "selection_transitions_incomplete")})
	statuses := []HoldingReviewStatus{windowCount, changes}
	minimum, err := fixedPointMetricDecimal("minimum neighbor retention", p.MinNeighborRetentionPct)
	if err != nil {
		return HoldingStabilityEvaluation{}, err
	}
	for _, w := range s.Windows {
		if err := ctx.Err(); err != nil {
			return HoldingStabilityEvaluation{}, err
		}
		view := HoldingStabilityWindowCheck{WindowIndex: w.WindowIndex}
		complete := w.SelectedHolding != 0 && w.Lower != nil && w.Upper != nil && w.Lower.UnitStep && w.Upper.UnitStep && w.Lower.SampleSufficient && w.Upper.SampleSufficient
		readiness := HoldingInconclusive
		if complete {
			readiness = HoldingChecksPassed
		}
		view.Checks = append(view.Checks, HoldingReviewCheck{Name: "sampled_unit_neighbors", Status: readiness, Reason: holdingCheckReason(readiness, "", "selected_holding_requires_both_sampled_unit_neighbors")})
		windowStatuses := []HoldingReviewStatus{readiness}
		if complete {
			selected, err := fixedPointMetricDecimal("selected net PnL", w.SelectedNetPnL)
			if err != nil {
				return HoldingStabilityEvaluation{}, err
			}
			for i, neighbor := range []*HoldingNeighborSensitivity{w.Lower, w.Upper} {
				net, err := fixedPointMetricDecimal("neighbor net PnL", neighbor.NetPnL)
				if err != nil {
					return HoldingStabilityEvaluation{}, err
				}
				status := HoldingChecksPassed
				// Use raw exact products, not rounded display ratios or global Div precision.
				if net.Mul(decimal.NewFromInt(100)).LessThan(selected.Mul(minimum)) {
					status = HoldingChecksFailed
				}
				name := []string{"lower_neighbor_retention", "upper_neighbor_retention"}[i]
				view.Checks = append(view.Checks, HoldingReviewCheck{Name: name, Status: status, Observed: net.String() + "*100/" + selected.String(), Threshold: ">=" + minimum.String() + "%", Reason: holdingCheckReason(status, name+"_below_policy", "")})
				windowStatuses = append(windowStatuses, status)
			}
		}
		view.Status = combineHoldingStatuses(windowStatuses...)
		result.Windows = append(result.Windows, view)
		statuses = append(statuses, view.Status)
	}
	result.Status = combineHoldingStatuses(statuses...)
	return result, nil
}

func combineHoldingStatuses(statuses ...HoldingReviewStatus) HoldingReviewStatus {
	result := HoldingChecksPassed
	for _, status := range statuses {
		if status == HoldingChecksFailed {
			return HoldingChecksFailed
		}
		if status != HoldingChecksPassed {
			result = HoldingInconclusive
		}
	}
	return result
}

func holdingCheckReason(status HoldingReviewStatus, failed, incomplete string) string {
	if status == HoldingChecksFailed {
		return failed
	}
	if status == HoldingInconclusive {
		return incomplete
	}
	return ""
}
