package research_test

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/research"
)

func holdingPlan() research.HoldingWalkForwardPlan {
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	return research.HoldingWalkForwardPlan{Start: at, End: at.Add(12 * time.Minute), Interval: "1", TrainBars: 4, TestBars: 4, MinTrainTrades: 1, Holdings: []int{1, 2, 4}}
}

func TestHoldingWalkForwardUsesAdjacentTestsAndFixedRollingTrain(t *testing.T) {
	p := holdingPlan()
	before := slices.Clone(p.Holdings)
	windows, err := research.HoldingWalkForwardWindows(p)
	if err != nil || len(windows) != 2 {
		t.Fatal(windows, err)
	}
	for i, w := range windows {
		wantStart := p.Start.Add(time.Duration(i*4) * time.Minute)
		if w.Index != i+1 || !w.TrainStart.Equal(wantStart) || !w.TrainEnd.Equal(wantStart.Add(4*time.Minute)) || !w.TestStart.Equal(w.TrainEnd) || !w.TestEnd.Equal(wantStart.Add(8*time.Minute)) {
			t.Fatal("wrong rolling window", w)
		}
		if i > 0 && !windows[i-1].TestEnd.Equal(w.TestStart) {
			t.Fatal("overlapping or gapped tests")
		}
	}
	if !reflect.DeepEqual(before, p.Holdings) || !windows[1].TestEnd.Equal(p.End) {
		t.Fatal("plan was mutated or tail hidden")
	}
	p.Start, p.End = p.Start.In(time.FixedZone("local", 10800)), p.End.In(time.FixedZone("local", 10800))
	local, err := research.HoldingWalkForwardWindows(p)
	if err != nil || !reflect.DeepEqual(windows, local) {
		t.Fatal("time zone changed window instants", err)
	}
}

func TestHoldingWalkForwardRejectsAmbiguousOrUnboundedPlans(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*research.HoldingWalkForwardPlan)
	}{
		{"empty interval", func(p *research.HoldingWalkForwardPlan) { p.Interval = "" }},
		{"zero start", func(p *research.HoldingWalkForwardPlan) { p.Start = time.Time{} }},
		{"backward", func(p *research.HoldingWalkForwardPlan) { p.End = p.Start }},
		{"unaligned start", func(p *research.HoldingWalkForwardPlan) { p.Start = p.Start.Add(time.Nanosecond) }},
		{"unaligned end", func(p *research.HoldingWalkForwardPlan) { p.End = p.End.Add(time.Second) }},
		{"partial tail", func(p *research.HoldingWalkForwardPlan) { p.End = p.End.Add(time.Minute) }},
		{"single test", func(p *research.HoldingWalkForwardPlan) { p.End = p.End.Add(-4 * time.Minute) }},
		{"zero train", func(p *research.HoldingWalkForwardPlan) { p.TrainBars = 0 }},
		{"negative test", func(p *research.HoldingWalkForwardPlan) { p.TestBars = -1 }},
		{"no minimum sample", func(p *research.HoldingWalkForwardPlan) { p.MinTrainTrades = 0 }},
		{"impossible sample", func(p *research.HoldingWalkForwardPlan) { p.MinTrainTrades = 5 }},
		{"no search", func(p *research.HoldingWalkForwardPlan) { p.Holdings = []int{1} }},
		{"duplicate", func(p *research.HoldingWalkForwardPlan) { p.Holdings = []int{1, 1} }},
		{"unordered", func(p *research.HoldingWalkForwardPlan) { p.Holdings = []int{2, 1} }},
		{"zero holding", func(p *research.HoldingWalkForwardPlan) { p.Holdings = []int{0, 1} }},
		{"holding exceeds window", func(p *research.HoldingWalkForwardPlan) { p.Holdings = []int{1, 5} }},
		{"overflow train", func(p *research.HoldingWalkForwardPlan) { p.TrainBars = math.MaxInt }},
		{"overflow test", func(p *research.HoldingWalkForwardPlan) { p.TestBars = math.MaxInt }},
		{"saturated duration", func(p *research.HoldingWalkForwardPlan) { p.End = p.Start.AddDate(300, 0, 0) }},
		{"bar limit", func(p *research.HoldingWalkForwardPlan) { p.End = p.Start.Add(100001 * time.Minute) }},
		{"window limit", func(p *research.HoldingWalkForwardPlan) { p.End = p.Start.Add(1000 * time.Minute) }},
		{"work limit", func(p *research.HoldingWalkForwardPlan) {
			p.TrainBars, p.TestBars = 60000, 20000
			p.Holdings = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
			p.End = p.Start.Add(100000 * time.Minute)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := holdingPlan()
			tc.change(&p)
			if _, err := research.HoldingWalkForwardWindows(p); err == nil {
				t.Fatal("invalid plan accepted")
			}
		})
	}
}

func TestHoldingSelectionUsesTrainOnlyAndDeterministicTies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scores   []research.HoldingTrainScore
		selected int
	}{
		{"highest net", []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "3"}, {4, 1, "2"}}, 2},
		{"ties prefer smaller holding", []research.HoldingTrainScore{{1, 4, "3"}, {2, 2, "3"}, {4, 1, "2"}}, 1},
		{"precise near tie", []research.HoldingTrainScore{{1, 4, "3"}, {2, 2, "3.00000000000000000000000000000001"}, {4, 1, "2"}}, 2},
		{"zero and losses cannot select", []research.HoldingTrainScore{{1, 4, "-1"}, {2, 2, "0"}, {4, 1, "-2"}}, 0},
		{"empty candidate cannot outrank", []research.HoldingTrainScore{{1, 0, "0"}, {2, 2, "3"}, {4, 1, "2"}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				scores := slices.Clone(tc.scores)
				if reverse {
					slices.Reverse(scores)
				}
				got, err := research.SelectHoldingOnTrain(holdingPlan(), scores)
				if err != nil || got != tc.selected {
					t.Fatal(got, err)
				}
			}
		})
	}
}

func TestHoldingSelectionRejectsIncompleteOrInventedScores(t *testing.T) {
	for _, scores := range [][]research.HoldingTrainScore{
		{{1, 4, "1"}},
		{{1, 4, "1"}, {2, 2, "3"}, {2, 1, "2"}},
		{{1, 4, "1"}, {2, 2, "3"}, {3, 1, "2"}},
		{{1, 4, "NaN"}, {2, 2, "3"}, {4, 1, "2"}},
		{{1, 4, "1e2147483647"}, {2, 2, "3"}, {4, 1, "2"}},
		{{1, 0, "1"}, {2, 2, "3"}, {4, 1, "2"}},
		{{1, 5, "1"}, {2, 2, "3"}, {4, 1, "2"}},
		{{1, -1, "1"}, {2, 2, "3"}, {4, 1, "2"}},
	} {
		if _, err := research.SelectHoldingOnTrain(holdingPlan(), scores); err == nil {
			t.Fatal("invalid scores accepted")
		}
	}
	p := holdingPlan()
	p.MinTrainTrades = 3
	got, err := research.SelectHoldingOnTrain(p, []research.HoldingTrainScore{{1, 4, "1"}, {2, 2, "1000"}, {4, 1, "9999"}})
	if err != nil || got != 1 {
		t.Fatal("insufficient sample selected", got, err)
	}
}
