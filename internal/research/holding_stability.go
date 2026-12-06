package research

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"
)

const HoldingParameterStabilityVersion = "train-holding-grid-sensitivity-v1"
const HoldingSensitivityDecimalPlaces int32 = 32

type HoldingWindowTraining struct {
	WindowIndex int
	Scores      []HoldingTrainScore
}

type HoldingNeighborSensitivity struct {
	HoldingCandles           int    `json:"holding_candles"`
	DistanceCandles          int    `json:"distance_candles"`
	UnitStep                 bool   `json:"unit_step"`
	Trades                   int    `json:"trades"`
	NetPnL                   string `json:"net_pnl"`
	SampleSufficient         bool   `json:"sample_sufficient"`
	PositiveNetPnL           bool   `json:"positive_net_pnl"`
	RetainedNetPnLPct        string `json:"retained_net_pnl_pct,omitempty"`
	RetainedNetPnLPctRounded bool   `json:"retained_net_pnl_pct_rounded,omitempty"`
}

type HoldingWindowSensitivity struct {
	WindowIndex                int                         `json:"window_index"`
	SelectedHolding            int                         `json:"selected_holding"`
	SelectedTrades             int                         `json:"selected_trades"`
	SelectedNetPnL             string                      `json:"selected_net_pnl,omitempty"`
	SampleSufficientCandidates int                         `json:"sample_sufficient_candidates"`
	EligiblePositiveCandidates int                         `json:"eligible_positive_candidates"`
	Lower                      *HoldingNeighborSensitivity `json:"lower,omitempty"`
	Upper                      *HoldingNeighborSensitivity `json:"upper,omitempty"`
	Assessment                 string                      `json:"assessment"`
}

const (
	HoldingSensitivityNoSelection      = "NO_TRAIN_SELECTION"
	HoldingSensitivityOneSided         = "ONE_SIDED_DECLARED_GRID"
	HoldingSensitivityInsufficient     = "INSUFFICIENT_NEIGHBOR_SAMPLES"
	HoldingSensitivityIsolated         = "ISOLATED_POSITIVE_PEAK_ON_DECLARED_GRID"
	HoldingSensitivityPositiveNeighbor = "HAS_POSITIVE_DECLARED_GRID_NEIGHBOR"
)

type HoldingSelectionUsage struct {
	HoldingCandles  int `json:"holding_candles"`
	SelectedWindows int `json:"selected_windows"`
}

type HoldingParameterStability struct {
	Version                  string                     `json:"version"`
	Windows                  []HoldingWindowSensitivity `json:"windows"`
	Usage                    []HoldingSelectionUsage    `json:"usage"`
	SelectedWindows          int                        `json:"selected_windows"`
	NoSelectionWindows       int                        `json:"no_selection_windows"`
	ConsecutiveSelectedPairs int                        `json:"consecutive_selected_pairs"`
	SelectionChanges         int                        `json:"selection_changes"`
	UnassessedTransitions    int                        `json:"unassessed_transitions"`
	TwoSidedSampledWindows   int                        `json:"two_sided_sampled_windows"`
	UnitStepSampledWindows   int                        `json:"unit_step_sampled_windows"`
	IsolatedPeakWindows      int                        `json:"isolated_peak_windows"`
}

// BuildHoldingParameterStability consumes train scores only. It reports declared
// grid sensitivity, not a stability pass, significance test or trading authority.
// Overlapping train PnL is never added into a fictitious aggregate return.
func BuildHoldingParameterStability(ctx context.Context, plan HoldingWalkForwardPlan, training []HoldingWindowTraining) (HoldingParameterStability, error) {
	if err := ctx.Err(); err != nil {
		return HoldingParameterStability{}, err
	}
	windows, err := HoldingWalkForwardWindows(plan)
	if err != nil {
		return HoldingParameterStability{}, err
	}
	if len(training) != len(windows) {
		return HoldingParameterStability{}, fmt.Errorf("stability evidence must cover every planned train window")
	}
	result := HoldingParameterStability{Version: HoldingParameterStabilityVersion}
	for _, h := range plan.Holdings {
		result.Usage = append(result.Usage, HoldingSelectionUsage{HoldingCandles: h})
	}
	previous := 0
	for i, input := range training {
		if err := ctx.Err(); err != nil {
			return HoldingParameterStability{}, err
		}
		if input.WindowIndex != windows[i].Index {
			return HoldingParameterStability{}, fmt.Errorf("stability train windows must be complete and ordered")
		}
		selected, err := SelectHoldingOnTrain(plan, input.Scores)
		if err != nil {
			return HoldingParameterStability{}, err
		}
		view := HoldingWindowSensitivity{WindowIndex: input.WindowIndex, SelectedHolding: selected, Assessment: HoldingSensitivityNoSelection}
		scores := make(map[int]HoldingTrainScore, len(input.Scores))
		for _, score := range input.Scores {
			scores[score.HoldingCandles] = score
			if score.Trades >= plan.MinTrainTrades {
				view.SampleSufficientCandidates++
				net, err := fixedPointMetricDecimal("train net PnL", score.NetPnL)
				if err != nil {
					return HoldingParameterStability{}, err
				}
				if net.IsPositive() {
					view.EligiblePositiveCandidates++
				}
			}
		}
		if selected == 0 {
			result.NoSelectionWindows++
		} else {
			result.SelectedWindows++
			chosen := scores[selected]
			view.SelectedTrades, view.SelectedNetPnL = chosen.Trades, chosen.NetPnL
			for j, h := range plan.Holdings {
				if h != selected {
					continue
				}
				result.Usage[j].SelectedWindows++
				if j > 0 {
					view.Lower, err = holdingNeighborSensitivity(chosen, scores[plan.Holdings[j-1]], plan.MinTrainTrades)
					if err != nil {
						return HoldingParameterStability{}, err
					}
				}
				if j+1 < len(plan.Holdings) {
					view.Upper, err = holdingNeighborSensitivity(chosen, scores[plan.Holdings[j+1]], plan.MinTrainTrades)
					if err != nil {
						return HoldingParameterStability{}, err
					}
				}
				break
			}
			view.Assessment = HoldingSensitivityOneSided
			if view.Lower != nil && view.Upper != nil {
				view.Assessment = HoldingSensitivityInsufficient
				if view.Lower.SampleSufficient && view.Upper.SampleSufficient {
					result.TwoSidedSampledWindows++
					if view.Lower.UnitStep && view.Upper.UnitStep {
						result.UnitStepSampledWindows++
					}
					view.Assessment = HoldingSensitivityPositiveNeighbor
					if !view.Lower.PositiveNetPnL && !view.Upper.PositiveNetPnL {
						view.Assessment = HoldingSensitivityIsolated
						result.IsolatedPeakWindows++
					}
				}
			}
		}
		if i > 0 {
			if previous != 0 && selected != 0 {
				result.ConsecutiveSelectedPairs++
				if previous != selected {
					result.SelectionChanges++
				}
			} else {
				result.UnassessedTransitions++
			}
		}
		previous = selected
		result.Windows = append(result.Windows, view)
	}
	if err := ctx.Err(); err != nil {
		return HoldingParameterStability{}, err
	}
	return result, nil
}

func holdingNeighborSensitivity(chosen, neighbor HoldingTrainScore, minTrades int) (*HoldingNeighborSensitivity, error) {
	selectedNet, err := fixedPointMetricDecimal("selected train PnL", chosen.NetPnL)
	if err != nil || !selectedNet.IsPositive() {
		return nil, fmt.Errorf("neighbor sensitivity requires positive selected train PnL")
	}
	net, err := fixedPointMetricDecimal("neighbor train PnL", neighbor.NetPnL)
	if err != nil {
		return nil, err
	}
	distance := neighbor.HoldingCandles - chosen.HoldingCandles
	if distance < 0 {
		distance = -distance
	}
	view := &HoldingNeighborSensitivity{HoldingCandles: neighbor.HoldingCandles, DistanceCandles: distance, UnitStep: distance == 1, Trades: neighbor.Trades, NetPnL: neighbor.NetPnL, SampleSufficient: neighbor.Trades >= minTrades, PositiveNetPnL: net.IsPositive()}
	if view.SampleSufficient {
		// Floor signed percentages explicitly; global decimal division settings
		// cannot hide a tiny negative result or round retention upward.
		numerator := net.Mul(decimal.NewFromInt(100))
		q, rem := numerator.QuoRem(selectedNet, HoldingSensitivityDecimalPlaces)
		if !rem.IsZero() && numerator.IsNegative() {
			q = q.Sub(decimal.New(1, -HoldingSensitivityDecimalPlaces))
		}
		view.RetainedNetPnLPct, view.RetainedNetPnLPctRounded = q.String(), !rem.IsZero()
	}
	return view, nil
}
