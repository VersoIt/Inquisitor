package main

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/strategy"
)

type scriptedLifecycle struct {
	calls  int
	stages []apppaper.LifecycleState
	cancel context.CancelFunc
}

func (s *scriptedLifecycle) Advance(_ context.Context, id string, r strategy.PaperRunReceipt) (apppaper.SignalLifecycleResult, error) {
	if id != "validation" || r.RunID != "run" || s.calls >= len(s.stages) {
		return apppaper.SignalLifecycleResult{}, errors.New("unexpected lifecycle invocation")
	}
	state := s.stages[s.calls]
	s.calls++
	if s.cancel != nil {
		s.cancel()
	}
	return apppaper.SignalLifecycleResult{State: state}, nil
}

type scriptedSignal struct{ receipt strategy.PaperRunReceipt }

func (s scriptedSignal) Run(context.Context, appstrategy.RunSourcedPaperRequest) (appstrategy.RunSourcedPaperResult, error) {
	return appstrategy.RunSourcedPaperResult{Receipt: s.receipt}, nil
}

func TestLifecycleMonitorStopsAtTerminalOrBudget(t *testing.T) {
	for _, tc := range []struct {
		name, outcome string
		stages        []apppaper.LifecycleState
		ticks, want   int
		terminal, bad bool
	}{
		{"no signal", "NO_TRADE", nil, 3, 0, true, false},
		{"risk blocked", "RISK_REJECTED", nil, 3, 0, true, false},
		{"unknown", "other", nil, 3, 0, false, true},
		{"foreign receipt", "TICKET_RECORDED", nil, 3, 0, false, true},
		{"cancelled ticket", "TICKET_RECORDED", []apppaper.LifecycleState{apppaper.LifecycleCancelled}, 3, 1, true, false},
		{"waiting", "TICKET_RECORDED", []apppaper.LifecycleState{apppaper.LifecycleWaiting}, 1, 1, false, false},
		{"open", "TICKET_RECORDED", []apppaper.LifecycleState{apppaper.LifecycleWaiting, apppaper.LifecycleOpen}, 2, 2, false, false},
		{"settled", "TICKET_RECORDED", []apppaper.LifecycleState{apppaper.LifecycleWaiting, apppaper.LifecycleOpen, apppaper.LifecycleSettled}, 9, 3, true, false},
		{"context cancelled", "TICKET_RECORDED", []apppaper.LifecycleState{apppaper.LifecycleOpen}, 3, 1, false, true},
		{"unknown stage", "TICKET_RECORDED", []apppaper.LifecycleState{"BAD"}, 3, 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := appstrategy.RunSourcedPaperRequest{RunID: "run", ValidationID: "validation"}
			receipt := strategy.PaperRunReceipt{Outcome: tc.outcome, RunID: req.RunID, SignalID: strategy.PaperRunSignalID(req.RunID)}
			if tc.outcome == "TICKET_RECORDED" {
				receipt.TicketID = strategy.PaperSignalTicketID(receipt.SignalID)
			}
			if tc.name == "foreign receipt" {
				receipt.TicketID = "wrong"
			}
			worker := &scriptedLifecycle{stages: tc.stages}
			if tc.name == "context cancelled" {
				worker.cancel = cancel
			}
			got, err := monitorSignal(ctx, scriptedSignal{receipt}, worker, req, lifecycleOptions{ticks: tc.ticks, poll: time.Nanosecond})
			if (err != nil) != tc.bad || worker.calls != tc.want || got.Terminal != tc.terminal || !tc.bad && got.Checks != tc.want || tc.bad && got.Execution != nil {
				t.Fatal(got, err, worker.calls)
			}
			if tc.name == "context cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestLifecycleRequiresExplicitBounds(t *testing.T) {
	for _, args := range [][]string{{"-ticks", "2"}, {"-poll", "1s"}, {"-lifecycle", "-ticks", "0"}, {"-lifecycle", "-ticks", "3601"}, {"-lifecycle", "-poll", "99ms"}, {"-lifecycle", "-poll", "61s"}, {"-lifecycle", "-timeout", "61m"}, {"-lifecycle", "-stop-atr", "1e20000000"}} {
		d := dependencies{loadConfig: func(string) (*config.Config, error) { t.Fatal("invalid options reached config", args); return nil, nil }}
		if err := run(context.Background(), append(validArgs(), args...), io.Discard, d); err == nil {
			t.Fatal(args)
		}
	}
}
