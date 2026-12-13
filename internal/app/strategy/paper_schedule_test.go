package strategy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/strategy"
)

type scheduleSource struct {
	id                          string
	ready                       bool
	probing                     int
	closed, bookSince, finished time.Time
	sourceErr                   error
}

func (s *scheduleSource) LatestPaperRunID(context.Context, string) (string, error) {
	return s.id, s.sourceErr
}
func (s *scheduleSource) PaperTicketFinishedAt(context.Context, string, string) (time.Time, error) {
	return s.finished, nil
}
func (s *scheduleSource) PaperCandleReady(_ context.Context, _ strategy.PaperMarketScope, close, since time.Time) (bool, error) {
	s.probing++
	s.closed, s.bookSince = close, since
	return s.ready, nil
}
func scheduledHarness(t *testing.T) (*runHarness, *scheduleSource) {
	t.Helper()
	h := newRunHarness(t)
	source := &scheduleSource{ready: true}
	h.deps.Schedule = &app.PaperSchedule{Source: source, MaxDataAge: 3 * time.Second}
	h.req.RunID = ""
	return h, source
}

func TestPaperScheduleDecidesInsideAdmissionBeforeMarketRead(t *testing.T) {
	for _, tc := range []struct {
		name        string
		probe, read int
		idle        bool
	}{
		{"missing observations", 1, 0, true},
		{"outside age limit", 0, 0, true},
		{"market moved", 1, 1, false},
		{"manual ID", 0, 0, false},
		{"disabled", 0, 0, false},
		{"busy", 0, 0, false},
		{"cursor unavailable", 0, 0, false},
		{"foreign scope", 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, source := scheduledHarness(t)
			switch tc.name {
			case "missing observations":
				source.ready = false
			case "outside age limit":
				h.cycle.clock.at = h.market.snapshot.Current.CloseTime.Add(3*time.Second + time.Microsecond)
			case "market moved":
				h.market.snapshot.Current.CloseTime = h.market.snapshot.Current.CloseTime.Add(time.Minute)
			case "manual ID":
				h.req.RunID = "manual"
			case "disabled":
				h.settings.TradingEnabled = false
			case "busy":
				h.lock.err = strategy.ErrPaperAdmissionBusy
			case "cursor unavailable":
				source.sourceErr = errCycleInterrupted
			case "foreign scope":
				h.req.Scope.Symbol = "ETHUSDT"
			}
			result, err := h.service(t).Run(context.Background(), h.req)
			if err == nil || errors.Is(err, app.ErrPaperScheduleIdle) != tc.idle || result.Receipt.RunID != "" || source.probing != tc.probe || h.market.calls != tc.read || h.journal.inputWrites != 0 {
				t.Fatal(result, err, source.probing, h.market.calls)
			}
			if tc.name == "busy" && !errors.Is(err, strategy.ErrPaperAdmissionBusy) {
				t.Fatal(err)
			}
			if tc.name == "cursor unavailable" && !errors.Is(err, errCycleInterrupted) {
				t.Fatal(err)
			}
		})
	}
}

func TestPaperScheduleRecoversFrozenSlotBeforeSeekingFreshCandle(t *testing.T) {
	for _, stage := range []string{"lost input acknowledgement", "lost completion acknowledgement", "open ticket", "invalid completion time", "changed profile"} {
		t.Run(stage, func(t *testing.T) {
			h, source := scheduledHarness(t)
			ctx := context.Background()
			h.journal.inputAfter = stage == "lost input acknowledgement"
			h.journal.receiptAfter = stage == "lost completion acknowledgement"
			_, err := h.service(t).Run(ctx, h.req)
			if (err != nil) != (h.journal.inputAfter || h.journal.receiptAfter) {
				t.Fatal(err)
			}
			source.id = h.journal.record.Input.RunID
			if !strings.HasPrefix(source.id, app.PaperSchedulePrefix) || !source.closed.Equal(h.market.snapshot.Current.CloseTime) || !source.bookSince.Equal(h.cycle.clock.at.Add(-3*time.Second)) {
				t.Fatal(source)
			}
			h.journal.inputAfter, h.journal.receiptAfter = false, false
			h.market.err = errors.New("must not source another observation")
			if stage == "open ticket" {
				h.cycle.clock.at = h.cycle.clock.at.Add(3 * time.Minute)
			}
			if stage == "invalid completion time" {
				source.finished = h.cycle.clock.at.Add(time.Hour)
			}
			if stage == "changed profile" {
				h.settings.ConfigSHA256 = strings.Repeat("b", 64)
			}
			result, err := h.service(t).Run(ctx, h.req)
			if stage == "invalid completion time" || stage == "changed profile" {
				if err == nil || result.Receipt.RunID != "" {
					t.Fatal("accepted conflicting state", result)
				}
			} else if err != nil || !result.Replayed || result.Receipt.RunID != source.id || result.Receipt.TicketID == "" {
				t.Fatal(result, err)
			}
			if source.probing != 1 || h.market.calls != 1 || h.journal.inputWrites != 1 || h.journal.receiptWrites != 1 {
				t.Fatal("duplicate reads or writes", source, h.market.calls, h.journal.inputWrites, h.journal.receiptWrites)
			}
		})
	}
}
