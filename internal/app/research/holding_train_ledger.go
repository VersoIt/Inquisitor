package research

import (
	"fmt"

	domain "github.com/VersoIt/Inquisitor/internal/research"
)

const HoldingTrainLedgerVersion = "captured-holding-train-ledger-v1"
const MaxHoldingCapturedTrades = 100000

// A present ledger with no rows explicitly records an evaluated empty sample.
// Absence must not be interpreted as evidence that no trades occurred.
type HoldingTrainLedger struct {
	Rows []domain.RegimeTrade
}

type holdingLedgerBudget struct{ rows int }

func (b *holdingLedgerBudget) add(n int) error {
	if n < 0 || n > MaxHoldingCapturedTrades-b.rows {
		return fmt.Errorf("total captured holding ledger rows exceed safety limit")
	}
	b.rows += n
	return nil
}
