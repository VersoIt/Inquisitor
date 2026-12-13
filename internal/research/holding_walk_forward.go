package research

import (
	"fmt"
	"slices"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/shopspring/decimal"
)

const HoldingWalkForwardVersion = "train-net-holding-walk-forward-v1"
const MaxHoldingWalkForwardBars = 100000
const MaxHoldingWalkForwardWindows = 100
const MaxHoldingWalkForwardCandidates = 16
const MaxHoldingWalkForwardWork = 1000000
const MaxHoldingScreenWorkers = 8
const MaxHoldingScreenSymbols = 256
const MaxHoldingScreenWork = 2000000

type HoldingWalkForwardPlan struct {
	Start, End                          time.Time
	Interval                            string
	TrainBars, TestBars, MinTrainTrades int
	Holdings                            []int
}

type TrainTestWindow struct {
	Index                                    int
	TrainStart, TrainEnd, TestStart, TestEnd time.Time
}

// HoldingWalkForwardWindows uses fixed-width rolling train windows and adjacent,
// non-overlapping test windows. Partial final windows are rejected, not hidden.
func HoldingWalkForwardWindows(p HoldingWalkForwardPlan) ([]TrainTestWindow, error) {
	duration, err := marketdata.IntervalDuration(p.Interval)
	if err != nil {
		return nil, err
	}
	if p.Start.IsZero() || p.End.IsZero() || !p.Start.Before(p.End) || !p.Start.Equal(p.Start.UTC().Truncate(duration)) || !p.End.Equal(p.End.UTC().Truncate(duration)) {
		return nil, fmt.Errorf("walk-forward requires nonempty interval-aligned windows")
	}
	span := p.End.Sub(p.Start)
	if !p.Start.Add(span).Equal(p.End) || span%duration != 0 {
		return nil, fmt.Errorf("walk-forward window duration is outside supported bounds")
	}
	bars := int64(span / duration)
	if bars > MaxHoldingWalkForwardBars || p.TrainBars < 1 || p.TestBars < 1 || p.TrainBars > MaxHoldingWalkForwardBars || p.TestBars > MaxHoldingWalkForwardBars || p.MinTrainTrades < 1 || p.MinTrainTrades > p.TrainBars {
		return nil, fmt.Errorf("walk-forward bar/sample bounds are invalid")
	}
	if len(p.Holdings) < 2 || len(p.Holdings) > MaxHoldingWalkForwardCandidates {
		return nil, fmt.Errorf("walk-forward requires 2-16 predeclared holding candidates")
	}
	previous := 0
	for _, h := range p.Holdings {
		if h <= previous || h > p.TrainBars || h > p.TestBars {
			return nil, fmt.Errorf("holding candidates must be sorted, unique and fit train/test windows")
		}
		previous = h
	}
	remaining := bars - int64(p.TrainBars)
	if remaining < 2*int64(p.TestBars) || remaining%int64(p.TestBars) != 0 {
		return nil, fmt.Errorf("walk-forward requires at least two complete test windows")
	}
	n := remaining / int64(p.TestBars)
	work := holdingWork(p, n)
	if n > MaxHoldingWalkForwardWindows || work > MaxHoldingWalkForwardWork {
		return nil, fmt.Errorf("walk-forward window/work limit exceeded")
	}
	windows := make([]TrainTestWindow, int(n))
	for i := range windows {
		start := p.Start.Add(time.Duration(i*p.TestBars) * duration)
		end := start.Add(time.Duration(p.TrainBars) * duration)
		windows[i] = TrainTestWindow{Index: i + 1, TrainStart: start.UTC(), TrainEnd: end.UTC(), TestStart: end.UTC(), TestEnd: end.Add(time.Duration(p.TestBars) * duration).UTC()}
	}
	return windows, nil
}

func holdingWork(p HoldingWalkForwardPlan, windows int64) int64 {
	return windows * (int64(p.TrainBars)*int64(len(p.Holdings)) + int64(p.TestBars))
}

// HoldingScreenWork budgets every train candidate and a full test even when
// later selection skips that test. The complete declared universe must fit.
func HoldingScreenWork(run Run, p HoldingWalkForwardPlan) (int64, error) {
	if len(run.Symbols) > MaxHoldingScreenSymbols {
		return 0, fmt.Errorf("holding screen exceeds %d symbols", MaxHoldingScreenSymbols)
	}
	if err := ValidateRun(run); err != nil {
		return 0, err
	}
	if !p.Start.Equal(run.WindowStart) || !p.End.Equal(run.WindowEnd) || !slices.Contains(run.Intervals, p.Interval) {
		return 0, fmt.Errorf("holding screen must use a declared interval and the entire run window")
	}
	windows, err := HoldingWalkForwardWindows(p)
	if err != nil {
		return 0, err
	}
	work := holdingWork(p, int64(len(windows))) * int64(len(run.Symbols))
	if work > MaxHoldingScreenWork {
		return 0, fmt.Errorf("holding screen requires %d bar evaluations, limit %d", work, MaxHoldingScreenWork)
	}
	return work, nil
}

type HoldingTrainScore struct {
	HoldingCandles int
	Trades         int
	NetPnL         string
}

// SelectHoldingOnTrain accepts train statistics only. Equal net PnL selects the
// smaller holding horizon, regardless of iteration order. Zero means no eligible
// candidate: insufficient or nonpositive train outcomes must not trigger testing.
func SelectHoldingOnTrain(p HoldingWalkForwardPlan, scores []HoldingTrainScore) (int, error) {
	if _, err := HoldingWalkForwardWindows(p); err != nil {
		return 0, err
	}
	if len(scores) != len(p.Holdings) {
		return 0, fmt.Errorf("train scores must cover every predeclared candidate")
	}
	seen := make(map[int]bool, len(scores))
	selected := 0
	bestScore := decimal.Zero
	for _, s := range scores {
		allowed := false
		for _, h := range p.Holdings {
			allowed = allowed || s.HoldingCandles == h
		}
		if !allowed || seen[s.HoldingCandles] || s.Trades < 0 || s.Trades > p.TrainBars {
			return 0, fmt.Errorf("train score identity/count is invalid")
		}
		seen[s.HoldingCandles] = true
		net, err := fixedPointMetricDecimal("train net PnL", s.NetPnL)
		if err != nil || s.Trades == 0 && !net.IsZero() {
			return 0, fmt.Errorf("train monetary score is invalid")
		}
		if s.Trades < p.MinTrainTrades || !net.IsPositive() {
			continue
		}
		if selected != 0 {
			if net.LessThan(bestScore) || net.Equal(bestScore) && s.HoldingCandles > selected {
				continue
			}
		}
		selected, bestScore = s.HoldingCandles, net
	}
	return selected, nil
}
