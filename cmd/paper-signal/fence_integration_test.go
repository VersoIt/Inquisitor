package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
	"github.com/shopspring/decimal"
)

type fenceFixture struct {
	db     *sql.DB
	cfg    *config.Config
	at     time.Time
	req    appstrategy.RunSourcedPaperRequest
	runner runner
}

type fenceSQLWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertFenceTicket(ctx context.Context, w fenceSQLWriter, table string, t paper.OrderTicket) error {
	_, err := w.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s(ticket_id,validation_id,decision_id,intent_id,exchange,category,symbol,interval,side,quantity,entry_price,stop_loss,take_profit,leverage,max_loss,confidence,reason,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, table), t.TicketID, t.ValidationID, t.DecisionID, t.IntentID, t.Exchange, t.Category, t.Symbol, t.Interval, string(t.Side), t.Quantity.String(), t.EntryPrice.String(), t.StopLoss.String(), t.TakeProfit.String(), t.Leverage.String(), t.MaxLoss.String(), t.Confidence, t.Reason, t.CreatedAt)
	return err
}

func newFenceFixture(t *testing.T) *fenceFixture {
	t.Helper()
	db, dsn := testutil.IsolatedPostgres(t)
	if _, err := postgres.ApplyMigrations(context.Background(), db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	q, _, facts := testutil.PaperMarket()
	// Keep the normal fine step: sizing itself must now leave cost headroom.
	testutil.StorePaperMarket(t, db, facts)
	a := testutil.PaperApproval(t)
	testutil.StorePaperApproval(t, db, a)
	t.Setenv("DATABASE_DSN", dsn)
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Trading.Enabled = true
	cfg.Research.MinTrades = 100
	s, err := buildRunner(db, cfg, clock.FixedClock{Time: q.AsOf}, 24*time.Hour, decimal.NewFromInt(2), decimal.NewFromInt(2))
	if err != nil {
		t.Fatal(err)
	}
	return &fenceFixture{db: db, cfg: cfg, at: q.AsOf, runner: s, req: appstrategy.RunSourcedPaperRequest{RunID: "fenced-run", ApprovalID: a.Grant.ApprovalID, ValidationID: a.Grant.ValidationID, Scope: q.Scope}}
}

func (f *fenceFixture) revision(t *testing.T) int64 {
	t.Helper()
	var revision int64
	if err := f.db.QueryRowContext(context.Background(), "SELECT ledger_revision FROM paper_validation_records WHERE validation_id=$1", f.req.ValidationID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func (f *fenceFixture) prepare(t *testing.T, ids ...string) []paper.OrderTicket {
	t.Helper()
	ctx := context.Background()
	if _, err := f.db.ExecContext(ctx, `CREATE OR REPLACE FUNCTION stop_fence_ticket() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fence fixture interrupted ticket'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(ctx, `CREATE TRIGGER z_stop_fence_ticket BEFORE INSERT ON paper_order_tickets FOR EACH ROW EXECUTE FUNCTION stop_fence_ticket()`); err != nil {
		t.Fatal(err)
	}
	var tickets []paper.OrderTicket
	for _, id := range ids {
		req := f.req
		req.RunID = id
		if _, err := f.runner.Run(ctx, req); err == nil || !strings.Contains(err.Error(), "fence fixture interrupted ticket") {
			t.Fatal("expected interruption after risk commit", err)
		}
		record, err := postgres.NewPaperRunRepository(f.db).LoadPaperRun(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if record.Input.Account.Revision != f.revision(t) || record.Receipt != nil {
			t.Fatal("source revision was not frozen")
		}
		e, err := postgres.NewPaperSignalRiskRepository(f.db).LoadPaperRiskEvaluation(ctx, strategy.PaperRunSignalID(id))
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.cfg.PaperApprovalPolicy()
		if err != nil {
			t.Fatal(err)
		}
		a, err := appstrategy.NewApprovalService(postgres.NewStrategyApprovalRepository(f.db), clock.FixedClock{Time: f.at}, p)
		if err != nil {
			t.Fatal(err)
		}
		approval, err := a.Resolve(ctx, req.ApprovalID, strategy.MarketContext{Now: f.at, Mode: e.Context.Input.Runtime.Mode, Regime: e.Context.Regime})
		if err != nil {
			t.Fatal(err)
		}
		ticket, err := strategy.NewPaperSignalTicket(e, approval, f.at)
		if err != nil {
			t.Fatal(err)
		}
		tickets = append(tickets, ticket)
	}
	if _, err := f.db.ExecContext(ctx, "DROP TRIGGER z_stop_fence_ticket ON paper_order_tickets"); err != nil {
		t.Fatal(err)
	}
	return tickets
}

func TestPaperAccountFenceProtectsAdmissionWithoutAdvisoryLock(t *testing.T) {
	for _, scenario := range []string{"concurrent decisions", "changed revision", "legacy bypass", "revoked", "foreign scope", "changed quantity", "changed stop", "changed target", "changed leverage", "changed ticket ID", "old input has no revision"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			before := f.revision(t)
			tickets := f.prepare(t, "prepared-a", "prepared-b")
			repo := postgres.NewPaperOrderTicketRepository(f.db)
			if scenario == "concurrent decisions" {
				start := make(chan struct{})
				results := make(chan error, 2)
				var wg sync.WaitGroup
				for _, ticket := range tickets {
					wg.Add(1)
					go func(ticket paper.OrderTicket) {
						defer wg.Done()
						<-start
						bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
						defer cancel()
						_, err := repo.RecordOrderTicket(bounded, ticket)
						results <- err
					}(ticket)
				}
				close(start)
				wg.Wait()
				close(results)
				successes := 0
				for err := range results {
					if err == nil {
						successes++
					} else if !strings.Contains(err.Error(), "managed paper ticket requires") {
						t.Fatal("unexpected race failure", err)
					}
				}
				var count int
				if err := f.db.QueryRowContext(ctx, "SELECT count(*) FROM paper_order_tickets").Scan(&count); err != nil {
					t.Fatal(err)
				}
				if successes != 1 || count != 1 || f.revision(t) != before+1 {
					t.Fatalf("fence race successes=%d tickets=%d revision=%d", successes, count, f.revision(t))
				}
				return
			}
			ticket := tickets[0]
			switch scenario {
			case "changed revision":
				if _, err := f.db.ExecContext(ctx, "UPDATE paper_validation_records SET minimum_days=minimum_days+1 WHERE validation_id=$1", f.req.ValidationID); err != nil {
					t.Fatal(err)
				}
			case "legacy bypass":
				e, err := postgres.NewPaperSignalRiskRepository(f.db).LoadPaperRiskEvaluation(ctx, ticket.SourceSignalID)
				if err != nil {
					t.Fatal(err)
				}
				audit := e.Audit
				audit.DecisionID += "_legacy"
				if _, err := postgres.NewRiskDecisionRepository(f.db).RecordDecision(ctx, audit); err != nil {
					t.Fatal(err)
				}
				ticket.DecisionID = audit.DecisionID
				ticket.TicketID = "legacy_ticket"
				ticket.SourceSignalID = ""
				ticket.SourceApprovalID = ""
			case "revoked":
				if _, err := postgres.NewStrategyApprovalRepository(f.db).RevokePaperApproval(ctx, f.req.ApprovalID, strategy.ApprovalRevocation{RevokedAt: f.at, RevokedBy: "operator", Reason: "stop"}); err != nil {
					t.Fatal(err)
				}
			case "foreign scope":
				ticket.Symbol = "ETHUSDT"
			case "changed quantity":
				ticket.Quantity = ticket.Quantity.Mul(decimal.NewFromInt(2))
				ticket.MaxLoss = ticket.MaxLoss.Mul(decimal.NewFromInt(2))
			case "changed stop":
				ticket.StopLoss = ticket.StopLoss.Sub(decimal.NewFromInt(1))
				ticket.MaxLoss = ticket.EntryPrice.Sub(ticket.StopLoss).Abs().Mul(ticket.Quantity)
			case "changed target":
				ticket.TakeProfit = ticket.TakeProfit.Add(decimal.NewFromInt(1))
			case "changed leverage":
				ticket.Leverage = decimal.NewFromInt(2)
			case "changed ticket ID":
				ticket.TicketID = "another-ticket"
			case "old input has no revision":
				if _, err := f.db.ExecContext(ctx, `UPDATE paper_signal_runs SET input_json=input_json#-'{Account,Revision}'`); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := repo.RecordOrderTicket(ctx, ticket); err == nil || !strings.Contains(err.Error(), "managed paper") {
				t.Fatal("managed admission bypassed fence", err)
			}
			want := before
			if scenario == "changed revision" {
				want++
			}
			if f.revision(t) != want {
				t.Fatal("rejected write advanced revision")
			}
		})
	}
}

func TestPaperRunFreezeRejectsStaleAndUnrevisionedAccount(t *testing.T) {
	for _, scenario := range []string{"stale", "no revision", "blocked inventory"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFenceFixture(t)
			f.prepare(t, "prepared")
			ctx := context.Background()
			runs := postgres.NewPaperRunRepository(f.db)
			record, err := runs.LoadPaperRun(ctx, "prepared")
			if err != nil {
				t.Fatal(err)
			}
			in := record.Input
			in.RunID = "another-run"
			switch scenario {
			case "stale":
				if _, err := f.db.ExecContext(ctx, "UPDATE paper_validation_records SET initial_balance=initial_balance+1 WHERE validation_id=$1", f.req.ValidationID); err != nil {
					t.Fatal(err)
				}
			case "no revision":
				in.Account.Revision = 0
			case "blocked inventory":
				ticket := f.prepare(t, "inventory-ticket")[0]
				if _, err := postgres.NewPaperOrderTicketRepository(f.db).RecordOrderTicket(ctx, ticket); err != nil {
					t.Fatal(err)
				}
				// Even a fabricated current revision cannot turn exposed inventory flat.
				in.Account.Revision = f.revision(t)
			}
			in, err = strategy.NewPaperRunInput(in)
			if err != nil {
				t.Fatal(err)
			}
			if err := runs.RecordPaperRunInput(ctx, in); err == nil || !strings.Contains(err.Error(), "paper run requires") {
				t.Fatal("invalid freeze admitted", err)
			}
		})
	}
}

func TestManagedPaperRefusesLegacySimulationBeforeAnyWrite(t *testing.T) {
	f := newFenceFixture(t)
	f.prepare(t, "managed")
	before := f.revision(t)
	_, err := f.db.ExecContext(context.Background(), "INSERT INTO paper_validation_trades(validation_id,trade_id) VALUES($1,'legacy-bypass')", f.req.ValidationID)
	if err == nil || !strings.Contains(err.Error(), "managed paper validation cannot accept legacy simulation trades") {
		t.Fatal("legacy simulation did not hit managed guard", err)
	}
	if f.revision(t) != before {
		t.Fatal("refused simulation changed revision")
	}
}

func TestPaperAccountFenceRollbackRetriesAndSchemaBinding(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	ticket := f.prepare(t, "prepared")[0]
	before := f.revision(t)
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertFenceTicket(ctx, tx, "paper_order_tickets", ticket); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if f.revision(t) != before {
		t.Fatal("rolled back change advanced revision")
	}
	// Trigger functions resolve their own schema even when a qualified raw writer
	// uses another search_path, instead of looking for application tables there.
	var scope string
	if err := f.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&scope); err != nil {
		t.Fatal(err)
	}
	conn, err := f.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET search_path=pg_catalog"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), fmt.Sprintf("SET search_path=%q", scope))
	if err := insertFenceTicket(ctx, conn, fmt.Sprintf("%q.paper_order_tickets", scope), ticket); err != nil {
		t.Fatal("qualified admission could not resolve its source schema", err)
	}
	if f.revision(t) != before+1 {
		t.Fatal("actual insert did not advance revision")
	}
	repo := postgres.NewPaperOrderTicketRepository(f.db)
	if _, err := repo.RecordOrderTicket(ctx, ticket); err != nil {
		t.Fatal("exact retry rejected", err)
	}
	if _, err := f.db.ExecContext(ctx, "UPDATE paper_order_tickets SET reason=reason WHERE ticket_id=$1", ticket.TicketID); err != nil {
		t.Fatal(err)
	}
	if f.revision(t) != before+1 {
		t.Fatal("duplicate/no-op advanced revision")
	}
	if _, err := f.db.ExecContext(ctx, "UPDATE paper_validation_records SET ledger_revision=1 WHERE validation_id=$1", f.req.ValidationID); err == nil {
		t.Fatal("revision decrease accepted")
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("UPDATE %q.paper_order_tickets SET reason=reason||' audited' WHERE ticket_id=$1", scope), ticket.TicketID); err != nil {
		t.Fatal("trigger schema binding failed", err)
	}
	if f.revision(t) != before+2 {
		t.Fatal("qualified writer bypassed revision")
	}
}

func TestPaperFreezeAndLegacyAdmissionSerializeInBothOrders(t *testing.T) {
	for _, order := range []string{"freeze first", "legacy first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			before := f.revision(t)
			riskFixture := testutil.PaperRisk(t)
			if _, err := postgres.NewStrategySignalRepository(f.db).RecordSignal(ctx, riskFixture.Signal); err != nil {
				t.Fatal(err)
			}
			e := riskFixture.Evaluation(t)
			if _, _, err := postgres.NewPaperSignalRiskRepository(f.db).SavePaperRiskEvaluation(ctx, e); err != nil {
				t.Fatal(err)
			}
			approval, err := strategy.ResolvePaperAuthorization(strategy.PaperAuthorization{Grant: riskFixture.Approval.Grant, Evidence: riskFixture.Approval.Evidence}, riskFixture.Approval.Policy, e.Context.Input.Runtime.Mode, e.Context.Regime.Symbol, e.Context.Regime.Interval, e.Context.Regime.Regime, f.at)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := strategy.NewPaperSignalTicket(e, approval, f.at)
			if err != nil {
				t.Fatal(err)
			}
			account, err := apppaper.NewAccountSnapshotService(postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: f.at}).Snapshot(ctx, f.req.ValidationID)
			if err != nil {
				t.Fatal(err)
			}
			in := testutil.PaperRun(t)
			in.RunID = "freeze-legacy-race"
			in.Account = account
			in, err = strategy.NewPaperRunInput(in)
			if err != nil {
				t.Fatal(err)
			}
			freeze := func() error { return postgres.NewPaperRunRepository(f.db).RecordPaperRunInput(ctx, in) }
			legacy := func() error {
				_, err := postgres.NewPaperOrderTicketRepository(f.db).RecordOrderTicket(ctx, ticket)
				return err
			}
			var freezeErr, legacyErr error
			switch order {
			case "freeze first":
				freezeErr = freeze()
				legacyErr = legacy()
			case "legacy first":
				legacyErr = legacy()
				freezeErr = freeze()
			case "concurrent":
				var wg sync.WaitGroup
				start := make(chan struct{})
				wg.Add(2)
				go func() { defer wg.Done(); <-start; freezeErr = freeze() }()
				go func() { defer wg.Done(); <-start; legacyErr = legacy() }()
				close(start)
				wg.Wait()
			}
			if (freezeErr == nil) == (legacyErr == nil) {
				t.Fatalf("admission race admitted both/neither: freeze=%v legacy=%v", freezeErr, legacyErr)
			}
			if freezeErr != nil && !strings.Contains(freezeErr.Error(), "paper run requires a current revisioned account") {
				t.Fatal("unexpected freeze failure", freezeErr)
			}
			if legacyErr != nil && !strings.Contains(legacyErr.Error(), "managed paper ticket requires") {
				t.Fatal("unexpected legacy failure", legacyErr)
			}
			want := before
			if legacyErr == nil {
				want++
			}
			if f.revision(t) != want {
				t.Fatal("race revision mismatch")
			}
		})
	}
}

func TestPaperFenceUpgradePreservesPreFenceHistoricalReceipt(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	ctx := context.Background()
	dir := t.TempDir()
	migrations, err := postgres.LoadMigrations(filepath.Join("..", "..", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Version >= "030" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, m.Name), []byte(m.SQL), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := postgres.ApplyMigrations(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	testutil.StorePaperApproval(t, db, testutil.PaperApproval(t))
	repo := postgres.NewPaperRunRepository(db)
	in := testutil.PaperRun(t)
	in.Account.Revision = 0
	in, err = strategy.NewPaperRunInput(in)
	if err != nil {
		t.Fatal(err)
	}
	if in.Account.Revision != 0 {
		t.Fatal("legacy fixture unexpectedly has a revision")
	}
	if err := repo.RecordPaperRunInput(ctx, in); err != nil {
		t.Fatal(err)
	}
	receipt := strategy.PaperRunReceipt{RunID: in.RunID, InputSHA256: in.SHA256, Outcome: "NO_TRADE", SignalID: strategy.PaperRunSignalID(in.RunID), CompletedAt: in.CreatedAt}
	if _, err := repo.RecordPaperRunReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.LoadPaperRun(ctx, in.RunID)
	if err != nil || loaded.Input.SHA256 != in.SHA256 || loaded.Input.Account.Revision != 0 || loaded.Receipt == nil || *loaded.Receipt != receipt {
		t.Fatalf("upgrade invalidated history %+v %v", loaded, err)
	}
}

func TestManagedPaperLifecycleRemainsRecoverableAfterRevocation(t *testing.T) {
	f := newFenceFixture(t)
	ctx := context.Background()
	before := f.revision(t)
	run, err := f.runner.Run(ctx, f.req)
	if err != nil {
		t.Fatal(err)
	}
	if f.revision(t) != before+1 {
		t.Fatal("unexpected ticket revision")
	}
	e, err := postgres.NewPaperSignalRiskRepository(f.db).LoadPaperRiskEvaluation(ctx, run.Receipt.SignalID)
	if err != nil || e.Context.Policy.EntryCosts == nil || !e.Audit.Decision.FinalQuantity.Equal(decimal.RequireFromString("0.598")) {
		t.Fatalf("cost-aware fine-step sizing was not persisted %+v %v", e, err)
	}
	riskPolicy, err := f.cfg.TradeRiskPolicy()
	if err != nil {
		t.Fatal(err)
	}
	approvalPolicy, err := f.cfg.PaperApprovalPolicy()
	if err != nil {
		t.Fatal(err)
	}
	approvals, err := appstrategy.NewApprovalService(postgres.NewStrategyApprovalRepository(f.db), clock.FixedClock{Time: f.at}, approvalPolicy)
	if err != nil {
		t.Fatal(err)
	}
	guard := appstrategy.NewPaperEntryAuthorization(approvals, postgres.NewPaperSignalRiskRepository(f.db), clock.FixedClock{Time: f.at}, riskPolicy, true)
	service := func(at time.Time) *apppaper.Service {
		runs := postgres.NewResearchRunRepository(f.db)
		return apppaper.NewService(runs, runs, apppaper.WithClock(clock.FixedClock{Time: at}), apppaper.WithValidationRecordRepository(postgres.NewPaperValidationRepository(f.db)), apppaper.WithOrderTicketRepository(postgres.NewPaperOrderTicketRepository(f.db)), apppaper.WithOrderFillRepository(postgres.NewPaperOrderFillRepository(f.db)), apppaper.WithOpenPositionRepository(postgres.NewPaperOpenPositionRepository(f.db)), apppaper.WithPositionCloseRepository(postgres.NewPaperPositionCloseRepository(f.db)), apppaper.WithEquityEventRepository(postgres.NewPaperEquityEventRepository(f.db)), apppaper.WithKillSwitchRepository(postgres.NewRiskKillSwitchRepository(f.db)), apppaper.WithEntryAuthorization(guard))
	}
	costs := backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(2), SlippageBPS: decimal.NewFromInt(3), SlippageConservativeFactor: decimal.RequireFromString("1.5")}
	entry := apppaper.ReconcileTicketFillAtMarketRequest{FillID: "fenced-fill", PositionID: "fenced-position", TicketID: run.Receipt.TicketID, ValidationID: f.req.ValidationID, Liquidity: backtest.LiquidityTaker, MidPrice: decimal.NewFromInt(100), Costs: costs, FilledAt: f.at}
	if _, err := service(f.at).ReconcileTicketFillAtMarket(ctx, entry); err != nil {
		t.Fatal("managed entry failed", err)
	}
	if f.revision(t) != before+3 {
		t.Fatal("fill/position revisions not advanced")
	}
	if _, err := service(f.at).ReconcileTicketFillAtMarket(ctx, entry); err != nil {
		t.Fatal("managed entry retry failed", err)
	}
	if f.revision(t) != before+3 {
		t.Fatal("entry retry advanced revision")
	}
	if _, err := postgres.NewStrategyApprovalRepository(f.db).RevokePaperApproval(ctx, f.req.ApprovalID, strategy.ApprovalRevocation{RevokedAt: f.at, RevokedBy: "operator", Reason: "stop new exposure"}); err != nil {
		t.Fatal(err)
	}
	closedAt := f.at.Add(10 * time.Minute)
	exit := apppaper.SettlePositionAtMarketRequest{EventID: "fenced-equity", CloseID: "fenced-close", PositionID: entry.PositionID, ValidationID: f.req.ValidationID, Liquidity: backtest.LiquidityTaker, ExitMidPrice: decimal.NewFromInt(108), Costs: costs, CloseReason: paper.PositionCloseReasonTakeProfit, ClosedAt: closedAt}
	first, err := service(closedAt).SettlePositionAtMarket(ctx, exit)
	if err != nil {
		t.Fatal("revoked strategy blocked exit", err)
	}
	if f.revision(t) != before+5 {
		t.Fatal("close/equity revisions not advanced")
	}
	again, err := service(closedAt.Add(time.Hour)).SettlePositionAtMarket(ctx, exit)
	if err != nil || again.Event.EventID != first.Event.EventID || f.revision(t) != before+5 {
		t.Fatal("settlement retry changed accounting", err)
	}
	account, err := apppaper.NewAccountSnapshotService(postgres.NewPaperAccountRepository(f.db), clock.FixedClock{Time: closedAt.Add(time.Hour)}).Snapshot(ctx, f.req.ValidationID)
	if err != nil || !account.FlatLedgerReady || account.Revision != before+5 {
		t.Fatalf("managed ledger not reconciled %+v %v", account, err)
	}
}

func TestManagedPaperFillRequiresCompletionAndCurrentAccount(t *testing.T) {
	for _, scenario := range []string{"unfinished run", "account changed", "foreign scope", "concurrent exact fills"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFenceFixture(t)
			ctx := context.Background()
			ticket := f.prepare(t, f.req.RunID)[0]
			if _, err := postgres.NewPaperOrderTicketRepository(f.db).RecordOrderTicket(ctx, ticket); err != nil {
				t.Fatal(err)
			}
			if scenario != "unfinished run" {
				if _, err := f.runner.Run(ctx, f.req); err != nil {
					t.Fatal("complete own pending run", err)
				}
			}
			costs := backtest.CostModel{MakerFeeBPS: decimal.NewFromInt(2), TakerFeeBPS: decimal.NewFromInt(5), SpreadBPS: decimal.NewFromInt(2), SlippageBPS: decimal.NewFromInt(3), SlippageConservativeFactor: decimal.RequireFromString("1.5")}
			price, err := backtest.EvaluateFill(backtest.FillInput{Direction: backtest.DirectionLong, Role: backtest.FillRoleEntry, Time: f.at, MidPrice: decimal.NewFromInt(100), Quantity: ticket.Quantity, Liquidity: backtest.LiquidityTaker, Costs: costs})
			if err != nil {
				t.Fatal(err)
			}
			fill, err := paper.NewOrderFill(paper.OrderFillInput{FillID: "managed-fill", Ticket: ticket, Liquidity: backtest.LiquidityTaker, MidPrice: price.MidPrice, ExecutedPrice: price.ExecutedPrice, Fee: price.Fee, FeeBPS: price.FeeBPS, SpreadBPS: price.SpreadBPS, SlippageBPS: price.SlippageBPS, FilledAt: f.at, RecordedAt: f.at})
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "account changed" {
				if _, err := f.db.ExecContext(ctx, "UPDATE paper_validation_records SET initial_balance=initial_balance+1 WHERE validation_id=$1", f.req.ValidationID); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "foreign scope" {
				fill.Symbol = "ETHUSDT"
			}
			before := f.revision(t)
			repo := postgres.NewPaperOrderFillRepository(f.db)
			if scenario == "concurrent exact fills" {
				start := make(chan struct{})
				results := make(chan paper.OrderFillStats, 2)
				failures := make(chan error, 2)
				var wg sync.WaitGroup
				for i := 0; i < 2; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
						defer cancel()
						stats, err := repo.RecordOrderFill(bounded, fill)
						results <- stats
						failures <- err
					}()
				}
				close(start)
				wg.Wait()
				close(results)
				close(failures)
				for err := range failures {
					if err != nil {
						t.Fatal("concurrent exact fill failed", err)
					}
				}
				inserted, skipped := 0, 0
				for stats := range results {
					inserted += stats.Inserted
					skipped += stats.Skipped
				}
				if inserted != 1 || skipped != 1 || f.revision(t) != before+1 {
					t.Fatal("concurrent fill was duplicated or changed revision twice")
				}
			} else {
				if _, err := repo.RecordOrderFill(ctx, fill); err == nil || !strings.Contains(err.Error(), "managed paper fill requires") {
					t.Fatal("managed fill bypassed account/completion fence", err)
				}
				if f.revision(t) != before {
					t.Fatal("blocked fill advanced revision")
				}
			}
		})
	}
}
