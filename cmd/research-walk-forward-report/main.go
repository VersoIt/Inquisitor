package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/filesystem"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

type options struct {
	configPath, diagnosticID, expectedSHA256, reportPath string
	timeout                                              time.Duration
	verifyReview                                         bool
	requireTestStatistics                                bool
	requireTrainLedgers                                  bool
	requireModeledExecution                              bool
	requireSourceCandles                                 bool
}

func optionFlags(o *options) *flag.FlagSet {
	f := flag.NewFlagSet("research-walk-forward-report", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.configPath, "config", "configs/config.example.yaml", "config path")
	f.StringVar(&o.diagnosticID, "diagnostic-id", "", "existing diagnostic journal ID; never recalculated")
	f.StringVar(&o.expectedSHA256, "expected-sha256", "", "optional exact hash from a previous receipt; 64 lowercase hex characters")
	f.StringVar(&o.reportPath, "report-path", "", "optional new file in an existing trusted directory; never overwritten")
	f.DurationVar(&o.timeout, "timeout", 2*time.Minute, "cooperative read/output timeout, at most 30m")
	f.BoolVar(&o.verifyReview, "verify-review", false, "verify captured review consistency before export; not market-data replay or trading approval")
	f.BoolVar(&o.requireTestStatistics, "require-test-statistics", false, "require frozen/recomputed test summary statistics; requires -verify-review")
	f.BoolVar(&o.requireTrainLedgers, "require-train-ledgers", false, "require captured/recomputed train ledgers and summaries for every candidate; requires -verify-review")
	f.BoolVar(&o.requireModeledExecution, "require-modeled-execution", false, "require frozen/recomputed executions over captured mids; requires -verify-review")
	f.BoolVar(&o.requireSourceCandles, "require-source-candles", false, "require archived execution candles and checked trade references; requires -verify-review")
	return f
}

func parseOptions(args []string) (options, error) {
	var o options
	f := optionFlags(&o)
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options{}, flag.ErrHelp
		}
		return options{}, fmt.Errorf("invalid diagnostic report flags")
	}
	if f.NArg() != 0 || o.configPath == "" || o.configPath != strings.TrimSpace(o.configPath) || o.timeout <= 0 || o.timeout > 30*time.Minute {
		return options{}, fmt.Errorf("diagnostic report requires config, bounded positive timeout and no positional arguments")
	}
	if err := research.ValidateHoldingDiagnosticID(o.diagnosticID); err != nil {
		return options{}, err
	}
	if o.requireTestStatistics && !o.verifyReview {
		return options{}, fmt.Errorf("require-test-statistics requires verify-review")
	}
	if o.requireTrainLedgers && !o.verifyReview {
		return options{}, fmt.Errorf("require-train-ledgers requires verify-review")
	}
	if o.requireModeledExecution && !o.verifyReview {
		return options{}, fmt.Errorf("require-modeled-execution requires verify-review")
	}
	if o.requireSourceCandles && !o.verifyReview {
		return options{}, fmt.Errorf("require-source-candles requires verify-review")
	}
	pinRequested := false
	f.Visit(func(f *flag.Flag) { pinRequested = pinRequested || f.Name == "expected-sha256" })
	if pinRequested {
		if err := research.ValidateHoldingDiagnosticSHA256(o.expectedSHA256); err != nil {
			return options{}, err
		}
	}
	if o.reportPath != strings.TrimSpace(o.reportPath) || strings.ContainsRune(o.reportPath, 0) {
		return options{}, fmt.Errorf("report path must have no surrounding whitespace or NUL")
	}
	return o, nil
}

type reportPublisher interface {
	WriteNew(context.Context, string, func(io.Writer) error) (filesystem.ReportReceipt, error)
}

type outputReceipts struct {
	DiagnosticID string
	SourceRunID  string
	SHA256       string
	RecordedAt   time.Time
	File         filesystem.ReportReceipt
	Review       *app.HoldingReviewConsistency
}

func execute(ctx context.Context, reader research.HoldingDiagnosticReader, o options, out io.Writer, publisher reportPublisher) (outputReceipts, error) {
	if o.requireSourceCandles && !o.verifyReview {
		return outputReceipts{}, fmt.Errorf("require-source-candles requires verify-review")
	}
	if o.requireModeledExecution && !o.verifyReview {
		return outputReceipts{}, fmt.Errorf("require-modeled-execution requires verify-review")
	}
	if o.requireTrainLedgers && !o.verifyReview {
		return outputReceipts{}, fmt.Errorf("require-train-ledgers requires verify-review")
	}
	if o.requireTestStatistics && !o.verifyReview {
		return outputReceipts{}, fmt.Errorf("require-test-statistics requires verify-review")
	}
	if o.reportPath != "" && publisher == nil {
		return outputReceipts{}, fmt.Errorf("report path requires a publisher")
	}
	d, err := app.LoadHoldingDiagnostic(ctx, reader, o.diagnosticID, o.expectedSHA256)
	if err != nil {
		return outputReceipts{}, err
	}
	receipts := outputReceipts{DiagnosticID: d.DiagnosticID, SourceRunID: d.SourceRunID, SHA256: d.ReportSHA256, RecordedAt: d.RecordedAt}
	if o.verifyReview {
		proof, err := app.VerifyHoldingReviewConsistency(ctx, d)
		if err != nil {
			return outputReceipts{}, err
		}
		if o.requireTestStatistics && proof.SummaryVersion != backtest.FixedSummaryVersion {
			return outputReceipts{}, fmt.Errorf("archive lacks frozen test summary statistics; plain or limited verified export remains available")
		}
		if o.requireTrainLedgers && proof.TrainLedgerVersion != app.HoldingTrainLedgerVersion {
			return outputReceipts{}, fmt.Errorf("archive lacks frozen train ledgers; plain or limited verified export remains available")
		}
		if o.requireModeledExecution && proof.ExecutionVersion != backtest.FixedExecutionVersion {
			return outputReceipts{}, fmt.Errorf("archive lacks frozen modeled execution; plain or limited verified export remains available")
		}
		if o.requireSourceCandles && proof.CandleArchiveVersion != research.HoldingCandleArchiveVersion {
			return outputReceipts{}, fmt.Errorf("archive lacks frozen source candles; plain or limited verified export remains available")
		}
		receipts.Review = &proof
	}
	copyBytes := func(w io.Writer) error { return writeArchivedBytes(ctx, w, d.ReportJSON) }
	if o.reportPath != "" {
		receipts.File, err = publisher.WriteNew(ctx, o.reportPath, copyBytes)
		if err != nil {
			return receipts, err
		}
	}
	return receipts, copyBytes(out)
}

func writeArchivedBytes(ctx context.Context, out io.Writer, raw []byte) error {
	// Copy original bytes without re-encoding. Check cancellation between bounded
	// writes; even a writer returning a short count without an error fails closed.
	for len(raw) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := raw[:min(len(raw), 32*1024)]
		n, err := out.Write(chunk)
		if err != nil {
			return err
		}
		if n != len(chunk) {
			return io.ErrShortWrite
		}
		raw = raw[len(chunk):]
	}
	return ctx.Err()
}

func run(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	o, err := parseOptions(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			var help options
			f := optionFlags(&help)
			f.SetOutput(out)
			f.PrintDefaults()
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
	cfg, err := config.Load(o.configPath)
	if err != nil {
		return fmt.Errorf("load diagnostic report configuration: %w", err)
	}
	db, err := postgres.Open(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("connect diagnostic report database failed")
	}
	defer db.Close()
	receipts, outputErr := execute(ctx, postgres.NewHoldingDiagnosticRepository(db), o, out, filesystem.NewReportStore(research.MaxHoldingDiagnosticBytes))
	return errors.Join(outputErr, writeReceipts(diagnostics, receipts))
}

func writeReceipts(out io.Writer, r outputReceipts) error {
	var loadErr, fileErr error
	// Recovery receipts are attempted even after cancellation, so operators can
	// identify a report that was loaded or published before the error.
	if r.DiagnosticID != "" {
		line := fmt.Sprintf("walk-forward diagnostic loaded: id=%q source_run=%q recorded_at=%s sha256=%s\n", r.DiagnosticID, r.SourceRunID, r.RecordedAt.Format(time.RFC3339Nano), r.SHA256)
		loadErr = writeArchivedBytes(context.Background(), out, []byte(line))
	}
	if r.File.Path != "" {
		line := fmt.Sprintf("walk-forward report saved: path=%q bytes=%d sha256=%s\n", r.File.Path, r.File.Bytes, r.File.SHA256)
		fileErr = writeArchivedBytes(context.Background(), out, []byte(line))
	}
	var reviewErr error
	if r.Review != nil {
		p := r.Review
		line := fmt.Sprintf("walk-forward review consistency verified: version=%s scope=recorded_summaries_metrics_and_captured_ledgers "+
			"id=%q sha256=%s review_status=%s windows=%d test_trades=%d summary_version=%q test_summaries=%d "+
			"train_ledger_version=%q train_trades=%d train_summaries=%d execution_version=%q execution_trades=%d "+
			"candle_archive_version=%q candle_archive_sha256=%q source_candles=%d candle_reference_trades=%d activity_samples=%d benchmark_version=%q benchmark_windows=%d\n",
			p.Version, p.DiagnosticID, p.ReportSHA256, p.ReviewStatus, p.Windows, p.TestTrades,
			p.SummaryVersion, p.TestSummaries, p.TrainLedgerVersion, p.TrainTrades, p.TrainSummaries, p.ExecutionVersion, p.ExecutionTrades,
			p.CandleArchiveVersion, p.CandleArchiveSHA256, p.SourceCandles, p.CandleReferenceTrades, p.ActivitySamples, p.BenchmarkVersion, p.BenchmarkWindows)
		reviewErr = writeArchivedBytes(context.Background(), out, []byte(line))
	}
	return errors.Join(loadErr, fileErr, reviewErr)
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "research diagnostic report failed:", err)
		os.Exit(1)
	}
}
