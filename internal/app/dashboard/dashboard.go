// Package dashboard defines read models for the local monitoring API.
package dashboard

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

var ErrNotFound = errors.New("dashboard record not found")

const MaxLimit = 100

type Collection string

const (
	Hypotheses    Collection = "hypotheses"
	Reports       Collection = "reports"
	Paper         Collection = "paper"
	Positions     Collection = "paper/positions"
	Live          Collection = "live"
	LivePositions Collection = "live/positions"
	LiveAccounts  Collection = "live/accounts"
	LiveRuns      Collection = "live/runs"
	Decisions     Collection = "risk/decisions"
	Switches      Collection = "risk/kill-switch"
)

type Query struct {
	Collection Collection
	Limit      int
	Before     int64
}

type Row struct {
	ID int64 `json:"id,string"`
}

func (r Row) Cursor() int64 { return r.ID }

type Item interface{ Cursor() int64 }
type Page struct {
	Items      []Item `json:"items"`
	NextBefore string `json:"next_before,omitempty"`
}

type Hypothesis struct {
	Row
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Status      string    `json:"status"`
	SHA256      string    `json:"content_sha256"`
	ImportedAt  time.Time `json:"imported_at"`
	LastRunID   *string   `json:"last_run_id"`
	LastOutcome *string   `json:"last_outcome"`
}

type ReportSummary struct {
	Row
	RunID      string    `json:"run_id"`
	Hypothesis string    `json:"hypothesis"`
	Version    string    `json:"version"`
	Status     string    `json:"final_status"`
	Outcome    string    `json:"outcome"`
	RecordedAt time.Time `json:"recorded_at"`
}
type Validation struct {
	Row
	ValidationID    string     `json:"validation_id"`
	RunID           string     `json:"run_id"`
	Status          string     `json:"status"`
	PlannedAt       time.Time  `json:"planned_at"`
	InitialBalance  string     `json:"initial_balance"`
	LastEquity      *string    `json:"last_realized_equity"`
	LastClose       *time.Time `json:"last_accounted_close"`
	ActivePositions int        `json:"active_positions"`
	LegacyTrades    int        `json:"legacy_trades"`
	UnrevokedGrants int        `json:"unrevoked_grants"`
}
type Position struct {
	Row
	PositionID   string    `json:"position_id"`
	ValidationID string    `json:"validation_id"`
	Symbol       string    `json:"symbol"`
	Side         string    `json:"side"`
	Quantity     string    `json:"quantity"`
	EntryPrice   string    `json:"entry_price"`
	OpenRisk     string    `json:"open_risk"`
	OpenedAt     time.Time `json:"opened_at"`
}
type Order struct {
	Row
	SubmissionID    string     `json:"submission_id"`
	Symbol          string     `json:"symbol"`
	Side            string     `json:"side"`
	Quantity        string     `json:"quantity"`
	SubmittedAt     time.Time  `json:"submitted_at"`
	Acknowledgement *string    `json:"acknowledgement"`
	ExchangeStatus  *string    `json:"exchange_status"`
	Filled          *string    `json:"filled_quantity"`
	ObservedAt      *time.Time `json:"observed_at"`
}
type LivePosition struct {
	Row
	Exchange      string    `json:"exchange"`
	Category      string    `json:"category"`
	Symbol        string    `json:"symbol"`
	Open          bool      `json:"open"`
	Side          string    `json:"side"`
	Size          string    `json:"size"`
	Value         string    `json:"position_value"`
	Mark          string    `json:"mark_price"`
	UnrealisedPnL string    `json:"unrealised_pnl"`
	ObservedAt    time.Time `json:"observed_at"`
}

type LiveAccount struct {
	Row
	Exchange   string    `json:"exchange"`
	Type       string    `json:"account_type"`
	Equity     string    `json:"equity"`
	Available  string    `json:"available_balance"`
	ObservedAt time.Time `json:"observed_at"`
}

type LiveRun struct {
	Row
	RunID            string     `json:"run_id"`
	Status           string     `json:"status"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at"`
	PreflightChecked bool       `json:"preflight_checked"`
	PreflightReady   bool       `json:"preflight_ready"`
	StopReason       string     `json:"stop_reason"`
}

type Decision struct {
	Row
	DecisionID string    `json:"decision_id"`
	Strategy   string    `json:"strategy"`
	Mode       string    `json:"mode"`
	Symbol     string    `json:"symbol"`
	Approved   bool      `json:"approved"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}
type Switch struct {
	Row
	EventID   string    `json:"event_id"`
	Active    bool      `json:"active"`
	Current   bool      `json:"current"`
	Source    string    `json:"source"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

type Reader interface {
	List(context.Context, Query) ([]Item, error)
	Report(context.Context, string, time.Time) (research.Report, error)
	Evidence(context.Context, string, time.Time) (paper.AccountLedger, research.Report, error)
}

type Service struct {
	Reader       Reader
	Policy       edge.Policy
	EdgeDisabled bool
}

func (s Service) List(ctx context.Context, q Query) (Page, error) {
	if q.Limit < 1 || q.Limit > MaxLimit || q.Before < 0 {
		return Page{}, fmt.Errorf("invalid dashboard page")
	}
	items, err := s.Reader.List(ctx, q)
	if err != nil {
		return Page{}, err
	}
	if items == nil {
		items = []Item{}
	}
	page := Page{Items: items}
	if len(items) > q.Limit {
		page.Items = items[:q.Limit]
		page.NextBefore = strconv.FormatInt(page.Items[q.Limit-1].Cursor(), 10)
	}
	return page, nil
}

type EdgeStatus struct {
	Scope        string         `json:"scope"`
	ValidationID string         `json:"validation_id"`
	RunID        string         `json:"run_id"`
	AsOf         time.Time      `json:"as_of"`
	Policy       edge.Policy    `json:"policy"`
	Status       string         `json:"status"`
	Blockers     []string       `json:"blockers"`
	Baseline     *edge.Baseline `json:"backtest"`
	Windows      []edge.Window  `json:"windows"`
}

func (s Service) Edge(ctx context.Context, id string, at time.Time) (EdgeStatus, error) {
	if s.EdgeDisabled {
		return EdgeStatus{Scope: "paper_realized", ValidationID: id, AsOf: at.UTC(), Status: "DISABLED", Blockers: []string{"edge_monitoring_disabled"}, Windows: []edge.Window{}}, nil
	}
	ledger, report, err := s.Reader.Evidence(ctx, id, at)
	if err != nil {
		return EdgeStatus{}, err
	}
	v := ledger.Validation
	if v.ValidationID != id || v.RunID != report.Run.RunID || report.Result.RecordedAt.After(v.PlannedAt) || report.Run.WindowEnd.After(v.PlannedAt) {
		return EdgeStatus{}, fmt.Errorf("paper baseline identity or chronology mismatch")
	}
	if a := report.Result.Metrics.TradeActivity; a != nil && a.End.After(v.PlannedAt) {
		return EdgeStatus{}, fmt.Errorf("backtest exits overlap paper period")
	}
	snapshot, err := paper.BuildAccountSnapshot(ledger, at)
	if err != nil {
		return EdgeStatus{}, err
	}
	out := EdgeStatus{Scope: "paper_realized", ValidationID: id, RunID: v.RunID, AsOf: at.UTC(), Policy: s.Policy, Blockers: snapshot.Blockers, Status: "INSUFFICIENT_DATA", Windows: []edge.Window{}}
	if snapshot.Inventory.LegacyTrades > 0 || snapshot.Inventory.Closes != snapshot.Inventory.Events {
		return out, nil
	}
	m := report.Result.Metrics
	if report.Result.Outcome == research.OutcomeCandidate && m.Trades > 0 && m.ProfitFactorDefined && m.Expectancy != "" && m.WinRatePct > 0 && m.WinRatePct < 100 && m.MaxDrawdownPct > 0 && m.FeesIncluded && m.SpreadIncluded && m.SlippageIncluded {
		pf, err := decimal.NewFromString(m.ProfitFactor)
		if err != nil {
			return EdgeStatus{}, err
		}
		exp, err := decimal.NewFromString(m.Expectancy)
		if err != nil {
			return EdgeStatus{}, err
		}
		out.Baseline = &edge.Baseline{Trades: m.Trades, ProfitFactor: pf, ExpectancyQuote: exp, WinRatePct: decimal.NewFromFloat(m.WinRatePct), MaxDrawdownPct: decimal.NewFromFloat(m.MaxDrawdownPct)}
	}
	closes := make([]edge.Close, len(ledger.Events))
	for i, e := range ledger.Events {
		if e.Sequence != i+1 {
			return EdgeStatus{}, fmt.Errorf("paper events out of order")
		}
		closes[i] = edge.Close{At: e.OccurredAt, NetPnL: e.NetPnL}
	}
	out.Windows, err = edge.Evaluate(ctx, s.Policy, out.Baseline, v.InitialBalance, v.StartedAt, at, closes)
	if err != nil {
		return EdgeStatus{}, err
	}
	for i := range out.Windows {
		w := &out.Windows[i]
		if !snapshot.FlatLedgerReady && w.Status == "NO_ALERT" {
			w.Status = "INSUFFICIENT_DATA"
			w.Reasons = append(w.Reasons, "account_blocked")
		}
		if w.Days == s.Policy.Days {
			out.Status = w.Status
		}
	}
	return out, nil
}
