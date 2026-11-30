package postgres_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	appstrategy "github.com/VersoIt/Inquisitor/internal/app/strategy"
	"github.com/VersoIt/Inquisitor/internal/clock"
	"github.com/VersoIt/Inquisitor/internal/regime"
	"github.com/VersoIt/Inquisitor/internal/risk"
	"github.com/VersoIt/Inquisitor/internal/storage/postgres"
	"github.com/VersoIt/Inquisitor/internal/strategy"
	"github.com/VersoIt/Inquisitor/internal/testutil"
)

func TestPersistedRExpectancyControlsNewAndExistingPaperApproval(t *testing.T) {
	for _, scenario := range []string{"full exact threshold", "legacy currency only", "partial R sample", "below R threshold", "corrupt raw R"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			db, _ := testutil.IsolatedPostgres(t)
			if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
				t.Fatal(err)
			}
			f := testutil.PaperApproval(t)
			f.Evidence.Result.Metrics.ExpectancyR = "0.05"
			if scenario == "partial R sample" {
				f.Evidence.Result.Metrics.RiskNormalizedTrades--
			}
			if scenario == "below R threshold" {
				f.Evidence.Result.Metrics.ExpectancyR = "0.0499999999999999999999999999999999"
			}
			testutil.StorePaperApproval(t, db, f)
			if scenario == "legacy currency only" {
				if _, err := db.ExecContext(ctx, "UPDATE research_results SET metrics_json=metrics_json-'expectancy_r'-'risk_normalized_trades' WHERE run_id=$1", f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "corrupt raw R" {
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{expectancy_r}','"NaN"'::jsonb) WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			}
			var original string
			if err := db.QueryRowContext(ctx, "SELECT metrics_json::text FROM research_results WHERE run_id=$1", f.Grant.RunID).Scan(&original); err != nil {
				t.Fatal(err)
			}
			repo := postgres.NewStrategyApprovalRepository(db)
			s, err := appstrategy.NewApprovalService(repo, clock.FixedClock{Time: f.Now}, f.Policy)
			if err != nil {
				t.Fatal(err)
			}
			market := strategy.MarketContext{Now: f.Now, Mode: risk.ModePaper, Regime: regime.State{Exchange: f.Grant.Exchange, Category: f.Grant.Category, Symbol: f.Grant.Symbol, Interval: f.Grant.Interval, Regime: regime.RegimeTrendUp}}
			snapshot, err := s.Resolve(ctx, f.Grant.ApprovalID, market)
			valid := scenario == "full exact threshold"
			if (err == nil) != valid || !valid && snapshot.Enabled {
				t.Fatalf("stored grant authorization %+v %v", snapshot, err)
			}
			if !valid && scenario != "corrupt raw R" && !strings.Contains(err.Error(), "gate_expectancy_r") {
				t.Fatal("refusal was unrelated to R evidence", err)
			}
			_, _, err = s.GrantPaper(ctx, appstrategy.GrantPaperRequest{ApprovalID: "new-r-reviewed-grant", ValidationID: f.Grant.ValidationID, StrategyName: f.Grant.StrategyName, Symbol: f.Grant.Symbol, Interval: f.Grant.Interval, ReviewedBy: "operator", Reason: "review R evidence"})
			if (err == nil) != valid {
				t.Fatalf("new grant %v", err)
			}
			var n int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM paper_strategy_approvals").Scan(&n); err != nil {
				t.Fatal(err)
			}
			expected := 1
			if valid {
				expected = 2
			}
			if n != expected {
				t.Fatalf("unexpected grants %d", n)
			}
			var after string
			if err := db.QueryRowContext(ctx, "SELECT metrics_json::text FROM research_results WHERE run_id=$1", f.Grant.RunID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != original {
				t.Fatal("authorization rewrote historical metrics")
			}
			if scenario != "corrupt raw R" {
				stored, err := repo.LoadPaperAuthorization(ctx, f.Grant.ApprovalID)
				if err != nil {
					t.Fatal("historical source unreadable", err)
				}
				if scenario == "legacy currency only" {
					if stored.Evidence.Result.Metrics.ExpectancyR != "" || stored.Evidence.Result.Metrics.RiskNormalizedTrades != 0 {
						t.Fatal("legacy result was silently backfilled")
					}
				} else if stored.Evidence.Result.Metrics.ExpectancyR != f.Evidence.Result.Metrics.ExpectancyR {
					t.Fatal("R precision lost in PostgreSQL")
				}
			}
			// Withdrawing an old grant does not need its research evidence to pass.
			if _, err := s.Revoke(ctx, f.Grant.ApprovalID, "operator", "withdraw"); err != nil {
				t.Fatal("R rejection blocked revocation", err)
			}
		})
	}
}
