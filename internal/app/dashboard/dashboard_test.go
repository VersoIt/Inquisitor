package dashboard_test

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	d "github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

type evidence struct {
	d.Reader
	ledger paper.AccountLedger
	report research.Report
}

func (e evidence) Evidence(context.Context, string, time.Time) (paper.AccountLedger, research.Report, error) {
	return e.ledger, e.report, nil
}

func TestDashboardBindsRealizedWindowsToCandidateAndAccount(t *testing.T) {
	at := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	started := at.AddDate(0, 0, -95)
	policy := edge.Policy{Days: 30, MinTrades: 2, MinProfitFactor: decimal.NewFromInt(1), MaxDrawdownPct: decimal.NewFromInt(10)}
	for _, tc := range []struct{ name, status string }{
		{"matched", "NO_ALERT"}, {"blocked", "INSUFFICIENT_DATA"}, {"legacy", "INSUFFICIENT_DATA"}, {"missing_baseline", "INSUFFICIENT_DATA"}, {"loss", "WARNING"},
		{"late_record", ""}, {"overlap", ""}, {"wrong_run", ""}, {"wrong_validation", ""}, {"corrupt_event", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			balance, one := decimal.NewFromInt(100), decimal.NewFromInt(1)
			v := paper.ValidationRecord{ValidationID: "paper_1", RunID: "run_1", Mode: "paper", Status: paper.ValidationStatusRunning, PlannedAt: started, StartedAt: started, InitialBalance: balance, MinimumDays: 30}
			l := paper.AccountLedger{Validation: v, Revision: 3, Inventory: paper.AccountInventory{Tickets: 2, Fills: 2, Positions: 2, Closes: 2, Events: 2}}
			pnl := []int64{4, -2}
			if tc.name == "loss" {
				pnl[1] = -9
			}
			for i, net := range pnl {
				id := strconv.Itoa(i)
				entry, exit := decimal.NewFromInt(100), decimal.NewFromInt(100+net)
				closed := at.AddDate(0, 0, -2+i)
				c := paper.PositionClose{
					CloseID: "c" + id, PositionID: "p" + id, EntryFillID: "f" + id, TicketID: "t" + id, DecisionID: "d" + id, IntentID: "i" + id, ValidationID: v.ValidationID,
					Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1", Side: "LONG", Liquidity: backtest.LiquidityTaker,
					Quantity: one, EntryPrice: entry, EntryNotional: entry, ExitPrice: exit, ExitNotional: exit, ExitMidPrice: exit, GrossPnL: decimal.NewFromInt(net), NetPnL: decimal.NewFromInt(net), Return: decimal.New(net, -2),
					CloseReason: paper.PositionCloseReasonManual, OpenedAt: closed.Add(-time.Hour), ClosedAt: closed, RecordedAt: closed,
				}
				e, err := paper.NewEquityEvent(paper.EquityEventInput{EventID: "e" + id, Close: c, Sequence: i + 1, EquityBefore: balance, RecordedAt: closed})
				if err != nil {
					t.Fatal(err)
				}
				balance = e.EquityAfter
				l.Closes = append(l.Closes, c)
				l.Events = append(l.Events, e)
			}
			r := research.Report{Run: research.ReportRun{RunID: v.RunID, WindowEnd: started}, Result: research.ReportResult{Outcome: research.OutcomeCandidate, RecordedAt: started,
				Metrics: research.Metrics{Trades: 100, ProfitFactorDefined: true, ProfitFactor: "1.5", WinRatePct: 60, MaxDrawdownPct: 4, Expectancy: "2", FeesIncluded: true, SpreadIncluded: true, SlippageIncluded: true}}}
			switch tc.name {
			case "blocked":
				l.Inventory.Tickets++
				l.Inventory.PendingTickets++
			case "legacy":
				l.Inventory.LegacyTrades++
			case "missing_baseline":
				r.Result.Metrics.ProfitFactorDefined = false
			case "late_record":
				r.Result.RecordedAt = started.Add(time.Second)
			case "overlap":
				r.Result.Metrics.TradeActivity = &backtest.TradeActivity{End: started.Add(time.Second)}
			case "wrong_run":
				r.Run.RunID = "other"
			case "wrong_validation":
				l.Validation.ValidationID = "other"
			case "corrupt_event":
				l.Events[0].NetPnL = one
			}
			svc := d.Service{Reader: evidence{ledger: l, report: r}, Policy: policy}
			got, err := svc.Edge(context.Background(), v.ValidationID, at)
			if tc.status == "" {
				if err == nil || !reflect.DeepEqual(got, d.EdgeStatus{}) {
					t.Fatal("unbound evidence returned", got, err)
				}
				return
			}
			if err != nil || got.Status != tc.status {
				t.Fatal(got, err)
			}
			if tc.name == "legacy" {
				if len(got.Windows) != 0 {
					t.Fatal("mixed ledgers", got)
				}
				return
			}
			if len(got.Windows) != 3 || got.Windows[1].Status != tc.status {
				t.Fatal(got)
			}
			if tc.name == "matched" && (got.Windows[1].ProfitFactorDelta.String() != "0.5" || got.Windows[1].ExpectancyDeltaQuote.String() != "-1") {
				t.Fatal(got)
			}
		})
	}
}
