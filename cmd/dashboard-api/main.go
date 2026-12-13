package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/VersoIt/Inquisitor/internal/app/dashboard"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/config"
	"github.com/VersoIt/Inquisitor/internal/edge"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/shopspring/decimal"
)

func main() {
	path := flag.String("config", "configs/config.example.yaml", "dashboard YAML config")
	port := flag.Int("port", 8081, "IPv4 loopback HTTP port")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *port); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path string, port int) error {
	cfg, err := config.Load(path)
	if err != nil {
		return errors.New("dashboard configuration invalid")
	}
	if !cfg.Monitoring.DashboardAPIEnabled {
		return errors.New("monitoring.dashboard_api_enabled is false")
	}
	if port < 1 || port > 65535 {
		return errors.New("invalid loopback port")
	}
	token := os.Getenv("DASHBOARD_API_TOKEN")
	if err := validateToken(token); err != nil {
		return err
	}
	policy := cfg.EdgeDecay
	for _, n := range []float64{policy.MinRecentProfitFactor, policy.MaxRecentDrawdownPct} {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return errors.New("invalid edge thresholds")
		}
	}
	rules := edge.Policy{Days: policy.RollingWindowDays, MinTrades: cfg.Research.MinTrades, MinProfitFactor: decimal.NewFromFloat(policy.MinRecentProfitFactor), MaxDrawdownPct: decimal.NewFromFloat(policy.MaxRecentDrawdownPct)}
	openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	db, err := postgres.Open(openCtx, cfg.Database)
	cancel()
	if err != nil {
		return errors.New("dashboard database unavailable")
	}
	defer db.Close()
	handler, err := newAPI(dashboard.Service{Reader: postgres.NewDashboardReader(db), Policy: rules, EdgeDisabled: !policy.Enabled}, clock.SystemClock{}, token)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("dashboard listen: %w", err)
	}
	log.Printf("read-only dashboard listening on %s", listener.Addr())
	return serve(ctx, listener, handler)
}

func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	srv := http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
			return err
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
