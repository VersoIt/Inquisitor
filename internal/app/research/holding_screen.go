package research

import (
	"context"
	"fmt"
	"slices"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	domain "github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/errgroup"
)

const HoldingScreenVersion = "multi-market-holding-screen-v1"

// HoldingScreen is a compact census, not a portfolio or an approval artifact.
// Never persist the per-market scoped projections as original source runs.
type HoldingScreen struct {
	Version                                           string
	SourceSnapshot                                    *domain.SourceReadSnapshot
	SourceRun                                         domain.Run
	Settings                                          HoldingWalkForwardRequest
	AppliedTestGates                                  domain.ResultGatePolicy
	Plan                                              domain.HoldingWalkForwardPlan
	SettingsSHA256                                    string
	MaxBarEvaluations                                 int64
	Markets                                           []HoldingScreenMarket
	PassedMarkets, FailedMarkets, InconclusiveMarkets int
	PaperTradingAllowed, LiveTradingAllowed           bool
	Limitations                                       []string
}

type HoldingScreenMarket struct {
	Symbol, CandleSHA256                                           string
	Review                                                         domain.HoldingReviewStatus
	Stability                                                      domain.HoldingReviewStatus
	PassedWindows, FailedWindows, SkippedWindows, UncheckedWindows int
	TestTrades                                                     int
	TestNetPnL                                                     decimal.Decimal
	Windows                                                        []HoldingScreenWindow
}

type HoldingScreenWindow struct {
	Window              domain.TrainTestWindow
	SelectedHolding     int
	TrainMissingRegimes int
	Reason              string             `json:",omitempty"`
	Test                *HoldingScreenTest `json:",omitempty"`
}

type HoldingScreenTest struct {
	Trades, MissingRegimes, IncompleteFeatures int
	NetPnL, BuyAndHoldNetPnL, MaxDrawdownPct   decimal.Decimal
	LedgerSHA256                               string
	GatesEnabled, GatesPassed                  bool
	GateReasons                                []string `json:",omitempty"`
}

// EvaluateHoldingScreen requires distinct worker services backed by the same
// immutable read view. Each service runs serially; no ledgers escape a job.
func EvaluateHoldingScreen(ctx context.Context, workers []*Service, req HoldingWalkForwardRequest, interval string) (HoldingScreen, error) {
	if err := ctx.Err(); err != nil {
		return HoldingScreen{}, err
	}
	if len(workers) < 1 || len(workers) > domain.MaxHoldingScreenWorkers || req.BenchmarkVersion != backtest.BenchmarkVersion {
		return HoldingScreen{}, fmt.Errorf("holding screen requires bounded workers and benchmark-enabled replay")
	}
	for i, worker := range workers {
		if worker == nil || slices.Contains(workers[:i], worker) {
			return HoldingScreen{}, fmt.Errorf("holding screen requires distinct worker services")
		}
	}
	src, err := workers[0].prepareHoldingSource(ctx, req)
	if err != nil {
		return HoldingScreen{}, err
	}
	plan := src.plan(interval)
	work, err := domain.HoldingScreenWork(src.run, plan)
	if err != nil {
		return HoldingScreen{}, err
	}
	digest, err := domain.ExperimentHash(struct {
		Version  string
		Source   domain.Run
		Settings HoldingWalkForwardRequest
		Interval string
	}{HoldingScreenVersion, src.run, src.req, interval})
	if err != nil {
		return HoldingScreen{}, err
	}
	report := HoldingScreen{
		Version: HoldingScreenVersion, SourceRun: src.run, Settings: src.req, Plan: plan, SettingsSHA256: digest, MaxBarEvaluations: work,
		AppliedTestGates: holdingTestGates(src.req.TestGates),
		Limitations: []string{
			"exploratory only; no multiple-testing correction, ranking, strategy approval or trading permission",
			"fixed base quantity per market, independent flat windows; sums are not compounded portfolio returns",
			"buy-and-hold and close-marked drawdown only on evaluated tests; no intrabar risk, funding or risk-engine sizing",
			"later training may reuse earlier tests; verify any new hypothesis on untouched data",
			"snapshot and execution candle hashes do not certify feature provenance or historical runtime health",
		},
	}
	symbols := slices.Clone(src.run.Symbols)
	slices.Sort(symbols)
	report.Markets, err = screenMarkets(ctx, symbols, len(workers), func(ctx context.Context, index int, symbol string) (HoldingScreenMarket, error) {
		worker := *workers[index]
		worker.screenCache = newScreenFeatureCache()
		result, err := worker.evaluateHoldingMarket(ctx, src, symbol, interval)
		if err != nil {
			return HoldingScreenMarket{}, err
		}
		return summarizeScreenMarket(result), nil
	})
	if err != nil {
		return HoldingScreen{}, err
	}
	for _, market := range report.Markets {
		switch market.Review {
		case domain.HoldingChecksPassed:
			report.PassedMarkets++
		case domain.HoldingChecksFailed:
			report.FailedMarkets++
		default:
			report.InconclusiveMarkets++
		}
	}
	return report, nil
}

func screenMarkets(ctx context.Context, symbols []string, workers int, evaluate func(context.Context, int, string) (HoldingScreenMarket, error)) ([]HoldingScreenMarket, error) {
	results := make([]HoldingScreenMarket, len(symbols))
	jobs := make(chan int, len(symbols))
	for i := range symbols {
		jobs <- i
	}
	close(jobs)
	group, workCtx := errgroup.WithContext(ctx)
	for worker := range min(workers, len(symbols)) {
		group.Go(func() error {
			for i := range jobs {
				if err := workCtx.Err(); err != nil {
					return err
				}
				row, err := evaluate(workCtx, worker, symbols[i])
				if err != nil {
					return fmt.Errorf("screen market %s: %w", symbols[i], err)
				}
				results[i] = row
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func summarizeScreenMarket(r HoldingWalkForwardResult) HoldingScreenMarket {
	row := HoldingScreenMarket{
		Symbol: r.CandleArchive.Symbol, CandleSHA256: r.CandleArchive.SHA256, Review: r.Validation.Status,
		PassedWindows: r.PassedWindows, FailedWindows: r.FailedWindows, SkippedWindows: r.SkippedWindows, UncheckedWindows: r.UncheckedWindows,
		TestNetPnL: r.TestNetPnL, Stability: domain.HoldingInconclusive,
	}
	if r.Validation.Stability != nil {
		row.Stability = r.Validation.Stability.Status
	}
	for _, w := range r.Windows {
		fold := HoldingScreenWindow{Window: w.Window, SelectedHolding: w.SelectedHolding, Reason: w.Reason}
		for _, train := range w.Training {
			fold.TrainMissingRegimes = max(fold.TrainMissingRegimes, train.Sample.Coverage.Missing)
		}
		if t := w.Test; t != nil {
			row.TestTrades += t.Summary.Trades
			fold.Test = &HoldingScreenTest{
				Trades: t.Summary.Trades, MissingRegimes: t.Coverage.Missing, IncompleteFeatures: t.Skipped.FeatureIncomplete,
				NetPnL: t.Summary.NetPnL, BuyAndHoldNetPnL: w.TestBenchmark.BuyAndHold.NetPnL, MaxDrawdownPct: w.TestBenchmark.Strategy.MaxDrawdownPct,
				LedgerSHA256: t.LedgerSHA256, GatesEnabled: w.TestGates.Enabled, GateReasons: w.TestGates.Reasons,
				GatesPassed: w.TestGates.Enabled && w.TestGates.Passed && t.Coverage.Missing == 0,
			}
		}
		row.Windows = append(row.Windows, fold)
	}
	return row
}
