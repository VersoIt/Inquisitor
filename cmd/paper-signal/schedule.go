package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/risk"
	"github.com/shopspring/decimal"
)

func profileFactor(name string) (decimal.Decimal, error) {
	switch name {
	case "quarter":
		return decimal.New(25, -2), nil
	case "half":
		return decimal.New(5, -1), nil
	case "base":
		return decimal.NewFromInt(1), nil
	default:
		return decimal.Zero, fmt.Errorf("scheduled PAPER risk-profile must be quarter, half or base")
	}
}

func paperRiskPolicy(cfg *config.Config, profile string) (risk.Policy, error) {
	p, err := cfg.TradeRiskPolicy()
	if err != nil || profile == "" {
		return p, err
	}
	if p.AllowedMode != risk.ModePaper || cfg.Trading.AllowLive {
		return risk.Policy{}, fmt.Errorf("risk profiles require PAPER with live disabled")
	}
	factor, err := profileFactor(profile)
	if err != nil {
		return risk.Policy{}, err
	}
	p.RiskPerTradePct = p.RiskPerTradePct.Mul(factor)
	if err := risk.ValidatePolicy(p); err != nil {
		return risk.Policy{}, err
	}
	return p, nil
}

type scheduleReport struct {
	RiskProfile                                                                 string
	RiskPerTradeCapPct                                                          decimal.Decimal
	Checks, IdleChecks, NewSignals, ExecutionChecks, Settlements, Cancellations int
	LastActivity                                                                *lifecycleReport `json:",omitempty"`
}

func waitForTick(ctx context.Context, index int, poll time.Duration) error {
	if index > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
	return ctx.Err()
}

func monitorSchedule(ctx context.Context, signals runner, worker lifecycleWorker, req appstrategy.RunSourcedPaperRequest, o lifecycleOptions) (scheduleReport, error) {
	if req.RunID != "" || o.scheduleProfile == "" || o.ticks < 1 {
		return scheduleReport{}, fmt.Errorf("invalid PAPER schedule")
	}
	var report scheduleReport
	for i := range o.ticks {
		if err := waitForTick(ctx, i, o.poll); err != nil {
			return scheduleReport{}, err
		}
		result, err := signals.Run(ctx, req)
		if e := ctx.Err(); e != nil {
			return scheduleReport{}, e
		}
		report.Checks++
		if errors.Is(err, appstrategy.ErrPaperScheduleIdle) {
			report.IdleChecks++
			continue
		}
		if err != nil {
			return scheduleReport{}, fmt.Errorf("paper schedule check %d: %w", i+1, err)
		}
		tick := req
		tick.RunID = result.Receipt.RunID
		if !strings.HasPrefix(tick.RunID, appstrategy.PaperSchedulePrefix) {
			return scheduleReport{}, fmt.Errorf("not a scheduled PAPER receipt")
		}
		activity, err := monitorReceipt(ctx, result, worker, tick, lifecycleOptions{ticks: 1})
		if err != nil {
			return scheduleReport{}, fmt.Errorf("paper schedule check %d: %w", i+1, err)
		}
		if !result.Replayed {
			report.NewSignals++
		}
		report.LastActivity = &activity
		report.ExecutionChecks += activity.Checks
		if activity.Execution != nil {
			switch activity.Execution.State {
			case apppaper.LifecycleSettled:
				report.Settlements++
			case apppaper.LifecycleCancelled:
				report.Cancellations++
			}
		}
	}
	return report, nil
}
