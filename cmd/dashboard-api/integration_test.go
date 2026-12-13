package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func TestHTTPDashboardPostgresAndShutdown(t *testing.T) {
	db, _ := testutil.IsolatedPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`INSERT INTO hypotheses(name,version,status,source_path,content_sha256,spec_json,raw_yaml,imported_at)
 VALUES('trend','v1','DRAFT','private_path',repeat('a',64),'{}','private_yaml',now())`,
		`INSERT INTO research_runs(run_id,hypothesis_name,hypothesis_version,hypothesis_content_sha256,status,window_start,window_end,planned_at,symbols_json,intervals_json,exchange,category)
 VALUES('run_test','trend','v1',repeat('a',64),'FAILED',now()-interval '2 day',now()-interval '1 day',now(),'["BTCUSDT"]','["1"]','bybit','linear')`,
		`INSERT INTO research_results(run_id,final_status,outcome,summary,recorded_at,reasons_json)
 VALUES('run_test','FAILED','NOT_EXECUTED','Synthetic dashboard test',now(),'["not_executed"]')`,
		`INSERT INTO paper_validation_records(validation_id,run_id,status,mode,initial_balance,minimum_days,planned_at,reasons_json)
 VALUES('paper_test','run_test','PLANNED','paper',1000,30,now(),'["synthetic"]')`,
		// A connection outside the required transaction cannot see this hypothesis.
		`ALTER TABLE hypotheses RENAME TO dashboard_source`,
		`CREATE VIEW hypotheses AS SELECT * FROM dashboard_source WHERE current_setting('transaction_isolation')='repeatable read' AND current_setting('transaction_read_only')='on'`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	api, err := newAPI(service(postgres.NewDashboardReader(db)), clock.SystemClock{}, token)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, api) }()
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	for _, tc := range []struct {
		path  string
		code  int
		match string
	}{
		{"hypotheses", 200, `"last_outcome":"NOT_EXECUTED"`},
		{"reports", 200, `"run_id":"run_test"`},
		{"report?run_id=run_test", 200, `"live_trading_allowed":false`},
		{"report?run_id=missing", 404, `"error"`},
		{"paper", 200, `"validation_id":"paper_test"`},
		{"paper/positions", 200, `"items":[]`},
		{"live", 200, `"items":[]`},
		{"live/positions", 200, `"items":[]`},
		{"live/accounts", 200, `"items":[]`},
		{"live/runs", 200, `"items":[]`},
		{"risk/decisions", 200, `"items":[]`},
		{"risk/kill-switch", 200, `"items":[]`},
		{"edge?validation_id=paper_test", 200, `"status":"INSUFFICIENT_DATA"`},
		{"edge?validation_id=missing", 404, `"error"`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(ctx, "GET", "http://"+ln.Addr().String()+"/v1/"+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != tc.code || !json.Valid(data) || !strings.Contains(string(data), tc.match) || strings.Contains(string(data), "private_") {
				t.Fatal(res.StatusCode, string(data), err)
			}
		})
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if db.Stats().InUse != 0 {
		t.Fatal("dashboard leaked connection")
	}
}
