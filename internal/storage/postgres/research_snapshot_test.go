package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

type snapshotFacts struct {
	h []hypothesis.Record
	r []research.Run
	c []marketdata.Candle
	s []regime.State
	t []marketdata.PublicTrade
	b []marketdata.OrderbookSnapshot
}

func normalResearchSources(db *sql.DB) postgres.ResearchReadSources {
	return postgres.ResearchReadSources{Hypotheses: postgres.NewHypothesisRepository(db), Runs: postgres.NewResearchRunRepository(db), Candles: postgres.NewCandleRepository(db), Regimes: postgres.NewRegimeStateRepository(db), Trades: postgres.NewPublicTradeRepository(db), Orderbooks: postgres.NewOrderbookSnapshotRepository(db)}
}

func readSnapshotFacts(t *testing.T, ctx context.Context, s postgres.ResearchReadSources) snapshotFacts {
	t.Helper()
	var f snapshotFacts
	var err error
	if f.h, err = s.Hypotheses.ListHypotheses(ctx, hypothesis.Query{}); err != nil {
		t.Fatal(err)
	}
	if f.r, err = s.Runs.ListRuns(ctx, research.Query{}); err != nil {
		t.Fatal(err)
	}
	if f.c, err = s.Candles.ListCandles(ctx, marketdata.CandleQuery{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1"}); err != nil {
		t.Fatal(err)
	}
	if f.s, err = s.Regimes.ListStates(ctx, regime.StateQuery{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT", Interval: "1"}); err != nil {
		t.Fatal(err)
	}
	if f.t, err = s.Trades.ListPublicTrades(ctx, marketdata.PublicTradeQuery{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT"}); err != nil {
		t.Fatal(err)
	}
	if f.b, err = s.Orderbooks.ListOrderbookSnapshots(ctx, marketdata.OrderbookSnapshotQuery{Exchange: "bybit", Category: "linear", Symbol: "BTCUSDT"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestResearchSnapshotPinsAllSixSourcesBeforeAnyRepositoryRead(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	normal := normalResearchSources(db)
	h := testHypothesisRecord(t, at.Add(-time.Hour))
	if _, err := normal.Hypotheses.UpsertHypotheses(ctx, []hypothesis.Record{h}); err != nil {
		t.Fatal(err)
	}
	r, err := research.NewPlannedRun(research.PlanInput{RunID: "snapshot_source_run", HypothesisName: h.Name, HypothesisVersion: h.Version, HypothesisContentSHA256: h.ContentSHA256, Exchange: "bybit", Category: "linear", Symbols: []string{"BTCUSDT"}, Intervals: []string{"1"}, WindowStart: at.Add(-time.Hour), WindowEnd: at, PlannedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := normal.Runs.UpsertRuns(ctx, []research.Run{r}); err != nil {
		t.Fatal(err)
	}
	c := testCandle(at.Add(-time.Minute), "101")
	s := testRegimeState(at, regime.RegimeRange, regime.RegimeRange, false)
	trade := testPublicTrade("snapshot_before", at, "100")
	book := testOrderbookSnapshot(at, "99", "101")
	if _, err := normal.Candles.UpsertCandles(ctx, []marketdata.Candle{c}); err != nil {
		t.Fatal(err)
	}
	if _, err := normal.Regimes.UpsertStates(ctx, []regime.State{s}); err != nil {
		t.Fatal(err)
	}
	if _, err := normal.Trades.InsertPublicTrades(ctx, []marketdata.PublicTrade{trade}); err != nil {
		t.Fatal(err)
	}
	if _, err := normal.Orderbooks.CreateOrderbookSnapshots(ctx, []marketdata.OrderbookSnapshot{book}); err != nil {
		t.Fatal(err)
	}
	before := readSnapshotFacts(t, ctx, normal)
	var escaped postgres.ResearchReadSources
	info, err := postgres.WithResearchReadSnapshot(ctx, db, func(view postgres.ResearchReadSources) error {
		escaped = view
		// These commits use the pool's second connection before the first source
		// query in the callback. A lazily pinned or pooled reader sees new data.
		updated, err := hypothesis.NewRecord(h.Spec, h.SourcePath, []byte(h.RawYAML+"\n# concurrent update\n"), h.ImportedAt)
		if err != nil {
			return err
		}
		if _, err := normal.Hypotheses.UpsertHypotheses(ctx, []hypothesis.Record{updated}); err != nil {
			return err
		}
		r.HypothesisContentSHA256 = updated.ContentSHA256
		r.Notes = []string{"concurrent update"}
		if _, err := normal.Runs.UpsertRuns(ctx, []research.Run{r}); err != nil {
			return err
		}
		changed := testCandle(c.OpenTime, "102")
		if _, err := normal.Candles.UpsertCandles(ctx, []marketdata.Candle{changed}); err != nil {
			return err
		}
		s.Confidence = (s.Confidence + 1) % 100
		if _, err := normal.Regimes.UpsertStates(ctx, []regime.State{s}); err != nil {
			return err
		}
		if _, err := normal.Trades.InsertPublicTrades(ctx, []marketdata.PublicTrade{testPublicTrade("snapshot_after", at.Add(time.Second), "102")}); err != nil {
			return err
		}
		if _, err := normal.Orderbooks.CreateOrderbookSnapshots(ctx, []marketdata.OrderbookSnapshot{testOrderbookSnapshot(at.Add(time.Second), "100", "102")}); err != nil {
			return err
		}
		for i := 0; i < 2; i++ {
			if got := readSnapshotFacts(t, ctx, view); !reflect.DeepEqual(got, before) {
				t.Fatal("snapshot mixed old/new source rows", i)
			}
		}
		writes := []func() error{
			func() error { _, e := view.Hypotheses.UpsertHypotheses(ctx, []hypothesis.Record{h}); return e },
			func() error { _, e := view.Runs.UpsertRuns(ctx, []research.Run{r}); return e },
			func() error { _, e := view.Candles.UpsertCandles(ctx, []marketdata.Candle{c}); return e },
			func() error { _, e := view.Regimes.UpsertStates(ctx, []regime.State{s}); return e },
			func() error { _, e := view.Trades.InsertPublicTrades(ctx, []marketdata.PublicTrade{trade}); return e },
			func() error {
				_, e := view.Orderbooks.CreateOrderbookSnapshots(ctx, []marketdata.OrderbookSnapshot{book})
				return e
			},
		}
		for i, write := range writes {
			if err := write(); !errors.Is(err, postgres.ErrResearchSnapshotWrite) {
				t.Fatal("snapshot writer escaped its guard", i, err)
			}
		}
		if got := readSnapshotFacts(t, ctx, view); !reflect.DeepEqual(got, before) {
			t.Fatal("write refusals poisoned snapshot reads")
		}
		return nil
	})
	if err != nil || info.ID == "" || info.Version != research.PostgresReadSnapshotVersion || info.Isolation != "repeatable read" || !info.ReadOnly {
		t.Fatal(info, err)
	}
	if _, err := escaped.Runs.ListRuns(ctx, research.Query{}); !errors.Is(err, sql.ErrTxDone) {
		t.Fatal("reader remained live after snapshot closed", err)
	}
	var after snapshotFacts
	if _, err := postgres.WithResearchReadSnapshot(ctx, db, func(view postgres.ResearchReadSources) error { after = readSnapshotFacts(t, ctx, view); return nil }); err != nil {
		t.Fatal(err)
	}
	if after.h[0].ContentSHA256 == before.h[0].ContentSHA256 || len(after.r[0].Notes) != 1 || after.c[0].Close.Equal(before.c[0].Close) || after.s[0].Confidence == before.s[0].Confidence || len(after.t) != 2 || len(after.b) != 2 {
		t.Fatal("new snapshot failed to see committed changes")
	}
}

func TestResearchWorkerSnapshotRejectsPartialSetupAndCommit(t *testing.T) {
	for _, stage := range []string{"bad token", "import", "different view", "reader commit", "owner commit"} {
		t.Run(stage, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			want := errors.New("worker snapshot failure")
			pin := func(id string) {
				mock.ExpectQuery("SELECT txid_current_snapshot").WillReturnRows(sqlmock.NewRows([]string{"id", "at", "isolation", "read_only"}).AddRow(id, time.Now(), "repeatable read", true))
			}
			mock.ExpectBegin()
			pin("10:12:10")
			token := "00000003-000000AB-1"
			if stage == "bad token" {
				token += "'invalid"
			}
			mock.ExpectQuery("SELECT pg_export_snapshot").WillReturnRows(sqlmock.NewRows([]string{"snapshot"}).AddRow(token))
			if stage != "bad token" {
				mock.ExpectBegin()
				importView := mock.ExpectExec("SET TRANSACTION SNAPSHOT '" + token + "'")
				if stage == "import" {
					importView.WillReturnError(want)
				} else {
					importView.WillReturnResult(sqlmock.NewResult(0, 0))
					if stage == "different view" {
						pin("11:12:11")
					} else {
						pin("10:12:10")
					}
				}
				switch stage {
				case "reader commit":
					mock.ExpectCommit().WillReturnError(want)
				case "owner commit":
					mock.ExpectCommit()
				default:
					mock.ExpectRollback()
				}
			}
			if stage == "owner commit" {
				mock.ExpectCommit().WillReturnError(want)
			} else {
				mock.ExpectRollback()
			}
			called := false
			view, err := postgres.WithResearchReadWorkers(context.Background(), db, 2, func([]postgres.ResearchReadSources) error {
				called = true
				return nil
			})
			if err == nil || view.ID != "" || called != (stage == "reader commit" || stage == "owner commit") || db.Stats().InUse != 0 {
				t.Fatal("partial snapshot accepted", view, err)
			}
			if stage != "bad token" && stage != "different view" && !errors.Is(err, want) {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResearchWorkerSnapshotIsolationAndCleanup(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	db.SetMaxOpenConns(4)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	for _, count := range []int{-1, 0, 5, research.MaxHoldingScreenWorkers + 1} {
		info, err := postgres.WithResearchReadWorkers(ctx, db, count, func([]postgres.ResearchReadSources) error {
			t.Fatal("invalid group reached callback", count)
			return nil
		})
		if err == nil || info.ID != "" || db.Stats().InUse != 0 {
			t.Fatal(count, info, err)
		}
	}
	var escaped []postgres.ResearchReadSources
	c := testCandle(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), "101")
	want := errors.New("abort after checking each reader")
	info, err := postgres.WithResearchReadWorkers(ctx, db, 3, func(views []postgres.ResearchReadSources) error {
		escaped = views
		if len(views) != 3 || db.Stats().InUse != 3 {
			t.Fatal("not one connection per worker")
		}
		if _, err := normalResearchSources(db).Candles.UpsertCandles(ctx, []marketdata.Candle{c}); err != nil {
			return err
		}
		for i, view := range views {
			rows, err := view.Candles.ListCandles(ctx, marketdata.CandleQuery{Exchange: c.Exchange, Category: c.Category, Symbol: c.Symbol, Interval: c.Interval, Limit: 1})
			if err != nil || len(rows) != 0 {
				t.Fatal("worker saw a later commit", i, err)
			}
			if _, err := view.Candles.UpsertCandles(ctx, []marketdata.Candle{c}); !errors.Is(err, postgres.ErrResearchSnapshotWrite) {
				t.Fatal(i, err)
			}
		}
		return want
	})
	if !errors.Is(err, want) || info.ID != "" || db.Stats().InUse != 0 {
		t.Fatal(info, err)
	}
	for _, view := range escaped {
		if _, err := view.Runs.ListRuns(ctx, research.Query{}); !errors.Is(err, sql.ErrTxDone) {
			t.Fatal("worker reader remained live", err)
		}
	}
}

func TestResearchSnapshotReleasesPoolOnCallbackErrorAndCancellation(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	db.SetMaxOpenConns(1)
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		want := errors.New("callback failed")
		info, err := postgres.WithResearchReadSnapshot(ctx, db, func(postgres.ResearchReadSources) error {
			if canceled {
				cancel()
				return nil
			}
			return want
		})
		cancel()
		if canceled {
			want = context.Canceled
		}
		if !errors.Is(err, want) || !reflect.DeepEqual(info, research.SourceReadSnapshot{}) {
			t.Fatal("failed callback returned usable metadata", info, err)
		}
		probe, stop := context.WithTimeout(context.Background(), time.Second)
		var one int
		err = db.QueryRowContext(probe, "SELECT 1").Scan(&one)
		stop()
		if err != nil || one != 1 {
			t.Fatal("snapshot leaked the sole pool connection", err)
		}
	}
}
