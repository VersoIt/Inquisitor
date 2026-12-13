package main

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/VersoIt/Inquisitor/internal/config"
)

func TestPaperScheduleInvalidFlagsFailBeforeConfig(t *testing.T) {
	base := []string{"-execute", "-approval-id", "approved", "-validation-id", "validation", "-symbol", "BTCUSDT", "-interval", "1"}
	for _, extra := range [][]string{
		{"-schedule"},
		{"-schedule", "-lifecycle", "-run-id", "manual"},
		{"-schedule", "-lifecycle", "-risk-profile", "double"},
		{"-schedule", "-lifecycle", "-risk-profile", ""},
		{"-lifecycle", "-risk-profile", "half", "-run-id", "manual"},
		{"-schedule", "-lifecycle", "-execute=false"},
	} {
		d := dependencies{loadConfig: func(string) (*config.Config, error) {
			t.Fatal("invalid schedule reached configuration", extra)
			return nil, nil
		}}
		if err := run(context.Background(), append(base, extra...), io.Discard, d); err == nil {
			t.Fatal(extra)
		}
	}
}

func TestPaperScheduleRiskProfilesKeepAllOtherLimits(t *testing.T) {
	t.Setenv("DATABASE_DSN", "test-only")
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := cfg.TradeRiskPolicy()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"base", "half", "quarter"} {
		p, err := paperRiskPolicy(cfg, name)
		if err != nil || !p.RiskPerTradePct.IsPositive() || p.RiskPerTradePct.GreaterThan(base.RiskPerTradePct) {
			t.Fatal(name, err)
		}
		p.RiskPerTradePct = base.RiskPerTradePct
		if !reflect.DeepEqual(p, base) {
			t.Fatal("profile changed unrelated controls", name)
		}
	}
	cfg.Trading.AllowLive = true
	if _, err := paperRiskPolicy(cfg, "quarter"); err == nil {
		t.Fatal("applied profile with LIVE allowed")
	}
}
