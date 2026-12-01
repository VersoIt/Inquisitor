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

func TestCurrentPaperApprovalRequiresCoherentResearchEvidence(t *testing.T) {
	for _, scenario := range []string{"verified", "legacy flags only", "wrong split PnL", "wrong fees", "unknown partition version", "legacy regime coverage", "wrong regime PnL", "wrong regime fees", "unknown regime version", "missing regime groups", "legacy outlier evidence", "outlier full dependency", "outlier OOS dependency", "unknown outlier version", "corrupt outlier money"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			db, _ := testutil.IsolatedPostgres(t)
			if _, err := postgres.ApplyMigrations(ctx, db, filepath.Join("..", "..", "..", "migrations")); err != nil {
				t.Fatal(err)
			}
			f := testutil.PaperApproval(t)
			testutil.StorePaperApproval(t, db, f)
			switch scenario {
			case "legacy flags only":
				_, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=metrics_json-ARRAY['temporal_partition_version','in_sample_fees','out_of_sample_fees','purged_split_trades','purged_split_net_pnl','purged_split_fees','walk_forward_purged_trades','walk_forward_purged_net_pnl','walk_forward_purged_fees','walk_forward_net_pnl','walk_forward_fees','outlier_robustness'] WHERE run_id=$1`, f.Grant.RunID)
				if err != nil {
					t.Fatal(err)
				}
			case "wrong split PnL":
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{in_sample_net_pnl}','"999"') WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			case "wrong fees":
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{walk_forward_fees}','"999"') WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			case "unknown partition version":
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{temporal_partition_version}','"unknown"') WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			case "legacy regime coverage":
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=metrics_json-'regime_performance' WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			case "legacy outlier evidence":
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=metrics_json-'outlier_robustness' WHERE run_id=$1`, f.Grant.RunID); err != nil {
					t.Fatal(err)
				}
			case "outlier full dependency", "outlier OOS dependency", "unknown outlier version", "corrupt outlier money":
				path, value := "{outlier_robustness,full,best_net_pnl}", `"10"`
				switch scenario {
				case "outlier OOS dependency":
					if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,'{outlier_robustness,out_of_sample,best_net_pnl}','"6"') WHERE run_id=$1`, f.Grant.RunID); err != nil {
						t.Fatal(err)
					}
					value = `"6"`
				case "unknown outlier version":
					path, value = "{outlier_robustness,version}", `"unknown"`
				case "corrupt outlier money":
					path, value = "{outlier_robustness,full,net_pnl}", `"999"`
				}
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,$2::text[],$3::jsonb) WHERE run_id=$1`, f.Grant.RunID, path, value); err != nil {
					t.Fatal(err)
				}
			case "wrong regime PnL", "wrong regime fees", "unknown regime version", "missing regime groups":
				path, value := "{regime_performance,groups,0,net_pnl}", `"999"`
				switch scenario {
				case "wrong regime fees":
					path = "{regime_performance,groups,0,total_fees}"
				case "unknown regime version":
					path, value = "{regime_performance,version}", `"unknown"`
				case "missing regime groups":
					path, value = "{regime_performance,groups}", `[]`
				}
				if _, err := db.ExecContext(ctx, `UPDATE research_results SET metrics_json=jsonb_set(metrics_json,$2::text[],$3::jsonb) WHERE run_id=$1`, f.Grant.RunID, path, value); err != nil {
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
			got, err := s.Resolve(ctx, f.Grant.ApprovalID, market)
			valid := scenario == "verified"
			if (err == nil) != valid || !valid && got.Enabled {
				t.Fatalf("authorization %+v %v", got, err)
			}
			if scenario == "legacy flags only" && !strings.Contains(err.Error(), "gate_temporal_partition_unverified") {
				t.Fatal("legacy result was blocked for the wrong reason", err)
			}
			if scenario == "legacy regime coverage" && !strings.Contains(err.Error(), "gate_regime_analysis_missing") {
				t.Fatal("legacy coverage was blocked for the wrong reason", err)
			}
			for scenarioName, reason := range map[string]string{"legacy outlier evidence": "gate_outlier_evidence_missing", "outlier full dependency": "gate_single_trade_dependency:full", "outlier OOS dependency": "gate_single_trade_dependency:out_of_sample"} {
				if scenario == scenarioName && !strings.Contains(err.Error(), reason) {
					t.Fatal("outlier evidence was blocked for the wrong reason", err)
				}
			}
			_, _, err = s.GrantPaper(ctx, appstrategy.GrantPaperRequest{ApprovalID: "new-temporal-review", ValidationID: f.Grant.ValidationID, StrategyName: f.Grant.StrategyName, Symbol: f.Grant.Symbol, Interval: f.Grant.Interval, ReviewedBy: "operator", Reason: "review partition evidence"})
			if (err == nil) != valid {
				t.Fatal("new grant did not enforce temporal evidence", err)
			}
			if scenario == "legacy flags only" || scenario == "legacy regime coverage" || scenario == "legacy outlier evidence" {
				if _, err := repo.LoadPaperAuthorization(ctx, f.Grant.ApprovalID); err != nil {
					t.Fatal("historical source unreadable", err)
				}
			}
			var after string
			if err := db.QueryRowContext(ctx, "SELECT metrics_json::text FROM research_results WHERE run_id=$1", f.Grant.RunID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if original != after {
				t.Fatal("authorization rewrote history")
			}
			if _, err := s.Revoke(ctx, f.Grant.ApprovalID, "operator", "withdraw"); err != nil {
				t.Fatal("invalid temporal evidence blocked revocation", err)
			}
		})
	}
}
