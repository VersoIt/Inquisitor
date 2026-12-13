package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func TestScreenFlags(t *testing.T) {
	base := []string{"-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2"}
	for _, tc := range []struct {
		name string
		args []string
		ok   bool
	}{
		{"default serial", []string{"-screen-interval", "1"}, true},
		{"maximum", []string{"-screen-interval", "60", "-workers", "8"}, true},
		{"empty", []string{"-screen-interval", ""}, false},
		{"unknown", []string{"-screen-interval", "bad"}, false},
		{"ambiguous", []string{"-workers", "2"}, false},
		{"zero", []string{"-screen-interval", "1", "-workers", "0"}, false},
		{"above cap", []string{"-screen-interval", "1", "-workers", "9"}, false},
		{"no journal", []string{"-screen-interval", "1", "-diagnostic-id", "diag_screen_001"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := parseOptions(append(base, tc.args...))
			if (err == nil) != tc.ok || tc.ok && (o.workers < 1 || o.screenInterval == "") {
				t.Fatal(o, err)
			}
		})
	}
}

func TestScreenCommandParallelMatchesSerialAndPublishesOnlyCompleteResults(t *testing.T) {
	db, dsn := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	r := seedWalkForward(t, ctx, db, []string{"SOLUSDT", "ETHUSDT", "BTCUSDT"})
	t.Setenv("DATABASE_DSN", dsn)
	base := []string{"-config", filepath.Join("..", "..", "configs", "config.example.yaml"), "-run-id", r.RunID, "-train-bars", "2", "-test-bars", "2", "-holdings", "1,2", "-min-train-trades", "1", "-screen-interval", "1"}
	var serial app.HoldingScreen
	for _, n := range []string{"1", "2", "3"} {
		path := filepath.Join(t.TempDir(), "screen.json")
		var out, diag bytes.Buffer
		if err := run(ctx, append(base, "-workers", n, "-report-path", path), &out, &diag); err != nil {
			t.Fatal(n, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(raw, out.Bytes()) || !strings.Contains(diag.String(), "sha256=") {
			t.Fatal("missing or inconsistent publication", err)
		}
		var got app.HoldingScreen
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Version != app.HoldingScreenVersion || len(got.Markets) != 3 || len(got.SourceRun.Symbols) != 3 || got.MaxBarEvaluations != 36 || len(got.SettingsSHA256) != 64 || got.PaperTradingAllowed || got.LiveTradingAllowed || got.SourceSnapshot == nil || !got.SourceSnapshot.ReadOnly || got.SourceSnapshot.ID == "" || got.PassedMarkets+got.FailedMarkets+got.InconclusiveMarkets != 3 {
			t.Fatalf("invalid screen: %+v", got)
		}
		a, b, c := got.Markets[0], got.Markets[1], got.Markets[2]
		if a.Symbol != "BTCUSDT" || b.Symbol != "ETHUSDT" || c.Symbol != "SOLUSDT" || a.TestTrades == 0 || !a.TestNetPnL.IsPositive() || b.SkippedWindows != 2 || c.SkippedWindows != 2 || b.TestTrades != 0 || c.TestTrades != 0 || a.CandleSHA256 == b.CandleSHA256 {
			t.Fatal("market isolation", got.Markets)
		}
		for i := range 2 {
			wa, wb, wc := a.Windows[i], b.Windows[i], c.Windows[i]
			if wa.Test == nil || len(wa.Test.LedgerSHA256) != 64 || wa.Test.BuyAndHoldNetPnL.IsZero() || wb.Test != nil || wc.Test != nil || wb.TrainMissingRegimes != 0 || wc.TrainMissingRegimes != 2 {
				t.Fatal("missing evidence misreported", wa, wb, wc)
			}
		}
		got.SourceSnapshot = nil
		if n == "1" {
			serial = got
		} else if !reflect.DeepEqual(serial, got) {
			t.Fatal("worker count changed screen", n)
		}
	}
	for _, table := range []string{"research_results", "research_holding_diagnostics"} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM candles WHERE symbol='ETHUSDT'"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	path := filepath.Join(t.TempDir(), "partial.json")
	err := run(ctx, append(base, "-workers", "2", "-report-path", path), &out, io.Discard)
	if _, stat := os.Stat(path); err == nil || !strings.Contains(err.Error(), "ETHUSDT") || out.Len() != 0 || !errors.Is(stat, os.ErrNotExist) {
		t.Fatal("partial output or missing market error", err, stat)
	}
}
