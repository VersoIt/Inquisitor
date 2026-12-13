package paper

import (
	"context"
	"fmt"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	domain "github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/shopspring/decimal"
)

type LifecycleState string

const (
	LifecycleWaiting   LifecycleState = "WAITING_FOR_ENTRY_BOOK"
	LifecycleOpen      LifecycleState = "OPEN"
	LifecycleCancelled LifecycleState = "CANCELLED"
	LifecycleSettled   LifecycleState = "SETTLED"
)

type SignalLifecycleResult struct {
	State              LifecycleState
	FillID, PositionID string               `json:",omitempty"`
	Settlement         *LifecycleSettlement `json:",omitempty"`
}

type LifecycleSettlement struct {
	CloseID, EventID    string
	Reason              domain.PositionCloseReason
	NetPnL, EquityAfter decimal.Decimal
}

type LifecycleBooks interface {
	LoadPaperBook(context.Context, strategy.PaperMarketScope) (marketdata.OrderbookSnapshot, error)
}

type LifecycleRuns interface {
	strategy.PaperAdmissionLocker
	LoadPaperRun(context.Context, string) (strategy.PaperRunRecord, error)
}

type SignalLifecycle struct {
	execution     *Service
	runs          LifecycleRuns
	books         LifecycleBooks
	cancellations domain.TicketCancellationRepository
	costs         backtest.CostModel
}

func NewSignalLifecycle(s *Service, runs LifecycleRuns, books LifecycleBooks, cancellations domain.TicketCancellationRepository, costs backtest.CostModel) (*SignalLifecycle, error) {
	if s == nil || s.clock == nil || s.records == nil || s.tickets == nil || s.fills == nil || s.positions == nil || s.closes == nil || s.equity == nil || s.entryAuthorization == nil || s.killSwitch == nil || runs == nil || books == nil || cancellations == nil {
		return nil, fmt.Errorf("paper lifecycle requires fenced execution, journals, cancellations, book source and clock")
	}
	if err := backtest.ValidateCostModel(costs); err != nil {
		return nil, err
	}
	return &SignalLifecycle{execution: s, runs: runs, books: books, cancellations: cancellations, costs: costs}, nil
}

// Advance follows one completed ticket receipt only. Each tick reconstructs
// progress from the immutable journals, never a process-local stage counter.
func (w *SignalLifecycle) Advance(ctx context.Context, validationID string, receipt strategy.PaperRunReceipt) (SignalLifecycleResult, error) {
	if err := ctx.Err(); err != nil {
		return SignalLifecycleResult{}, err
	}
	if err := domain.ValidateTicketCancellationScope(validationID, receipt.TicketID); err != nil {
		return SignalLifecycleResult{}, err
	}
	if err := strategy.ValidatePaperRunID(receipt.RunID); err != nil {
		return SignalLifecycleResult{}, err
	}
	var out SignalLifecycleResult
	err := w.runs.WithPaperAdmissionLock(ctx, validationID, func(ctx context.Context) error {
		run, err := w.runs.LoadPaperRun(ctx, receipt.RunID)
		if err != nil {
			return err
		}
		if run.Receipt == nil || *run.Receipt != receipt || run.Input.ValidationID != validationID || !run.Input.Runtime.TradingEnabled || run.Input.Account.Revision <= 0 || receipt.CompletedAt.After(w.execution.clock.Now()) {
			return fmt.Errorf("paper lifecycle requires the exact completed managed ticket receipt")
		}
		if err := strategy.ValidatePaperRunReceipt(receipt, run.Input); err != nil {
			return err
		}
		out, err = w.advanceLocked(ctx, run)
		return err
	})
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SignalLifecycleResult{}, err
	}
	if out.State == "" {
		return SignalLifecycleResult{}, fmt.Errorf("paper lifecycle missing locked result")
	}
	return out, nil
}

func (w *SignalLifecycle) advanceLocked(ctx context.Context, run strategy.PaperRunRecord) (SignalLifecycleResult, error) {
	s := w.execution
	in, r := run.Input, run.Receipt
	scope := in.Market.Query.Scope
	cancellations := NewTicketCancellationService(s.tickets, w.cancellations, s.clock)
	ticket, err := cancellations.loadTicket(ctx, in.ValidationID, r.TicketID)
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	if ticket.SourceSignalID != r.SignalID || ticket.SourceApprovalID != in.ApprovalID || ticket.DecisionID != r.DecisionID ||
		ticket.Exchange != scope.Exchange || ticket.Category != scope.Category || ticket.Symbol != scope.Symbol || ticket.Interval != scope.Interval ||
		ticket.CreatedAt.Before(in.CreatedAt) || ticket.CreatedAt.After(r.CompletedAt) {
		return SignalLifecycleResult{}, fmt.Errorf("paper lifecycle ticket provenance mismatch")
	}
	status, err := cancellations.inspectTicket(ctx, ticket)
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	fill, filled, err := s.findExistingFillForPaperEntry(ctx, in.ValidationID, r.TicketID)
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	if status.Cancellation != nil {
		if filled {
			return SignalLifecycleResult{}, fmt.Errorf("cancelled paper ticket has a fill")
		}
		return SignalLifecycleResult{State: LifecycleCancelled}, nil
	}
	fillID := defaultPaperEntryFillID(r.TicketID, "")
	positionID := defaultPaperEntryPositionID(r.TicketID, "")
	if !filled {
		quote, err := w.quote(ctx, in.Market)
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		if !quote.ExchangeTime.After(r.CompletedAt) || !quote.ExchangeTime.After(in.Market.Quote.ExchangeTime) {
			return SignalLifecycleResult{State: LifecycleWaiting}, nil
		}
		if quote.LiquidityQuote.LessThan(ticket.Quantity.Mul(quote.Mid)) {
			return SignalLifecycleResult{}, fmt.Errorf("paper entry exceeds current modeled book depth")
		}
		costs := w.costs
		costs.SpreadBPS = quote.SpreadBPS
		entry, err := s.ReconcileTicketFillAtMarket(ctx, ReconcileTicketFillAtMarketRequest{ValidationID: in.ValidationID, TicketID: r.TicketID, FillID: fillID, PositionID: positionID, Liquidity: backtest.LiquidityTaker, MidPrice: quote.Mid, Costs: costs, FilledAt: quote.ExchangeTime})
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		return openLifecycle(entry.Position), nil
	}
	if err := domain.ValidateOrderFill(fill); err != nil {
		return SignalLifecycleResult{}, err
	}
	if fill.FillID != fillID || fill.TicketID != r.TicketID || fill.ValidationID != in.ValidationID || !fill.FilledAt.After(r.CompletedAt) || fill.RecordedAt.After(s.clock.Now()) {
		return SignalLifecycleResult{}, fmt.Errorf("paper lifecycle fill identity or chronology mismatch")
	}
	position, opened, err := s.ensureFillNotOpenedByAnotherPosition(ctx, in.ValidationID, fillID, positionID)
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	if !opened {
		// A committed fill is already exposure, even if entry was revoked since.
		restored, err := s.OpenPosition(ctx, OpenPositionRequest{ValidationID: in.ValidationID, FillID: fillID, PositionID: positionID})
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		return openLifecycle(restored.Position), nil
	}
	if err := domain.ValidateOpenPosition(position); err != nil {
		return SignalLifecycleResult{}, err
	}
	expected, err := domain.NewOpenPosition(domain.OpenPositionInput{PositionID: positionID, Ticket: ticket, Fill: fill, RecordedAt: position.RecordedAt})
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	if position.ValidationID != expected.ValidationID || position.TicketID != expected.TicketID || position.FillID != expected.FillID ||
		position.DecisionID != expected.DecisionID || position.IntentID != expected.IntentID || position.Exchange != expected.Exchange ||
		position.Category != expected.Category || position.Symbol != expected.Symbol || position.Interval != expected.Interval ||
		!position.OpenedAt.Equal(expected.OpenedAt) || position.RecordedAt.After(s.clock.Now()) || position.RecordedAt.Before(fill.RecordedAt) ||
		!position.EntryPrice.Equal(expected.EntryPrice) || !position.EntryFee.Equal(expected.EntryFee) ||
		!position.StopLoss.Equal(expected.StopLoss) || !position.TakeProfit.Equal(expected.TakeProfit) || position.Side != expected.Side || !position.Quantity.Equal(expected.Quantity) {
		return SignalLifecycleResult{}, fmt.Errorf("paper lifecycle position provenance mismatch")
	}
	return w.monitor(ctx, in.Market, position)
}

func (w *SignalLifecycle) quote(ctx context.Context, market strategy.PaperMarketSnapshot) (strategy.PaperMarketQuote, error) {
	b, err := w.books.LoadPaperBook(ctx, market.Query.Scope)
	if err != nil {
		return strategy.PaperMarketQuote{}, fmt.Errorf("load paper lifecycle book: %w", err)
	}
	return strategy.PaperExecutionQuote(b, strategy.PaperMarketQuery{Scope: market.Query.Scope, AsOf: w.execution.clock.Now()}, market.Policy)
}

func openLifecycle(p domain.OpenPosition) SignalLifecycleResult {
	return SignalLifecycleResult{State: LifecycleOpen, FillID: p.FillID, PositionID: p.PositionID}
}

func (w *SignalLifecycle) monitor(ctx context.Context, market strategy.PaperMarketSnapshot, p domain.OpenPosition) (SignalLifecycleResult, error) {
	s := w.execution
	closeID := defaultPaperExitCloseID(p.PositionID, "")
	eventID := defaultPaperExitEventID(closeID, "")
	close, closed, err := s.findExistingCloseForPaperExit(ctx, p.ValidationID, p.PositionID)
	if err != nil {
		return SignalLifecycleResult{}, err
	}
	var event domain.EquityEvent
	if closed {
		if close.CloseID != closeID || close.EntryFillID != p.FillID || close.PositionID != p.PositionID || close.TicketID != p.TicketID || close.ValidationID != p.ValidationID || close.RecordedAt.After(s.clock.Now()) {
			return SignalLifecycleResult{}, fmt.Errorf("paper lifecycle close provenance mismatch")
		}
		accounted, err := s.AccountPositionClose(ctx, AccountPositionCloseRequest{ValidationID: p.ValidationID, CloseID: closeID, EventID: eventID})
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		event = accounted.Event
	} else {
		quote, err := w.quote(ctx, market)
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		reason, triggered := paperExitTriggerReason(p, quote.Mid)
		if !quote.ExchangeTime.After(p.OpenedAt) || !triggered {
			return openLifecycle(p), nil
		}
		if quote.LiquidityQuote.LessThan(p.Quantity.Mul(quote.Mid)) {
			return SignalLifecycleResult{}, fmt.Errorf("paper exit exceeds current modeled book depth; position remains open")
		}
		costs := w.costs
		costs.SpreadBPS = quote.SpreadBPS
		settled, err := s.SettlePositionAtMarket(ctx, SettlePositionAtMarketRequest{ValidationID: p.ValidationID, PositionID: p.PositionID, CloseID: closeID, EventID: eventID, Liquidity: backtest.LiquidityTaker, ExitMidPrice: quote.Mid, Costs: costs, CloseReason: reason, ClosedAt: quote.ExchangeTime})
		if err != nil {
			return SignalLifecycleResult{}, err
		}
		close, event = settled.Close, settled.Event
	}
	if err := domain.ValidateEquityEventForClose(event, close); err != nil {
		return SignalLifecycleResult{}, err
	}
	out := openLifecycle(p)
	out.State = LifecycleSettled
	out.Settlement = &LifecycleSettlement{CloseID: close.CloseID, EventID: event.EventID, Reason: close.CloseReason, NetPnL: close.NetPnL, EquityAfter: event.EquityAfter}
	return out, nil
}
