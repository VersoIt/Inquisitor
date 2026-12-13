package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	d "github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/shopspring/decimal"
)

const token = "dashboard-test-only-0000000000000000"

type stubReader struct {
	d.Reader
	calls int
	query d.Query
	err   error
}

func (s *stubReader) List(ctx context.Context, q d.Query) ([]d.Item, error) {
	s.calls++
	s.query = q
	if _, ok := ctx.Deadline(); !ok {
		panic("unbounded database query")
	}
	return []d.Item{d.Row{ID: 99}, d.Row{ID: 98}}, s.err
}

func service(r d.Reader) d.Service {
	return d.Service{Reader: r, Policy: edge.Policy{Days: 30, MinTrades: 10, MinProfitFactor: decimal.NewFromInt(1), MaxDrawdownPct: decimal.NewFromInt(8)}}
}
func TestDashboardBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		status, calls      int
	}{
		{"first", "GET", "/v1/hypotheses?before=100&limit=1", 200, 1},
		{"unauthenticated", "GET", "/v1/reports", 401, 0},
		{"duplicate_auth", "GET", "/v1/reports", 401, 0},
		{"wrong_token", "GET", "/v1/reports", 401, 0},
		{"query_auth", "GET", "/v1/live?token=" + token, 401, 0},
		{"create", "POST", "/v1/live", 405, 0},
		{"delete", "DELETE", "/v1/risk/kill-switch", 405, 0},
		{"head", "HEAD", "/v1/edge", 405, 0},
		{"unknown", "GET", "/v1/config", 404, 0},
		{"encoded_path", "GET", "/v1/%6cive", 400, 0},
		{"body", "GET", "/v1/live", 400, 0},
		{"too_many", "GET", "/v1/paper?limit=101", 400, 0},
		{"limit_zero", "GET", "/v1/live?limit=0", 400, 0},
		{"empty_cursor", "GET", "/v1/live?before=", 400, 0},
		{"overflow", "GET", "/v1/live?before=9223372036854775808", 400, 0},
		{"unknown_field", "GET", "/v1/reports?raw=1", 400, 0},
		{"malformed", "GET", "/v1/live?limit=%FF", 400, 0},
		{"duplicate", "GET", "/v1/live?limit=1&limit=2", 400, 0},
		{"missing_id", "GET", "/v1/edge", 400, 0},
		{"extra_id", "GET", "/v1/report?run_id=x&limit=1", 400, 0},
		{"invalid_id", "GET", "/v1/report?run_id=%00", 400, 0},
		{"timeout", "GET", "/v1/reports", 504, 1},
		{"unavailable", "GET", "/v1/paper", 503, 1},
		{"saturated", "GET", "/v1/live", 503, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &stubReader{}
			h, err := newAPI(service(reader), clock.SystemClock{}, token)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			switch tc.name {
			case "unauthenticated", "query_auth":
				req.Header.Del("Authorization")
			case "duplicate_auth":
				req.Header.Add("Authorization", "Bearer "+token)
			case "wrong_token":
				req.Header.Set("Authorization", "Bearer "+token+"x")
			case "body":
				req.ContentLength = 42
			case "timeout":
				reader.err = context.DeadlineExceeded
			case "unavailable":
				reader.err = errors.New("postgres://private:secret@localhost")
			case "saturated":
				for range cap(h.slots) {
					h.slots <- struct{}{}
				}
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			body := w.Body.String()
			if w.Code != tc.status || reader.calls != tc.calls || !json.Valid(w.Body.Bytes()) || strings.Contains(body, "secret") || strings.Contains(body, token) || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal(w.Code, reader.calls, body)
			}
			if tc.status == 405 && w.Header().Get("Allow") != "GET" {
				t.Fatal(w.Header())
			}
			if tc.status == 200 && (reader.query != (d.Query{Collection: d.Hypotheses, Before: 100, Limit: 1}) || body != `{"items":[{"id":"99"}],"next_before":"99"}`) {
				t.Fatal(reader.query, body)
			}
			if tc.status >= 400 && strings.Contains(body, "items") {
				t.Fatal("partial data", body)
			}
		})
	}
}
func TestDashboardDisabledAndCredentialGuards(t *testing.T) {
	t.Setenv("DATABASE_DSN", "postgres://invalid:secret@127.0.0.1:1/db")
	if err := run(context.Background(), filepath.Join("..", "..", "configs", "config.example.yaml"), 8081); err == nil || !strings.Contains(err.Error(), "dashboard_api_enabled is false") {
		t.Fatal("must refuse before database access", err)
	}
	for _, value := range []string{"", "short", strings.Repeat("x", 257), token + " ", token + "\n", token + ","} {
		if _, err := newAPI(service(&stubReader{}), clock.SystemClock{}, value); err == nil {
			t.Fatal("unsafe credential accepted")
		}
	}
}

func TestEdgeDisabledDoesNotReadLedgerOrReportHealthy(t *testing.T) {
	s := service(&stubReader{})
	s.EdgeDisabled = true
	s.Policy = edge.Policy{}
	h, err := newAPI(s, clock.SystemClock{}, token)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/edge?validation_id=example", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"DISABLED"`) {
		t.Fatal(w.Code, w.Body.String())
	}
}
