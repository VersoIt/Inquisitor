package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	apppaper "github.com/VersoIt/Inquisitor/internal/app/paper"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
)

type dependencies struct {
	openDB        func(context.Context, config.DatabaseConfig) (*sql.DB, error)
	lookupEnv     func(string) (string, bool)
	clock         clock.Clock
	tickets       func(*sql.DB) paper.OrderTicketRepository
	cancellations func(*sql.DB) paper.TicketCancellationRepository
}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, dependencies{}); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer, d dependencies) error {
	f := flag.NewFlagSet("paper-cancel", flag.ContinueOnError)
	f.SetOutput(out)
	action := f.String("action", "show", "show or cancel one paper ticket")
	ticketID := f.String("ticket-id", "", "exact stored ticket ID")
	validationID := f.String("validation-id", "", "exact validation ID")
	operator := f.String("cancelled-by", "", "operator audit label, not authentication")
	reason := f.String("reason", "", "required cancellation reason")
	execute := f.Bool("execute", false, "explicitly write cancellation; cannot reverse fills")
	dsnEnv := f.String("dsn-env", "DATABASE_DSN", "database environment variable; no trading config is loaded")
	timeout := f.Duration("timeout", 10*time.Second, "maximum operation duration")
	if err := f.Parse(args); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.NArg() != 0 || *timeout <= 0 || (*action != "show" && *action != "cancel") || !environmentName.MatchString(*dsnEnv) {
		return fmt.Errorf("require show/cancel action, valid DSN environment name, positive timeout and no positional arguments")
	}
	if err := paper.ValidateTicketCancellationScope(*validationID, *ticketID); err != nil {
		return err
	}
	allowed := []string{"action", "ticket-id", "validation-id", "dsn-env", "timeout"}
	if *action == "cancel" {
		allowed = append(allowed, "execute", "cancelled-by", "reason")
		if !*execute {
			return fmt.Errorf("cancel requires -execute=true")
		}
		if err := paper.ValidateTicketCancellation(paper.TicketCancellation{TicketID: *ticketID, ValidationID: *validationID, CancelledBy: *operator, Reason: *reason, CancelledAt: time.Unix(1, 0).UTC()}); err != nil {
			return err
		}
	}
	var invalid string
	f.Visit(func(v *flag.Flag) {
		if !slices.Contains(allowed, v.Name) {
			invalid = v.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("flag %s is not applicable to %s", invalid, *action)
	}
	if d.lookupEnv == nil {
		d.lookupEnv = os.LookupEnv
	}
	if d.openDB == nil {
		d.openDB = postgres.Open
	}
	if d.clock == nil {
		d.clock = clock.SystemClock{}
	}
	if d.tickets == nil {
		d.tickets = func(db *sql.DB) paper.OrderTicketRepository { return postgres.NewPaperOrderTicketRepository(db) }
	}
	if d.cancellations == nil {
		d.cancellations = func(db *sql.DB) paper.TicketCancellationRepository {
			return postgres.NewPaperTicketCancellationRepository(db)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	dsn, ok := d.lookupEnv(*dsnEnv)
	if !ok || strings.TrimSpace(dsn) == "" {
		return fmt.Errorf("paper cancellation database environment variable is empty")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	db, err := d.openDB(ctx, config.DatabaseConfig{DSN: dsn, MaxOpenConns: 2, MaxIdleConns: 1})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("paper cancellation database connection failed; check DSN and availability")
	}
	if db == nil {
		return fmt.Errorf("paper cancellation database is required")
	}
	defer db.Close()
	s := apppaper.NewTicketCancellationService(d.tickets(db), d.cancellations(db), d.clock)
	artifact := struct {
		Action       string
		Cancellation *apppaper.CancelTicketResult              `json:",omitempty"`
		State        *apppaper.InspectTicketCancellationResult `json:",omitempty"`
		Warning      string
	}{Action: *action, Warning: "PAPER only. No exchange calls. Cancellation preserves audit history and cannot reverse a fill or reopen permission. The operator label is not authentication."}
	if *action == "cancel" {
		result, err := s.Cancel(ctx, apppaper.CancelTicketRequest{TicketID: *ticketID, ValidationID: *validationID, CancelledBy: *operator, Reason: *reason})
		if err != nil {
			return err
		}
		artifact.Cancellation = &result
	} else {
		result, err := s.Inspect(ctx, *validationID, *ticketID)
		if err != nil {
			return err
		}
		artifact.State = &result
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(artifact)
}
