package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/shopspring/decimal"
)

type lifecycleOptions struct {
	scheduleProfile  string
	age              time.Duration
	stopATR, targetR decimal.Decimal
	ticks            int
	poll             time.Duration
}

type lifecycleReport struct {
	Signal    appstrategy.RunSourcedPaperResult
	Checks    int
	Terminal  bool
	Execution *apppaper.SignalLifecycleResult `json:",omitempty"`
}

type lifecycleWorker interface {
	Advance(context.Context, string, strategy.PaperRunReceipt) (apppaper.SignalLifecycleResult, error)
}

func runLifecycle(ctx context.Context, db *sql.DB, cfg *config.Config, c clock.Clock, req appstrategy.RunSourcedPaperRequest, o lifecycleOptions, out io.Writer) error {
	costs, err := backtest.NewCostModel(cfg.Fees.MakerBps, cfg.Fees.TakerBps, cfg.Risk.MaxSpreadBps, cfg.Slippage.DefaultBps, cfg.Slippage.ConservativeMultiplier)
	if err != nil {
		return err
	}
	signals, err := buildProfile(db, cfg, c, o.age, o.stopATR, o.targetR, &costs, o.scheduleProfile)
	if err != nil {
		return err
	}
	policy, err := paperRiskPolicy(cfg, o.scheduleProfile)
	if err != nil {
		return err
	}
	approvalPolicy, err := cfg.PaperApprovalPolicy()
	if err != nil {
		return err
	}
	approvals, err := appstrategy.NewApprovalService(postgres.NewStrategyApprovalRepository(db), c, approvalPolicy)
	if err != nil {
		return err
	}
	guard := appstrategy.NewPaperEntryAuthorization(approvals, postgres.NewPaperSignalRiskRepository(db), c, policy, cfg.Trading.Enabled)
	research := postgres.NewResearchRunRepository(db)
	service := apppaper.NewService(research, research, apppaper.WithClock(c),
		apppaper.WithValidationRecordRepository(postgres.NewPaperValidationRepository(db)),
		apppaper.WithOrderTicketRepository(postgres.NewPaperOrderTicketRepository(db)),
		apppaper.WithOrderFillRepository(postgres.NewPaperOrderFillRepository(db)),
		apppaper.WithOpenPositionRepository(postgres.NewPaperOpenPositionRepository(db)),
		apppaper.WithPositionCloseRepository(postgres.NewPaperPositionCloseRepository(db)),
		apppaper.WithEquityEventRepository(postgres.NewPaperEquityEventRepository(db)),
		apppaper.WithKillSwitchRepository(postgres.NewRiskKillSwitchRepository(db)),
		apppaper.WithEntryAuthorization(guard))
	worker, err := apppaper.NewSignalLifecycle(service, postgres.NewPaperRunRepository(db), postgres.NewPaperMarketRepository(db), postgres.NewPaperTicketCancellationRepository(db), costs)
	if err != nil {
		return err
	}
	if o.scheduleProfile != "" {
		report, err := monitorSchedule(ctx, signals, worker, req, o)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		report.RiskProfile = o.scheduleProfile
		report.RiskPerTradeCapPct = policy.RiskPerTradePct
		return json.NewEncoder(out).Encode(report)
	}
	report, err := monitorSignal(ctx, signals, worker, req, o)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

func monitorSignal(ctx context.Context, signals runner, worker lifecycleWorker, req appstrategy.RunSourcedPaperRequest, o lifecycleOptions) (lifecycleReport, error) {
	result, err := signals.Run(ctx, req)
	if err != nil {
		return lifecycleReport{}, err
	}
	return monitorReceipt(ctx, result, worker, req, o)
}

func monitorReceipt(ctx context.Context, result appstrategy.RunSourcedPaperResult, worker lifecycleWorker, req appstrategy.RunSourcedPaperRequest, o lifecycleOptions) (lifecycleReport, error) {
	if err := ctx.Err(); err != nil {
		return lifecycleReport{}, err
	}
	report := lifecycleReport{Signal: result}
	r := result.Receipt
	if r.RunID != req.RunID || r.SignalID != strategy.PaperRunSignalID(req.RunID) {
		return lifecycleReport{}, fmt.Errorf("paper lifecycle signal identity mismatch")
	}
	switch r.Outcome {
	case string(appstrategy.PaperSignalCycleNoTrade), string(appstrategy.PaperSignalCycleRiskRejected):
		if r.TicketID != "" {
			return lifecycleReport{}, fmt.Errorf("unexpected executable paper ticket")
		}
		report.Terminal = true
		return report, nil
	case string(appstrategy.PaperSignalCycleTicketRecorded):
		if r.TicketID != strategy.PaperSignalTicketID(r.SignalID) {
			return lifecycleReport{}, fmt.Errorf("paper lifecycle ticket identity mismatch")
		}
	default:
		return lifecycleReport{}, fmt.Errorf("unsupported paper signal outcome")
	}
	for i := range o.ticks {
		if err := waitForTick(ctx, i, o.poll); err != nil {
			return lifecycleReport{}, err
		}
		progress, err := worker.Advance(ctx, req.ValidationID, r)
		if err != nil {
			return lifecycleReport{}, fmt.Errorf("paper lifecycle check %d: %w", i+1, err)
		}
		if err := ctx.Err(); err != nil {
			return lifecycleReport{}, err
		}
		report.Execution = &progress
		report.Checks++
		switch progress.State {
		case apppaper.LifecycleSettled, apppaper.LifecycleCancelled:
			report.Terminal = true
			return report, nil
		case apppaper.LifecycleOpen, apppaper.LifecycleWaiting:
		default:
			return lifecycleReport{}, fmt.Errorf("unknown paper lifecycle state")
		}
	}
	return report, nil
}
