package research

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestHoldingLedgerBudgetCannotOverflowOrPublishExcessRows(t *testing.T) {
	b := holdingLedgerBudget{}
	for _, n := range []int{MaxHoldingCapturedTrades - 1, 0, 1} {
		if err := b.add(n); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{-1, 1, math.MaxInt} {
		if err := b.add(n); err == nil || b.rows != MaxHoldingCapturedTrades {
			t.Fatal("budget overflow or mutation", n, b, err)
		}
	}
}

func TestHoldingJSONSourceCandleBudgetCountsUnicodeAliasesBeforeTypedDecode(t *testing.T) {
	raw := `{"A":{"Candles":[` + strings.Repeat(`{},`, 49999) + `{}]},"B":{"Candle\u017f":[` + strings.Repeat(`{},`, 50000) + `{}]}}`
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if err := checkHoldingJSONValue(context.Background(), d, "", 0, new(holdingJSONBudget)); err == nil || !strings.Contains(err.Error(), "source candles exceed verification limit") {
		t.Fatal("source candle budget bypassed through alias or second array", err)
	}
}

func TestHoldingJSONLedgerBudgetIsSharedAcrossTrainTestAndUnicodeAliases(t *testing.T) {
	array := func(n int) string {
		if n == 0 {
			return "[]"
		}
		return "[" + strings.Repeat("{},", n-1) + "{}]"
	}
	for _, tc := range []struct {
		name, raw string
		wantError bool
	}{
		{"train_exact", `{"Rows":` + array(MaxHoldingCapturedTrades) + `}`, false},
		{"mixed_exact", `{"A":{"Rows":` + array(50000) + `},"B":{"TestTrades":` + array(50000) + `}}`, false},
		{"train_excess", `{"Rows":` + array(MaxHoldingCapturedTrades+1) + `}`, true},
		{"mixed_excess", `{"A":{"Rows":` + array(50000) + `},"B":{"TestTrades":` + array(50001) + `}}`, true},
		{"aliased_train_excess", `{"A":{"Rows":` + array(50000) + `},"B":{"Row\u017f":` + array(50001) + `}}`, true},
		{"aliased_test_excess", `{"A":{"Rows":` + array(50000) + `},"B":{"Te\u017ftTrade\u017f":` + array(50001) + `}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := json.NewDecoder(strings.NewReader(tc.raw))
			d.UseNumber()
			budget := new(holdingJSONBudget)
			err := checkHoldingJSONValue(context.Background(), d, "", 0, budget)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "limit") {
					t.Fatal("ledger budget bypassed", err)
				}
			} else if err != nil || budget.ledgers.rows != MaxHoldingCapturedTrades {
				t.Fatal("valid shared budget rejected", budget, err)
			}
		})
	}
}
