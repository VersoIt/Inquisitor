package strategy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/strategy"
)

// ErrPaperScheduleIdle is a normal poll with no eligible candle. A failed
// source read or a rejected observation must never be treated as idle.
var ErrPaperScheduleIdle = errors.New("waiting for next eligible PAPER candle")

const PaperSchedulePrefix = "paper_sched_v1_"

type PaperScheduleSource interface {
	LatestPaperRunID(context.Context, string) (string, error)
	PaperTicketFinishedAt(context.Context, string, string) (time.Time, error)
	PaperCandleReady(context.Context, strategy.PaperMarketScope, time.Time, time.Time) (bool, error)
}

type PaperSchedule struct {
	Source     PaperScheduleSource
	MaxDataAge time.Duration
}

type paperSlot struct {
	id     string
	close  time.Time
	resume *strategy.PaperRunRecord
}

func (s *PaperRunService) loadSlot(ctx context.Context, slot paperSlot) (strategy.PaperRunRecord, error) {
	if slot.resume != nil {
		return *slot.resume, nil
	}
	return s.deps.Journal.LoadPaperRun(ctx, slot.id)
}

func (p *PaperSchedule) current(scope strategy.PaperMarketScope, now, close time.Time) bool {
	duration, err := marketdata.IntervalDuration(scope.Interval)
	return err == nil && now.UTC().Truncate(duration).Equal(close) && now.Sub(close) <= p.MaxDataAge
}

func (s *PaperRunService) matchesRun(in strategy.PaperRunInput, req RunSourcedPaperRequest) bool {
	return in.ApprovalID == req.ApprovalID && in.ValidationID == req.ValidationID && in.Market.Query.Scope == req.Scope &&
		in.ConfigSHA256 == s.settings.ConfigSHA256 && in.Runtime.TradingEnabled == s.settings.TradingEnabled && in.AllowShort == s.settings.AllowShort
}

func scheduledSlot(req RunSourcedPaperRequest, close time.Time) (paperSlot, error) {
	digest, err := research.ExperimentHash(struct {
		ValidationID string
		Market       strategy.PaperMarketScope
		ClosedAt     time.Time
	}{req.ValidationID, req.Scope, close.UTC()})
	if err != nil {
		return paperSlot{}, err
	}
	return paperSlot{id: PaperSchedulePrefix + digest, close: close.UTC()}, nil
}

// Under the validation admission lock, the frozen input is the cursor. There
// is no second checkpoint write that could race or get ahead of the signal.
func (s *PaperRunService) nextPaperSlot(ctx context.Context, req RunSourcedPaperRequest) (paperSlot, error) {
	schedule := s.deps.Schedule
	duration, err := marketdata.IntervalDuration(req.Scope.Interval)
	if err != nil {
		return paperSlot{}, err
	}
	id, err := schedule.Source.LatestPaperRunID(ctx, req.ValidationID)
	if err != nil {
		return paperSlot{}, err
	}
	now := s.now()
	close := now.Truncate(duration)
	if id != "" {
		record, err := s.deps.Journal.LoadPaperRun(ctx, id)
		if err != nil {
			return paperSlot{}, err
		}
		in := record.Input
		if err := strategy.ValidatePaperRunInput(in); err != nil {
			return paperSlot{}, err
		}
		prior, err := scheduledSlot(req, in.Market.Current.CloseTime)
		if err != nil {
			return paperSlot{}, err
		}
		if id != prior.id || id != in.RunID || !s.matchesRun(in, req) || in.Account.Revision <= 0 || in.CreatedAt.After(now) ||
			!in.CreatedAt.Truncate(duration).Equal(prior.close) {
			return paperSlot{}, fmt.Errorf("scheduled PAPER requires a dedicated validation with matching profile and chronology: %w", strategy.ErrPaperRunConflict)
		}
		prior.resume = &record
		if record.Receipt == nil {
			return prior, nil
		}
		r := *record.Receipt
		if err := strategy.ValidatePaperRunReceipt(r, in); err != nil {
			return paperSlot{}, err
		}
		if r.CompletedAt.After(now) {
			return paperSlot{}, fmt.Errorf("scheduled paper receipt is from the future")
		}
		finished := r.CompletedAt
		if r.TicketID != "" {
			finished, err = schedule.Source.PaperTicketFinishedAt(ctx, req.ValidationID, r.TicketID)
			if err != nil {
				return paperSlot{}, err
			}
			if finished.IsZero() {
				return prior, nil
			}
			if finished.Before(r.CompletedAt) || finished.After(now) {
				return paperSlot{}, fmt.Errorf("invalid scheduled PAPER ticket completion time")
			}
		}
		if !close.After(prior.close) || !close.After(finished) {
			return paperSlot{}, ErrPaperScheduleIdle
		}
	}
	if now.Sub(close) > schedule.MaxDataAge {
		return paperSlot{}, ErrPaperScheduleIdle
	}
	ready, err := schedule.Source.PaperCandleReady(ctx, req.Scope, close, now.Add(-schedule.MaxDataAge))
	if err != nil {
		return paperSlot{}, err
	}
	if !ready {
		return paperSlot{}, ErrPaperScheduleIdle
	}
	return scheduledSlot(req, close)
}
