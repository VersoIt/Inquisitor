package research_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func reviewPlan() research.HoldingWalkForwardPlan {
	p := holdingPlan()
	p.TrainBars, p.TestBars, p.Holdings = 5, 5, []int{1, 2, 3}
	p.End = p.Start.Add(15 * time.Minute)
	return p
}

func reviewPolicy() research.HoldingStabilityPolicy {
	return research.HoldingStabilityPolicy{Version: research.HoldingStabilityPolicyVersion, MinWindows: 2, MinNeighborRetentionPct: "50", MaxSelectionChangeBPS: 0}
}

func reviewStatuses(n int, status research.HoldingReviewStatus) []research.HoldingReviewStatus {
	v := make([]research.HoldingReviewStatus, n)
	for i := range v {
		v[i] = status
	}
	return v
}

func TestHoldingReviewRequiresCompletePredeclaredUnitNeighborhood(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scores []research.HoldingTrainScore
		change func(*research.HoldingWalkForwardPlan, *research.HoldingStabilityPolicy)
		want   research.HoldingReviewStatus
	}{
		{"exact threshold", []research.HoldingTrainScore{{1, 2, "5"}, {2, 2, "10"}, {3, 1, "5"}}, nil, research.HoldingChecksPassed},
		{"one weak neighbor", []research.HoldingTrainScore{{1, 2, "4.9999999999999999999999999999999999999999"}, {2, 2, "10"}, {3, 1, "9"}}, nil, research.HoldingChecksFailed},
		{"isolated peak", []research.HoldingTrainScore{{1, 2, "0"}, {2, 2, "10"}, {3, 1, "-1"}}, nil, research.HoldingChecksFailed},
		{"positive is not enough", []research.HoldingTrainScore{{1, 2, "1"}, {2, 2, "10"}, {3, 1, "1"}}, nil, research.HoldingChecksFailed},
		{"endpoint is incomplete", []research.HoldingTrainScore{{1, 2, "10"}, {2, 2, "9"}, {3, 1, "8"}}, nil, research.HoldingInconclusive},
		{"no train selection", []research.HoldingTrainScore{{1, 2, "0"}, {2, 2, "-1"}, {3, 1, "0"}}, nil, research.HoldingInconclusive},
		{"undersampled neighbor", []research.HoldingTrainScore{{1, 1, "100"}, {2, 2, "10"}, {3, 2, "5"}}, func(p *research.HoldingWalkForwardPlan, _ *research.HoldingStabilityPolicy) { p.MinTrainTrades = 2 }, research.HoldingInconclusive},
		{"sparse neighbors", []research.HoldingTrainScore{{1, 2, "5"}, {3, 2, "10"}, {5, 1, "5"}}, func(p *research.HoldingWalkForwardPlan, _ *research.HoldingStabilityPolicy) {
			p.Holdings = []int{1, 3, 5}
		}, research.HoldingInconclusive},
		{"too few windows", []research.HoldingTrainScore{{1, 2, "5"}, {2, 2, "10"}, {3, 1, "5"}}, func(_ *research.HoldingWalkForwardPlan, p *research.HoldingStabilityPolicy) { p.MinWindows = 3 }, research.HoldingInconclusive},
		{"known failure dominates missing windows", []research.HoldingTrainScore{{1, 2, "0"}, {2, 2, "10"}, {3, 1, "5"}}, func(_ *research.HoldingWalkForwardPlan, p *research.HoldingStabilityPolicy) { p.MinWindows = 3 }, research.HoldingChecksFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, policy := reviewPlan(), reviewPolicy()
			if tc.change != nil {
				tc.change(&p, &policy)
			}
			statuses := reviewStatuses(2, research.HoldingChecksPassed)
			if tc.name == "no train selection" {
				statuses = reviewStatuses(2, research.HoldingInconclusive)
			}
			got, err := research.EvaluateHoldingWalkForwardReview(context.Background(), p, stabilityWindows(p, tc.scores), &policy, statuses)
			if err != nil || got.Status != tc.want || got.Stability == nil || got.Stability.Status != tc.want || got.Version != research.HoldingWalkForwardReviewVersion || got.Stability.Version != research.HoldingStabilityEvaluationVersion {
				t.Fatal(got, err)
			}
		})
	}
}

func TestHoldingReviewUsesExactRawRatiosAndIgnoresGlobalDivisionPrecision(t *testing.T) {
	original := decimal.DivisionPrecision
	defer func() { decimal.DivisionPrecision = original }()
	for _, precision := range []int{0, 2, 16, 50} {
		decimal.DivisionPrecision = precision
		for _, tc := range []struct {
			minimum string
			want    research.HoldingReviewStatus
		}{
			{"33.33333333333333333333333333333333333333", research.HoldingChecksPassed},
			{"33.33333333333333333333333333333333333334", research.HoldingChecksFailed},
		} {
			p, policy := reviewPlan(), reviewPolicy()
			policy.MinNeighborRetentionPct = tc.minimum
			training := stabilityWindows(p, []research.HoldingTrainScore{{1, 2, "1"}, {2, 2, "3"}, {3, 1, "1"}})
			got, err := research.EvaluateHoldingWalkForwardReview(context.Background(), p, training, &policy, reviewStatuses(2, research.HoldingChecksPassed))
			if err != nil || got.Status != tc.want {
				t.Fatal("display/global rounding changed boundary", got, err)
			}
		}
	}
}

func TestHoldingReviewCountsAdjacentChangesExactlyWithoutBridgingGaps(t *testing.T) {
	for _, tc := range []struct {
		selections []int
		bps        int
		want       research.HoldingReviewStatus
	}{
		{[]int{2, 2, 4, 4}, 3333, research.HoldingChecksFailed},
		{[]int{2, 2, 4, 4}, 3334, research.HoldingChecksPassed},
		{[]int{2, 4, 4}, 5000, research.HoldingChecksPassed},
		{[]int{2, 4, 4}, 4999, research.HoldingChecksFailed},
		{[]int{2, 0, 2, 2}, 0, research.HoldingInconclusive},
		{[]int{2, 4, 2, 4}, 10000, research.HoldingChecksPassed},
	} {
		p, policy := reviewPlan(), reviewPolicy()
		p.Holdings = []int{1, 2, 3, 4, 5}
		p.End = p.Start.Add(time.Duration(5+5*len(tc.selections)) * time.Minute)
		policy.MaxSelectionChangeBPS = tc.bps
		var training []research.HoldingWindowTraining
		for i, h := range tc.selections {
			var scores []research.HoldingTrainScore
			for _, candidate := range p.Holdings {
				net := "5"
				if h == 0 {
					net = "0"
				} else if candidate == h {
					net = "10"
				}
				scores = append(scores, research.HoldingTrainScore{HoldingCandles: candidate, Trades: 1, NetPnL: net})
			}
			training = append(training, research.HoldingWindowTraining{WindowIndex: i + 1, Scores: scores})
		}
		statuses := reviewStatuses(len(training), research.HoldingChecksPassed)
		for i, h := range tc.selections {
			if h == 0 {
				statuses[i] = research.HoldingInconclusive
			}
		}
		got, err := research.EvaluateHoldingWalkForwardReview(context.Background(), p, training, &policy, statuses)
		if err != nil || got.Status != tc.want {
			t.Fatal(tc, got, err)
		}
		if tc.want == research.HoldingInconclusive && got.Stability.Checks[1].Status != research.HoldingInconclusive {
			t.Fatal("gap converted to unchanged selection")
		}
	}
}

func TestHoldingReviewDoesNotTurnMissingPolicyOrUncheckedTestsIntoPass(t *testing.T) {
	p, policy := reviewPlan(), reviewPolicy()
	training := stabilityWindows(p, []research.HoldingTrainScore{{1, 2, "5"}, {2, 2, "10"}, {3, 1, "5"}})
	var baseline *research.HoldingStabilityEvaluation
	for _, status := range []research.HoldingReviewStatus{research.HoldingChecksPassed, research.HoldingChecksFailed, research.HoldingInconclusive} {
		got, err := research.EvaluateHoldingWalkForwardReview(context.Background(), p, training, &policy, reviewStatuses(2, status))
		if err != nil || got.Status != status {
			t.Fatal(got, err)
		}
		if baseline == nil {
			baseline = got.Stability
		} else if !reflect.DeepEqual(baseline, got.Stability) {
			t.Fatal("test outcomes leaked into train stability")
		}
		missing, err := research.EvaluateHoldingWalkForwardReview(context.Background(), p, training, nil, reviewStatuses(2, status))
		want := research.HoldingInconclusive
		if status == research.HoldingChecksFailed {
			want = status
		}
		if err != nil || missing.Status != want || missing.Stability != nil || missing.Checks[1].Reason != "holding_stability_policy_missing" {
			t.Fatal(missing, err)
		}
	}
}

func TestHoldingReviewRejectsCorruptEvidenceAndDiscardsCanceledPartialChecks(t *testing.T) {
	p, policy := reviewPlan(), reviewPolicy()
	base := []research.HoldingTrainScore{{1, 2, "5"}, {2, 2, "10"}, {3, 1, "5"}}
	for _, stage := range []string{"scores", "windows", "tests", "status", "policy", "plan", "unselected_test"} {
		t.Run(stage, func(t *testing.T) {
			plan, thresholds := p, policy
			training := stabilityWindows(plan, base)
			statuses := reviewStatuses(2, research.HoldingChecksPassed)
			switch stage {
			case "scores":
				training[1].Scores[0].NetPnL = "NaN"
			case "windows":
				training[1].WindowIndex = 1
			case "tests":
				statuses = statuses[:1]
			case "status":
				statuses[1] = ""
			case "policy":
				thresholds.MinWindows = 0
			case "plan":
				plan.TestBars = 0
			case "unselected_test":
				for i := range training[1].Scores {
					training[1].Scores[i].NetPnL = "0"
				}
			}
			got, err := research.EvaluateHoldingWalkForwardReview(context.Background(), plan, training, &thresholds, statuses)
			if err == nil || !reflect.DeepEqual(got, research.HoldingWalkForwardReview{}) {
				t.Fatal("partial/invalid review escaped", got, err)
			}
		})
	}
	training := stabilityWindows(p, base)
	before, _ := json.Marshal(training)
	for stage := 1; stage <= 8; stage++ {
		ctx, cancel := context.WithCancel(context.Background())
		controlled := &cancelAtRiskCheck{Context: ctx, remaining: stage, cancel: cancel}
		got, err := research.EvaluateHoldingWalkForwardReview(controlled, p, training, &policy, reviewStatuses(2, research.HoldingChecksPassed))
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, research.HoldingWalkForwardReview{}) {
			t.Fatal("canceled checks escaped", stage, got, err)
		}
	}
	after, _ := json.Marshal(training)
	if string(before) != string(after) {
		t.Fatal("review mutated training evidence")
	}
}

func TestHoldingStabilityPolicyJSONRequiresExplicitBoundedFields(t *testing.T) {
	valid := `{"version":"unit-holding-stability-policy-v1","min_windows":2,"min_neighbor_retention_pct":"50","max_selection_change_bps":0}`
	got, err := research.ParseHoldingStabilityPolicy([]byte(valid))
	if err != nil || !reflect.DeepEqual(got, reviewPolicy()) {
		t.Fatal(got, err)
	}
	for _, key := range []string{"version", "min_windows", "min_neighbor_retention_pct", "max_selection_change_bps"} {
		for _, null := range []bool{false, true} {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(valid), &fields); err != nil {
				t.Fatal(err)
			}
			if null {
				fields[key] = json.RawMessage("null")
			} else {
				delete(fields, key)
			}
			raw, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := research.ParseHoldingStabilityPolicy(raw); err == nil {
				t.Fatal("missing/null policy field accepted", key, null)
			}
		}
	}
	for _, raw := range []string{"", `null`, `[]`, `{}`, valid + `{}`, valid + `x`, strings.Replace(valid, `"min_windows":2,`, "", 1), strings.Replace(valid, `"min_windows":2`, `"min_windows":null`, 1), strings.Replace(valid, `"max_selection_change_bps":0`, `"max_selection_change_bps":null`, 1), strings.Replace(valid, `"max_selection_change_bps":0`, `"max_selection_change_bps":0,"max_selection_change_bps":1`, 1), strings.Replace(valid, `"version"`, `"Version"`, 1), strings.Replace(valid, `"min_windows":2`, `"min_windows":2,"enabled":true`, 1), strings.Replace(valid, `"min_windows":2`, `"min_windows":2.0`, 1), strings.Repeat("x", research.MaxHoldingStabilityPolicyBytes+1), string([]byte{0xff})} {
		parsed, err := research.ParseHoldingStabilityPolicy([]byte(raw))
		if err == nil || parsed != (research.HoldingStabilityPolicy{}) {
			t.Fatal("ambiguous policy accepted", err)
		}
	}
	for _, change := range []func(*research.HoldingStabilityPolicy){func(p *research.HoldingStabilityPolicy) { p.Version = "legacy" }, func(p *research.HoldingStabilityPolicy) { p.MinWindows = 1 }, func(p *research.HoldingStabilityPolicy) { p.MinWindows = 101 }, func(p *research.HoldingStabilityPolicy) { p.MaxSelectionChangeBPS = -1 }, func(p *research.HoldingStabilityPolicy) { p.MaxSelectionChangeBPS = 10001 }} {
		policy := reviewPolicy()
		change(&policy)
		if research.ValidateHoldingStabilityPolicy(policy) == nil {
			t.Fatal("unsafe policy bounds accepted")
		}
	}
	for _, value := range []string{"", "0", "-1", "100.0001", "NaN", "1e-10", " 50", strings.Repeat("0", 257), "0." + strings.Repeat("0", 128) + "1"} {
		policy := reviewPolicy()
		policy.MinNeighborRetentionPct = value
		if research.ValidateHoldingStabilityPolicy(policy) == nil {
			t.Fatal("unsafe retention accepted", value)
		}
	}
}
