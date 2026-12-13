package research_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/research"
)

func TestHoldingScreenBudgetsDeclaredUniverseBeforeReplay(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name           string
		symbols, train int
		interval       string
		want           int64
	}{
		{"exact budget", 4, 2050, "1", 2000000},
		{"over budget", 5, 2050, "1", 0},
		{"maximum markets", 256, 2, "1", 1280000},
		{"too many markets", 257, 2, "1", 0},
		{"empty", 0, 2, "1", 0},
		{"undeclared interval", 1, 2, "5", 0},
		{"duplicate market", 2, 2, "1", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := 900
			if tc.train == 2 {
				test = 46
			}
			end := start.Add(time.Duration(tc.train+100*test) * time.Minute)
			symbols := make([]string, tc.symbols)
			for i := range symbols {
				symbols[i] = fmt.Sprintf("AAA%dUSDT", i)
			}
			if tc.name == "duplicate market" {
				symbols[1] = symbols[0]
			}
			run := research.Run{RunID: "screen_run_1", HypothesisName: "example", HypothesisVersion: "v1", HypothesisContentSHA256: strings.Repeat("a", 64), Exchange: "bybit", Category: "linear", Status: research.StatusPlanned, WindowStart: start, WindowEnd: end, PlannedAt: end, Symbols: symbols, Intervals: []string{"1"}}
			plan := research.HoldingWalkForwardPlan{Start: start, End: end, Interval: tc.interval, TrainBars: tc.train, TestBars: test, MinTrainTrades: 1, Holdings: []int{1, 2}}
			got, err := research.HoldingScreenWork(run, plan)
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatal(got, err)
			}
		})
	}
}
