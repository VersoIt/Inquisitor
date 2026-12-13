package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	appfeatures "github.com/VersoIt/Inquisitor/internal/app/features"
	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/shopspring/decimal"
)

const maxWalkForwardReportBytes int64 = research.MaxHoldingDiagnosticBytes

type options struct {
	configPath, runID, holdings, quantity, reportPath string
	diagnosticID                                      string
	screenInterval                                    string
	workers                                           int
	stabilityPolicyPath                               string
	train, test, minTrades                            int
	timeout, lookback                                 time.Duration
}

func optionFlags(o *options) *flag.FlagSet {
	f := flag.NewFlagSet("research-walk-forward", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.configPath, "config", "configs/config.example.yaml", "config path")
	f.StringVar(&o.runID, "run-id", "", "persisted source run; never updated")
	f.StringVar(&o.reportPath, "report-path", "", "optional new JSON file in an existing trusted directory; never overwritten")
	f.StringVar(&o.diagnosticID, "diagnostic-id", "", "optional append-only diagnostic journal ID; does not approve research")
	f.StringVar(&o.screenInterval, "screen-interval", "", "screen every source symbol on this declared interval; compact report only")
	f.IntVar(&o.workers, "workers", 1, "screen-only parallel read connections (1-8)")
	f.StringVar(&o.stabilityPolicyPath, "stability-policy", "", "optional predeclared strict JSON holding-stability policy; no default pass")
	f.IntVar(&o.train, "train-bars", 0, "rolling train width in source-interval bars")
	f.IntVar(&o.test, "test-bars", 0, "adjacent test width in bars")
	f.IntVar(&o.minTrades, "min-train-trades", 100, "minimum evaluated trades for train selection")
	f.StringVar(&o.holdings, "holdings", "", "ascending comma-separated holding horizons in candles")
	f.StringVar(&o.quantity, "quantity", "1", "fixed diagnostic quantity, not risk-engine sizing")
	f.DurationVar(&o.timeout, "timeout", 2*time.Minute, "bounded diagnostic timeout, at most 30m")
	f.DurationVar(&o.lookback, "feature-lookback", 168*time.Hour, "feature warmup before each observation")
	return f
}

func parseOptions(args []string) (options, error) {
	var o options
	f := optionFlags(&o)
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options{}, flag.ErrHelp
		}
		return options{}, fmt.Errorf("invalid walk-forward flags")
	}
	if f.NArg() != 0 || o.configPath == "" || o.runID == "" || o.runID != strings.TrimSpace(o.runID) || o.train < 1 || o.train > research.MaxHoldingWalkForwardBars || o.test < 1 || o.test > research.MaxHoldingWalkForwardBars || o.minTrades < 1 || o.minTrades > o.train || o.timeout <= 0 || o.timeout > 30*time.Minute || o.lookback <= 0 {
		return options{}, fmt.Errorf("run-id, bounded train/test/sample sizes, positive lookback and timeout are required")
	}
	if _, err := parseHoldings(o.holdings, o.train, o.test); err != nil {
		return options{}, err
	}
	if _, err := parseQuantity(o.quantity); err != nil {
		return options{}, err
	}
	var screen, workers bool
	f.Visit(func(v *flag.Flag) {
		screen = screen || v.Name == "screen-interval"
		workers = workers || v.Name == "workers"
	})
	if workers && !screen || o.workers < 1 || o.workers > research.MaxHoldingScreenWorkers {
		return options{}, fmt.Errorf("workers requires screen-interval and a count from 1 to %d", research.MaxHoldingScreenWorkers)
	}
	if screen {
		if _, err := marketdata.IntervalDuration(o.screenInterval); err != nil || o.screenInterval != strings.TrimSpace(o.screenInterval) || o.diagnosticID != "" {
			return options{}, fmt.Errorf("screen requires a valid interval and cannot write a single-market diagnostic")
		}
	}
	if o.reportPath != strings.TrimSpace(o.reportPath) || strings.ContainsRune(o.reportPath, 0) {
		return options{}, fmt.Errorf("report-path must have no surrounding whitespace or NUL")
	}
	if o.diagnosticID != "" {
		if err := research.ValidateHoldingDiagnosticID(o.diagnosticID); err != nil {
			return options{}, err
		}
	}
	if o.stabilityPolicyPath != strings.TrimSpace(o.stabilityPolicyPath) || strings.ContainsRune(o.stabilityPolicyPath, 0) {
		return options{}, fmt.Errorf("stability policy path is invalid")
	}
	return o, nil
}

func parseHoldings(raw string, train, test int) ([]int, error) {
	parts := strings.Split(raw, ",")
	if len(parts) < 2 || len(parts) > research.MaxHoldingWalkForwardCandidates {
		return nil, fmt.Errorf("holdings requires 2-16 ascending candidates")
	}
	var values []int
	previous := 0
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n <= previous || n > train || n > test {
			return nil, fmt.Errorf("holdings must be unique, ascending and fit both windows")
		}
		values = append(values, n)
		previous = n
	}
	return values, nil
}

func parseQuantity(raw string) (decimal.Decimal, error) {
	if raw == "" || len(raw) > 256 || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, "eE") {
		return decimal.Zero, fmt.Errorf("quantity requires bounded fixed-point text")
	}
	d, err := decimal.NewFromString(raw)
	if err != nil || !d.IsPositive() || d.Exponent() < -128 || d.Exponent() > 128 || d.Coefficient().BitLen() > 2048 {
		return decimal.Zero, fmt.Errorf("quantity is invalid")
	}
	return d, nil
}

type holdingRunner interface {
	EvaluateHoldingWalkForward(context.Context, app.HoldingWalkForwardRequest) (app.HoldingWalkForwardResult, error)
}

type journalHoldingRunner struct {
	runner  holdingRunner
	journal research.HoldingDiagnosticJournal
	id      string
	clock   clock.Clock
	receipt research.HoldingDiagnosticReceipt
}

func (r *journalHoldingRunner) EvaluateHoldingWalkForward(ctx context.Context, req app.HoldingWalkForwardRequest) (app.HoldingWalkForwardResult, error) {
	r.receipt = research.HoldingDiagnosticReceipt{}
	report, err := r.runner.EvaluateHoldingWalkForward(ctx, req)
	if err != nil {
		return app.HoldingWalkForwardResult{}, err
	}
	receipt, err := app.RecordHoldingDiagnostic(ctx, r.journal, r.id, report, r.clock.Now())
	if err != nil {
		return app.HoldingWalkForwardResult{}, err
	}
	r.receipt = receipt
	return report, nil
}

type snapshotHoldingRunner struct {
	db        *sql.DB
	newRunner func(postgres.ResearchReadSources) holdingRunner
}

func newSnapshotHoldingRunner(db *sql.DB, featuresConfig appfeatures.ServiceConfig) snapshotHoldingRunner {
	return snapshotHoldingRunner{db: db, newRunner: func(sources postgres.ResearchReadSources) holdingRunner {
		return snapshotService(sources, featuresConfig)
	}}
}

func snapshotService(sources postgres.ResearchReadSources, cfg appfeatures.ServiceConfig) *app.Service {
	features := appfeatures.NewService(sources.Candles, sources.Trades, sources.Orderbooks, cfg)
	return app.NewService(sources.Hypotheses, sources.Runs, app.WithRegimeRepository(sources.Regimes), app.WithCandleRepository(sources.Candles), app.WithFeatureAssembler(features))
}

func executeScreen(ctx context.Context, db *sql.DB, cfg appfeatures.ServiceConfig, req app.HoldingWalkForwardRequest, o options, out io.Writer, publisher reportPublisher) (filesystem.ReportReceipt, error) {
	var report app.HoldingScreen
	info, err := postgres.WithResearchReadWorkers(ctx, db, o.workers, func(sources []postgres.ResearchReadSources) error {
		workers := make([]*app.Service, len(sources))
		for i, s := range sources {
			workers[i] = snapshotService(s, cfg)
		}
		var evaluateErr error
		report, evaluateErr = app.EvaluateHoldingScreen(ctx, workers, req, o.screenInterval)
		return evaluateErr
	})
	if err != nil {
		return filesystem.ReportReceipt{}, err
	}
	report.SourceSnapshot = &info
	return publishReport(ctx, out, o.reportPath, publisher, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(report)
	})
}

func (r snapshotHoldingRunner) EvaluateHoldingWalkForward(ctx context.Context, req app.HoldingWalkForwardRequest) (app.HoldingWalkForwardResult, error) {
	if r.newRunner == nil {
		return app.HoldingWalkForwardResult{}, fmt.Errorf("snapshot runner requires source factory")
	}
	var report app.HoldingWalkForwardResult
	info, err := postgres.WithResearchReadSnapshot(ctx, r.db, func(sources postgres.ResearchReadSources) error {
		var evaluateErr error
		report, evaluateErr = r.newRunner(sources).EvaluateHoldingWalkForward(ctx, req)
		return evaluateErr
	})
	if err != nil {
		return app.HoldingWalkForwardResult{}, err
	}
	report.SourceSnapshot = &info
	return report, nil
}

func execute(ctx context.Context, runner holdingRunner, req app.HoldingWalkForwardRequest, out io.Writer) error {
	_, err := executeWithReport(ctx, runner, req, out, "", nil)
	return err
}

type reportPublisher interface {
	WriteNew(context.Context, string, func(io.Writer) error) (filesystem.ReportReceipt, error)
}

func executeWithReport(ctx context.Context, runner holdingRunner, req app.HoldingWalkForwardRequest, out io.Writer, path string, publisher reportPublisher) (filesystem.ReportReceipt, error) {
	if path != "" && publisher == nil {
		return filesystem.ReportReceipt{}, fmt.Errorf("report path requires a publisher")
	}
	report, err := runner.EvaluateHoldingWalkForward(ctx, req)
	if err != nil {
		return filesystem.ReportReceipt{}, err
	}
	return publishReport(ctx, out, path, publisher, func(w io.Writer) error {
		return app.EncodeHoldingWalkForwardReport(w, report)
	})
}

func publishReport(ctx context.Context, out io.Writer, path string, publisher reportPublisher, encode func(io.Writer) error) (filesystem.ReportReceipt, error) {
	if err := ctx.Err(); err != nil {
		return filesystem.ReportReceipt{}, err
	}
	if path != "" && publisher == nil {
		return filesystem.ReportReceipt{}, fmt.Errorf("report path requires a publisher")
	}
	var receipt filesystem.ReportReceipt
	var err error
	if path != "" {
		receipt, err = publisher.WriteNew(ctx, path, encode)
		if err != nil {
			return receipt, err
		}
	}
	if err := ctx.Err(); err != nil {
		return receipt, err
	}
	return receipt, encode(out)
}

func run(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	o, err := parseOptions(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			var help options
			flags := optionFlags(&help)
			flags.SetOutput(out)
			flags.PrintDefaults()
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.reportPath != "" {
		o.reportPath, err = filesystem.CheckReportDestination(o.reportPath)
		if err != nil {
			return err
		}
	}
	var stabilityPolicy *research.HoldingStabilityPolicy
	if o.stabilityPolicyPath != "" {
		loaded, err := loadStabilityPolicy(o.stabilityPolicyPath)
		if err != nil {
			return err
		}
		stabilityPolicy = &loaded
	}
	cfg, err := config.Load(o.configPath)
	if err != nil {
		return fmt.Errorf("load walk-forward configuration: %w", err)
	}
	policy, err := cfg.ResearchResultGatePolicy()
	if err != nil {
		return err
	}
	quantity, _ := parseQuantity(o.quantity)
	initialEquity, err := parseQuantity(strconv.FormatFloat(cfg.Paper.InitialBalance, 'f', -1, 64))
	if err != nil {
		return fmt.Errorf("initial diagnostic equity is invalid")
	}
	holdings, _ := parseHoldings(o.holdings, o.train, o.test)
	costs, err := backtest.NewCostModel(cfg.Fees.MakerBps, cfg.Fees.TakerBps, cfg.Risk.MaxSpreadBps, cfg.Slippage.DefaultBps, cfg.Slippage.ConservativeMultiplier)
	if err != nil {
		return err
	}
	db, err := postgres.Open(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("connect walk-forward database failed")
	}
	defer db.Close()
	featuresConfig := appfeatures.DefaultServiceConfig()
	featuresConfig.DataQuality.MaxStaleness = time.Duration(cfg.MarketData.MaxDataStalenessMs) * time.Millisecond
	var runner holdingRunner = newSnapshotHoldingRunner(db, featuresConfig)
	var journaled *journalHoldingRunner
	if o.diagnosticID != "" {
		journaled = &journalHoldingRunner{runner: runner, journal: postgres.NewHoldingDiagnosticRepository(db), id: o.diagnosticID, clock: clock.SystemClock{}}
		runner = journaled
	}
	request := app.HoldingWalkForwardRequest{
		RunID: o.runID, TrainBars: o.train, TestBars: o.test, MinTrainTrades: o.minTrades,
		Holdings: holdings, InitialEquity: initialEquity, Quantity: quantity, Costs: costs,
		FeatureLookback: o.lookback, CandleLimit: 1000, TradeLimit: 1000, SnapshotLimit: 100,
		TestGates: policy, StabilityPolicy: stabilityPolicy,
		SummaryVersion: backtest.FixedSummaryVersion, TrainLedgerVersion: app.HoldingTrainLedgerVersion,
		ExecutionVersion:     backtest.FixedExecutionVersion,
		CandleArchiveVersion: research.HoldingCandleArchiveVersion,
		BenchmarkVersion:     backtest.BenchmarkVersion,
	}
	var receipt filesystem.ReportReceipt
	var executeErr error
	store := filesystem.NewReportStore(maxWalkForwardReportBytes)
	if o.screenInterval != "" {
		receipt, executeErr = executeScreen(ctx, db, featuresConfig, request, o, out, store)
	} else {
		receipt, executeErr = executeWithReport(ctx, runner, request, out, o.reportPath, store)
	}
	var receiptErr error
	if journaled != nil && journaled.receipt.DiagnosticID != "" {
		d := journaled.receipt
		_, receiptErr = fmt.Fprintf(diagnostics, "walk-forward diagnostic recorded: id=%q inserted=%t recorded_at=%s sha256=%s\n", d.DiagnosticID, d.Inserted, d.RecordedAt.Format(time.RFC3339Nano), d.ReportSHA256)
	}
	if receipt.Path != "" {
		_, fileReceiptErr := fmt.Fprintf(diagnostics, "walk-forward report saved: path=%q bytes=%d sha256=%s\n", receipt.Path, receipt.Bytes, receipt.SHA256)
		receiptErr = errors.Join(receiptErr, fileReceiptErr)
	}
	return errors.Join(executeErr, receiptErr)
}

func loadStabilityPolicy(path string) (research.HoldingStabilityPolicy, error) {
	f, err := os.Open(path)
	if err != nil {
		return research.HoldingStabilityPolicy{}, fmt.Errorf("open stability policy: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, research.MaxHoldingStabilityPolicyBytes+1))
	if err != nil {
		return research.HoldingStabilityPolicy{}, err
	}
	return research.ParseHoldingStabilityPolicy(raw)
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "research walk-forward failed:", err)
		os.Exit(1)
	}
}
