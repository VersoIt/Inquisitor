package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"flag"
	"io"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/config"
)

func TestPaperCancelRejectsUnsafeCLIArgumentsBeforeIO(t *testing.T) {
	base := []string{"-ticket-id", "ticket", "-validation-id", "validation"}
	for _, tc := range []struct {
		name string
		args []string
		help bool
	}{
		{"help", []string{"-h"}, true},
		{"scope absent", nil, false},
		{"padded scope", []string{"-ticket-id", " padded "}, false},
		{"unknown action", []string{"-action", "delete"}, false},
		{"cancel not armed", []string{"-action", "cancel"}, false},
		{"execute false", []string{"-action", "cancel", "-execute=false"}, false},
		{"missing actor", []string{"-action", "cancel", "-execute", "-reason", "stale"}, false},
		{"missing reason", []string{"-action", "cancel", "-execute", "-cancelled-by", "operator"}, false},
		{"padded reason", []string{"-action", "cancel", "-execute", "-cancelled-by", "operator", "-reason", " padded "}, false},
		{"show mutation flag", []string{"-execute=false"}, false},
		{"show actor", []string{"-cancelled-by", "operator"}, false},
		{"invalid environment", []string{"-dsn-env", "DB=secret"}, false},
		{"zero timeout", []string{"-timeout", "0s"}, false},
		{"negative timeout", []string{"-timeout", "-1s"}, false},
		{"positional", []string{"unexpected"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string(nil), base...), tc.args...)
			if tc.name == "scope absent" || tc.help {
				args = tc.args
			}
			d := dependencies{lookupEnv: func(string) (string, bool) { t.Fatal("invalid arguments read environment"); return "", false }, openDB: func(context.Context, config.DatabaseConfig) (*sql.DB, error) {
				t.Fatal("invalid arguments opened database")
				return nil, nil
			}}
			var out bytes.Buffer
			err := run(context.Background(), args, &out, d)
			if err == nil || tc.help && !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestPaperCancelConnectionFailuresDoNotExposeDSN(t *testing.T) {
	secret := "postgres://operator:very-secret@localhost/database"
	args := []string{"-ticket-id", "ticket", "-validation-id", "validation", "-dsn-env", "PAPER_DB", "-timeout", "1s"}
	for _, scenario := range []string{"missing environment", "blank environment", "open error", "nil database", "cancelled before setup", "deadline during open"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "cancelled before setup" {
				cancel()
			}
			lookups, opens := 0, 0
			d := dependencies{lookupEnv: func(name string) (string, bool) {
				lookups++
				if name != "PAPER_DB" {
					t.Fatal(name)
				}
				if scenario == "missing environment" {
					return "", false
				}
				if scenario == "blank environment" {
					return "  ", true
				}
				return secret, true
			}, openDB: func(ctx context.Context, c config.DatabaseConfig) (*sql.DB, error) {
				opens++
				if c.DSN != secret || c.MaxOpenConns != 2 || c.MaxIdleConns != 1 {
					t.Fatalf("wrong DB options %+v", c)
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("no bounded context")
				}
				if scenario == "nil database" {
					return nil, nil
				}
				if scenario == "deadline during open" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return nil, errors.New(secret)
			}}
			actual := args
			if scenario == "deadline during open" {
				actual = append(append([]string(nil), args...), "-timeout", "1ms")
			}
			var out bytes.Buffer
			err := run(ctx, actual, &out, d)
			if err == nil || strings.Contains(err.Error(), "very-secret") || out.Len() != 0 {
				t.Fatalf("unsafe failure %v output=%s", err, out.String())
			}
			if scenario == "cancelled before setup" && (lookups != 0 || opens != 0) {
				t.Fatal("cancelled call performed setup")
			}
			if (scenario == "missing environment" || scenario == "blank environment") && opens != 0 {
				t.Fatal("empty DSN opened database")
			}
			if scenario == "deadline during open" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
}

func TestPaperCancelClosesConnectionAfterServiceFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT ticket_id").WillReturnError(errors.New("ticket unavailable"))
	mock.ExpectClose()
	err = run(context.Background(), []string{"-ticket-id", "ticket", "-validation-id", "validation"}, io.Discard, dependencies{lookupEnv: func(string) (string, bool) { return "test", true }, openDB: func(context.Context, config.DatabaseConfig) (*sql.DB, error) { return db, nil }})
	if err == nil {
		t.Fatal("service failure ignored")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }
