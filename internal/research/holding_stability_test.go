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

	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func stabilityWindows(p research.HoldingWalkForwardPlan, scores []research.HoldingTrainScore) []research.HoldingWindowTraining {
	windows, err := research.HoldingWalkForwardWindows(p)
	if err != nil {
		panic(err)
	}
	result := make([]research.HoldingWindowTraining, len(windows))
	for i, w := range windows {
		result[i] = research.HoldingWindowTraining{WindowIndex: w.Index, Scores: slices.Clone(scores)}
	}
	return result
}

func TestHoldingSensitivityClassifiesTrainGridWithoutInventingStability(t *testing.T) {
	for _, tc := range []struct {
		name               string
		scores             []research.HoldingTrainScore
		minTrades          int
		assessment         string
		selected, eligible int
		lowerPct, upperPct string
	}{
		{"isolated positive peak", []research.HoldingTrainScore{{1, 4, "0"}, {2, 2, "10"}, {4, 1, "-1"}}, 1, research.HoldingSensitivityIsolated, 2, 1, "0", "-10"},
		{"positive neighbors", []research.HoldingTrainScore{{1, 4, "8"}, {2, 2, "10"}, {4, 1, "9"}}, 1, research.HoldingSensitivityPositiveNeighbor, 2, 3, "80", "90"},
		{"zero neighbors", []research.HoldingTrainScore{{1, 4, "0"}, {2, 2, "10"}, {4, 1, "0"}}, 1, research.HoldingSensitivityIsolated, 2, 1, "0", "0"},
		{"insufficient neighbor not a loss", []research.HoldingTrainScore{{1, 1, "1000"}, {2, 2, "10"}, {4, 2, "9"}}, 2, research.HoldingSensitivityInsufficient, 2, 2, "", "90"},
		{"tie selects smaller endpoint", []research.HoldingTrainScore{{1, 4, "10"}, {2, 2, "10"}, {4, 1, "5"}}, 1, research.HoldingSensitivityOneSided, 1, 3, "", "100"},
		{"upper endpoint is one-sided", []research.HoldingTrainScore{{1, 4, "0"}, {2, 2, "1"}, {4, 1, "10"}}, 1, research.HoldingSensitivityOneSided, 4, 2, "10", ""},
		{"no eligible train candidate", []research.HoldingTrainScore{{1, 4, "-1"}, {2, 2, "0"}, {4, 1, "-2"}}, 1, research.HoldingSensitivityNoSelection, 0, 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := holdingPlan()
			p.MinTrainTrades = tc.minTrades
			got, err := research.BuildHoldingParameterStability(context.Background(), p, stabilityWindows(p, tc.scores))
			if err != nil {
				t.Fatal(err)
			}
			if got.Version != research.HoldingParameterStabilityVersion || len(got.Windows) != 2 {
				t.Fatal(got)
			}
			for _, w := range got.Windows {
				if w.SelectedHolding != tc.selected || w.Assessment != tc.assessment || w.EligiblePositiveCandidates != tc.eligible {
					t.Fatal("wrong train sensitivity", w)
				}
				lower, upper := "", ""
				if w.Lower != nil {
					lower = w.Lower.RetainedNetPnLPct
				}
				if w.Upper != nil {
					upper = w.Upper.RetainedNetPnLPct
				}
				if lower != tc.lowerPct || upper != tc.upperPct {
					t.Fatal("wrong exact retention", w)
				}
			}
			if (got.IsolatedPeakWindows == 2) != (tc.assessment == research.HoldingSensitivityIsolated) {
				t.Fatal("isolated-window count", got)
			}
			usage := 0
			for _, u := range got.Usage {
				usage += u.SelectedWindows
			}
			if usage != got.SelectedWindows || got.SelectedWindows+got.NoSelectionWindows != 2 {
				t.Fatal("unbalanced selection counts")
			}
		})
	}
}

func TestHoldingSensitivityReportsSparseGridDistancesAndUnitSteps(t *testing.T) {
	for _, dense := range []bool{false, true} {
		p := holdingPlan()
		p.TrainBars, p.TestBars = 100, 100
		p.End = p.Start.Add(300 * time.Minute)
		p.Holdings = []int{1, 10, 100}
		if dense {
			p.Holdings = []int{9, 10, 11}
		}
		scores := []research.HoldingTrainScore{{p.Holdings[0], 10, "8"}, {10, 10, "10"}, {p.Holdings[2], 1, "9"}}
		got, err := research.BuildHoldingParameterStability(context.Background(), p, stabilityWindows(p, scores))
		if err != nil {
			t.Fatal(err)
		}
		if got.TwoSidedSampledWindows != 2 || (got.UnitStepSampledWindows == 2) != dense {
			t.Fatal("sparse grid called a unit-step neighborhood", got)
		}
		for _, w := range got.Windows {
			if w.Lower.DistanceCandles != 10-p.Holdings[0] || w.Upper.DistanceCandles != p.Holdings[2]-10 || w.Lower.UnitStep != dense || w.Upper.UnitStep != dense {
				t.Fatal("neighbor distances hidden", w)
			}
		}
	}
}

func TestHoldingSensitivityFloorsSignedRatiosWithoutChangingProfitSigns(t *testing.T) {
	original := decimal.DivisionPrecision
	defer func() { decimal.DivisionPrecision = original }()
	for _, precision := range []int{0, 2, 16, 50} {
		decimal.DivisionPrecision = precision
		p := holdingPlan()
		scores := []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "3"}, {4, 1, "-1"}}
		got, err := research.BuildHoldingParameterStability(context.Background(), p, stabilityWindows(p, scores))
		if err != nil {
			t.Fatal(err)
		}
		w := got.Windows[0]
		if w.Lower.RetainedNetPnLPct != "33.33333333333333333333333333333333" || w.Upper.RetainedNetPnLPct != "-33.33333333333333333333333333333334" || !w.Lower.RetainedNetPnLPctRounded || !w.Upper.RetainedNetPnLPctRounded {
			t.Fatal("global precision changed ratios", w)
		}
	}
	p := holdingPlan()
	tiny := "0." + strings.Repeat("0", 60) + "1"
	scores := []research.HoldingTrainScore{{1, 4, tiny}, {2, 2, "10"}, {4, 1, "-" + tiny}}
	got, err := research.BuildHoldingParameterStability(context.Background(), p, stabilityWindows(p, scores))
	if err != nil {
		t.Fatal(err)
	}
	w := got.Windows[0]
	if w.Assessment != research.HoldingSensitivityPositiveNeighbor || !w.Lower.PositiveNetPnL || w.Upper.PositiveNetPnL || w.Lower.RetainedNetPnLPct != "0" || w.Upper.RetainedNetPnLPct != "-0.00000000000000000000000000000001" || !w.Lower.RetainedNetPnLPctRounded {
		t.Fatal("rounded ratios replaced exact signs", w)
	}
}

func TestHoldingStabilityDoesNotInventTransitionsAcrossSkippedWindows(t *testing.T) {
	for _, tc := range []struct {
		selections           []int
		pairs, changes, gaps int
	}{
		{[]int{1, 2, 0, 4}, 1, 1, 2},
		{[]int{1, 1, 1, 1}, 3, 0, 0},
		{[]int{1, 2, 1, 2}, 3, 3, 0},
		{[]int{0, 0, 0, 0}, 0, 0, 3},
		{[]int{2, 0, 2, 2}, 1, 0, 2},
	} {
		p := holdingPlan()
		p.End = p.Start.Add(20 * time.Minute)
		var input []research.HoldingWindowTraining
		for i, h := range tc.selections {
			scores := []research.HoldingTrainScore{{1, 4, "0"}, {2, 2, "0"}, {4, 1, "0"}}
			for j := range scores {
				if scores[j].HoldingCandles == h {
					scores[j].NetPnL = "10"
				}
			}
			input = append(input, research.HoldingWindowTraining{WindowIndex: i + 1, Scores: scores})
		}
		got, err := research.BuildHoldingParameterStability(context.Background(), p, input)
		if err != nil || got.ConsecutiveSelectedPairs != tc.pairs || got.SelectionChanges != tc.changes || got.UnassessedTransitions != tc.gaps {
			t.Fatal("wrong adjacent-window transitions", got, err)
		}
		if got.ConsecutiveSelectedPairs+got.UnassessedTransitions != len(tc.selections)-1 {
			t.Fatal("unbalanced transitions")
		}
	}
}

func TestHoldingStabilityRejectsIncompleteOrCorruptTrainEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.HoldingWalkForwardPlan, *[]research.HoldingWindowTraining)
	}{
		{"missing window", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) { *v = (*v)[:1] }},
		{"extra window", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			*v = append(*v, (*v)[0])
		}},
		{"duplicate window", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) { (*v)[1].WindowIndex = 1 }},
		{"unordered windows", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) { slices.Reverse(*v) }},
		{"missing candidate", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores = (*v)[1].Scores[:2]
		}},
		{"duplicate candidate", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[2].HoldingCandles = 2
		}},
		{"wrong candidate", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[2].HoldingCandles = 3
		}},
		{"NaN", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[0].NetPnL = "NaN"
		}},
		{"exponent", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[0].NetPnL = "1e2147483647"
		}},
		{"too long", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[0].NetPnL = strings.Repeat("1", 1025)
		}},
		{"count overflow", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[0].Trades = math.MaxInt
		}},
		{"phantom money", func(_ *research.HoldingWalkForwardPlan, v *[]research.HoldingWindowTraining) {
			(*v)[1].Scores[0].Trades = 0
		}},
		{"invalid plan", func(p *research.HoldingWalkForwardPlan, _ *[]research.HoldingWindowTraining) { p.TrainBars = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := holdingPlan()
			input := stabilityWindows(p, []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "3"}, {4, 1, "2"}})
			tc.change(&p, &input)
			got, err := research.BuildHoldingParameterStability(context.Background(), p, input)
			if err == nil || !reflect.DeepEqual(got, research.HoldingParameterStability{}) {
				t.Fatal("partial or invalid sensitivity escaped", got, err)
			}
		})
	}
}

func TestHoldingStabilityIsOrderIndependentOwnsDataAndDiscardsCanceledWork(t *testing.T) {
	p := holdingPlan()
	input := stabilityWindows(p, []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "3"}, {4, 1, "2"}})
	before, _ := json.Marshal(input)
	got, err := research.BuildHoldingParameterStability(context.Background(), p, input)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("source scores mutated")
	}
	for i := range input {
		slices.Reverse(input[i].Scores)
	}
	reversed, err := research.BuildHoldingParameterStability(context.Background(), p, input)
	if err != nil || !reflect.DeepEqual(got, reversed) {
		t.Fatal("score order changed report", err)
	}
	input[0].Scores[0].NetPnL = "999"
	if got.Windows[0].Upper.NetPnL != "2" {
		t.Fatal("report aliases caller data")
	}
	for _, stage := range []int{1, 2, 3, 4} {
		ctx, cancel := context.WithCancel(context.Background())
		controlled := &cancelAtRiskCheck{Context: ctx, remaining: stage, cancel: cancel}
		partial, err := research.BuildHoldingParameterStability(controlled, p, stabilityWindows(p, []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "3"}, {4, 1, "2"}}))
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(partial, research.HoldingParameterStability{}) {
			t.Fatal("canceled report escaped", err)
		}
	}
}
