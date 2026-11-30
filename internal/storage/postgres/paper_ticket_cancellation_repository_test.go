package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/paper"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgconn"
)

func cancellationRow(c paper.TicketCancellation) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"ticket_id", "validation_id", "cancelled_by", "reason", "cancelled_at"}).AddRow(c.TicketID, c.ValidationID, c.CancelledBy, c.Reason, c.CancelledAt)
}
func TestPaperTicketCancellationRepositoryReadValidatesScopeAndAudit(t *testing.T) {
	c := paper.TicketCancellation{TicketID: "ticket", ValidationID: "validation", CancelledBy: "operator", Reason: "withdraw", CancelledAt: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)}
	for _, scenario := range []string{"found", "missing", "foreign ticket", "foreign validation", "invalid actor", "scan error", "database error", "bad scope", "cancelled context"} {
		t.Run(scenario, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			v := c.ValidationID
			if scenario == "bad scope" {
				v = " padded "
			} else if scenario == "cancelled context" {
				cancel()
			} else {
				q := mock.ExpectQuery("SELECT ticket_id,validation_id,cancelled_by,reason,cancelled_at").WithArgs(c.TicketID, c.ValidationID)
				copy := c
				switch scenario {
				case "missing":
					q.WillReturnRows(sqlmock.NewRows([]string{"ticket_id", "validation_id", "cancelled_by", "reason", "cancelled_at"}))
				case "database error":
					q.WillReturnError(errors.New("database unavailable"))
				case "scan error":
					q.WillReturnRows(sqlmock.NewRows([]string{"ticket_id"}).AddRow("ticket"))
				default:
					if scenario == "foreign ticket" {
						copy.TicketID = "foreign"
					}
					if scenario == "foreign validation" {
						copy.ValidationID = "foreign"
					}
					if scenario == "invalid actor" {
						copy.CancelledBy = ""
					}
					q.WillReturnRows(cancellationRow(copy))
				}
			}
			got, err := postgres.NewPaperTicketCancellationRepository(db).LoadTicketCancellation(ctx, v, c.TicketID)
			if scenario == "found" {
				if err != nil || got != c {
					t.Fatalf("read %+v %v", got, err)
				}
			} else if err == nil || !reflect.DeepEqual(got, paper.TicketCancellation{}) {
				t.Fatalf("unsafe read %+v %v", got, err)
			}
			if scenario == "missing" && !errors.Is(err, paper.ErrTicketCancellationNotFound) {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPaperTicketCancellationRepositoryWritesRequireAuthoritativeReadback(t *testing.T) {
	c := paper.TicketCancellation{TicketID: "ticket", ValidationID: "validation", CancelledBy: "operator", Reason: "withdraw", CancelledAt: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)}
	for _, scenario := range []string{"insert", "exact retry", "changed reason", "changed actor", "changed insert time", "changed retry time", "rows affected error", "too many rows", "readback unavailable", "database error", "filled", "invalid request", "cancelled context"} {
		t.Run(scenario, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := c
			n := int64(1)
			if scenario == "exact retry" || scenario == "changed retry time" || scenario == "changed reason" || scenario == "changed actor" {
				n = 0
			}
			if scenario == "invalid request" {
				req.Reason = ""
			} else if scenario == "cancelled context" {
				cancel()
			} else {
				e := mock.ExpectExec("INSERT INTO paper_order_cancellations").WithArgs(c.TicketID, c.ValidationID, c.CancelledBy, c.Reason, c.CancelledAt)
				switch scenario {
				case "rows affected error":
					e.WillReturnResult(sqlmock.NewErrorResult(errors.New("rows affected unavailable")))
				case "too many rows":
					e.WillReturnResult(sqlmock.NewResult(0, 2))
				case "database error":
					e.WillReturnError(errors.New("database unavailable"))
				case "filled":
					e.WillReturnError(&pgconn.PgError{Code: "23514", ConstraintName: "paper_cancel_filled"})
				default:
					e.WillReturnResult(sqlmock.NewResult(0, n))
					q := mock.ExpectQuery("SELECT ticket_id,validation_id,cancelled_by,reason,cancelled_at").WithArgs(c.TicketID, c.ValidationID)
					saved := c
					if scenario == "readback unavailable" {
						q.WillReturnError(errors.New("read unavailable"))
					} else {
						if scenario == "changed reason" {
							saved.Reason = "other"
						}
						if scenario == "changed actor" {
							saved.CancelledBy = "other"
						}
						if scenario == "changed insert time" || scenario == "changed retry time" {
							saved.CancelledAt = saved.CancelledAt.Add(-time.Hour)
						}
						q.WillReturnRows(cancellationRow(saved))
					}
				}
			}
			got, stats, err := postgres.NewPaperTicketCancellationRepository(db).CancelOrderTicket(ctx, req)
			success := scenario == "insert" || scenario == "exact retry" || scenario == "changed retry time"
			if (err == nil) != success {
				t.Fatalf("unexpected result %+v %+v %v", got, stats, err)
			}
			if success {
				if stats.Inserted != int(n) || stats.Skipped != 1-int(n) || !paper.SameTicketCancellationRequest(got, c) {
					t.Fatalf("bad acknowledgement %+v %+v", got, stats)
				}
			} else if !reflect.DeepEqual(got, paper.TicketCancellation{}) || stats != (paper.TicketCancellationStats{}) {
				t.Fatalf("failed write returned usable result %+v %+v", got, stats)
			}
			if scenario == "filled" && !errors.Is(err, paper.ErrTicketAlreadyFilled) {
				t.Fatal(err)
			}
			if (scenario == "changed actor" || scenario == "changed reason") && !errors.Is(err, paper.ErrTicketCancellationConflict) {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	var nilRepo *postgres.PaperTicketCancellationRepository
	for _, r := range []*postgres.PaperTicketCancellationRepository{nilRepo, postgres.NewPaperTicketCancellationRepository(nil)} {
		if _, err := r.LoadTicketCancellation(context.Background(), c.ValidationID, c.TicketID); err == nil {
			t.Fatal("nil DB read")
		}
		if _, _, err := r.CancelOrderTicket(context.Background(), c); err == nil {
			t.Fatal("nil DB write")
		}
	}
}

func TestPaperFillRepositoryMapsCancellationConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fill := testPaperOrderFill(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC))
	mock.ExpectExec("WITH eligible_signal_source").WithArgs(paperOrderFillSQLDriverArgs(fill)...).WillReturnError(&pgconn.PgError{Code: "23514", ConstraintName: "paper_fill_cancelled"})
	stats, err := postgres.NewPaperOrderFillRepository(db).RecordOrderFill(context.Background(), fill)
	if !errors.Is(err, paper.ErrTicketCancelled) || stats != (paper.OrderFillStats{}) {
		t.Fatalf("result %+v %v", stats, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
