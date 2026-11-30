package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func cancellationCLIFixture(t *testing.T) (*sql.DB, paper.OrderTicket, dependencies) {
	t.Helper()
	ctx := context.Background()
	db, dsn := testutil.IsolatedPostgres(t)
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	f := testutil.PaperRisk(t)
	testutil.StorePaperApproval(t, db, f.Approval)
	if _, err := postgres.NewStrategySignalRepository(db).RecordSignal(ctx, f.Signal); err != nil {
		t.Fatal(err)
	}
	e := f.Evaluation(t)
	if _, _, err := postgres.NewPaperSignalRiskRepository(db).SavePaperRiskEvaluation(ctx, e); err != nil {
		t.Fatal(err)
	}
	a, err := strategy.ResolvePaperAuthorization(strategy.PaperAuthorization{Grant: f.Approval.Grant, Evidence: f.Approval.Evidence}, f.Approval.Policy, e.Context.Input.Runtime.Mode, e.Context.Regime.Symbol, e.Context.Regime.Interval, e.Context.Regime.Regime, f.Approval.Now)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := strategy.NewPaperSignalTicket(e, a, f.Approval.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.NewPaperOrderTicketRepository(db).RecordOrderTicket(ctx, ticket); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAPER_CANCEL_TEST_DSN", dsn)
	d := dependencies{clock: clock.FixedClock{Time: f.Approval.Now}, lookupEnv: func(name string) (string, bool) {
		if name != "PAPER_CANCEL_TEST_DSN" {
			t.Fatalf("unexpected environment access %q", name)
		}
		return dsn, true
	}}
	return db, ticket, d
}

func TestPaperCancelCLIReadWriteRecoveryAgainstPostgres(t *testing.T) {
	db, ticket, d := cancellationCLIFixture(t)
	args := []string{"-ticket-id", ticket.TicketID, "-validation-id", ticket.ValidationID, "-dsn-env", "PAPER_CANCEL_TEST_DSN"}
	var out bytes.Buffer
	if err := run(context.Background(), args, &out, d); err != nil {
		t.Fatal(err)
	}
	var artifact struct {
		Action       string
		Cancellation *apppaper.CancelTicketResult
		State        *apppaper.InspectTicketCancellationResult
		Warning      string
	}
	if err := json.Unmarshal(out.Bytes(), &artifact); err != nil || artifact.Action != "show" || artifact.State == nil || artifact.State.Cancellation != nil || artifact.Cancellation != nil {
		t.Fatalf("initial artifact %+v %v", artifact, err)
	}
	var revision int64
	if err := db.QueryRow("SELECT ledger_revision FROM paper_validation_records WHERE validation_id=$1", ticket.ValidationID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	write := append(append([]string(nil), args...), "-action", "cancel", "-execute", "-cancelled-by", "operator", "-reason", "stale decision")
	// An output failure is not proof of rollback: the cancellation has committed.
	if err := run(context.Background(), write, brokenWriter{}, d); err == nil {
		t.Fatal("writer failure ignored")
	}
	out.Reset()
	if err := run(context.Background(), write, &out, d); err != nil {
		t.Fatal(err)
	}
	artifact.Cancellation = nil
	artifact.State = nil
	if err := json.Unmarshal(out.Bytes(), &artifact); err != nil || artifact.Action != "cancel" || artifact.Cancellation == nil || !artifact.Cancellation.Replayed || artifact.Cancellation.Cancellation.TicketID != ticket.TicketID || artifact.State != nil {
		t.Fatalf("recovered artifact %+v %v", artifact, err)
	}
	first := artifact.Cancellation.Cancellation
	out.Reset()
	if err := run(context.Background(), args, &out, d); err != nil {
		t.Fatal(err)
	}
	artifact.Cancellation = nil
	artifact.State = nil
	if err := json.Unmarshal(out.Bytes(), &artifact); err != nil || artifact.State == nil || artifact.State.Cancellation == nil || *artifact.State.Cancellation != first {
		t.Fatalf("saved state %+v %v", artifact, err)
	}
	var count int
	var current int64
	if err := db.QueryRow("SELECT count(*) FROM paper_order_cancellations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT ledger_revision FROM paper_validation_records WHERE validation_id=$1", ticket.ValidationID).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if count != 1 || current != revision+1 {
		t.Fatalf("retry duplicated audit/revision count=%d revision=%d", count, current)
	}
	changed := append(append([]string(nil), write...), "-reason", "different reason")
	out.Reset()
	if err := run(context.Background(), changed, &out, d); !errors.Is(err, paper.ErrTicketCancellationConflict) || out.Len() != 0 {
		t.Fatalf("changed intent %v output=%s", err, out.String())
	}
	foreign := append(append([]string(nil), write...), "-validation-id", "foreign")
	out.Reset()
	if err := run(context.Background(), foreign, &out, d); err == nil || out.Len() != 0 {
		t.Fatalf("foreign scope %v output=%s", err, out.String())
	}
}
