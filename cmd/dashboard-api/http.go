package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	d "github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/clock"
)

type api struct {
	service d.Service
	clock   clock.Clock
	auth    [32]byte
	slots   chan struct{}
}

func validateToken(token string) error {
	if len(token) < 32 || len(token) > 256 || strings.IndexFunc(token, func(r rune) bool { return r <= 32 || r >= 127 || r == ',' }) >= 0 {
		return fmt.Errorf("DASHBOARD_API_TOKEN requires 32-256 visible ASCII characters without commas or spaces")
	}
	return nil
}

func newAPI(s d.Service, c clock.Clock, token string) (*api, error) {
	if err := validateToken(token); err != nil {
		return nil, err
	}
	if s.Reader == nil || c == nil {
		return nil, fmt.Errorf("missing dashboard dependencies")
	}
	if err := s.Policy.Validate(); !s.EdgeDisabled && err != nil {
		return nil, err
	}
	return &api{service: s, clock: c, auth: sha256.Sum256([]byte("Bearer " + token)), slots: make(chan struct{}, 8)}, nil
}

func reject(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": http.StatusText(status)})
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	auth := r.Header.Values("Authorization")
	digest := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if len(auth) != 1 || subtle.ConstantTimeCompare(digest[:], a.auth[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		reject(w, 401)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		reject(w, 405)
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.URL.RawQuery) > 1024 || r.URL.EscapedPath() != r.URL.Path {
		reject(w, 400)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		reject(w, 400)
		return
	}
	for _, vs := range query {
		if len(vs) != 1 || vs[0] == "" {
			reject(w, 400)
			return
		}
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		reject(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var data any
	switch r.URL.Path {
	case "/v1/report", "/v1/edge":
		key := "run_id"
		if r.URL.Path == "/v1/edge" {
			key = "validation_id"
		}
		id := query.Get(key)
		if len(query) != 1 || id == "" || len(id) > 256 || !utf8.ValidString(id) || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\x00\r\n") {
			reject(w, 400)
			return
		}
		at := a.clock.Now().UTC()
		if key == "run_id" {
			data, err = a.service.Reader.Report(ctx, id, at)
		} else {
			data, err = a.service.Edge(ctx, id, at)
		}
	default:
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			reject(w, 404)
			return
		}
		q := d.Query{Collection: d.Collection(strings.TrimPrefix(r.URL.Path, "/v1/")), Limit: 25}
		switch q.Collection {
		case d.Hypotheses, d.Reports, d.Paper, d.Positions, d.Live, d.LivePositions, d.LiveAccounts, d.LiveRuns, d.Decisions, d.Switches:
		default:
			reject(w, 404)
			return
		}
		for k, v := range query {
			n, e := strconv.ParseInt(v[0], 10, 64)
			if e != nil || n < 1 || strconv.FormatInt(n, 10) != v[0] {
				reject(w, 400)
				return
			}
			switch {
			case k == "limit" && n <= d.MaxLimit:
				q.Limit = int(n)
			case k == "before":
				q.Before = n
			default:
				reject(w, 400)
				return
			}
		}
		data, err = a.service.List(ctx, q)
	}
	if errors.Is(err, d.ErrNotFound) {
		reject(w, 404)
		return
	}
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		reject(w, 504)
		return
	}
	if err != nil {
		reject(w, 503)
		return
	}
	raw, err := json.Marshal(data)
	if err != nil || len(raw) > 4<<20 {
		reject(w, 500)
		return
	}
	_, _ = w.Write(raw)
}
