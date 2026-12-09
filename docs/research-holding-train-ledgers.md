# Captured Holding Train Ledgers

New walk-forward CLI reports freeze
`Settings.TrainLedgerVersion = "captured-holding-train-ledger-v1"` together with
the fixed summary version in their settings fingerprint. Every train candidate
in every window now includes a `Ledger` object containing its generated `Rows`.
This includes losers, empty samples, incomplete-coverage samples and windows
where no parameter qualifies. Only the selected candidate is still run on test.

Capturing these already-generated rows does not add feature/database queries,
change selection, tune the grid or replay test outcomes for train selection.
Rolling train windows may include earlier test history as before; no permanent
holdout, embargo or broader strategy search is implied by storing the ledger.

## Verification Contract

Consistency verification checks each captured train
ledger **before** deriving its train score and rebuilding selection, sensitivity
and review. The common train/test checker verifies:

- Trade count, versioned ledger SHA256 and exact monetary/outcome accounting.
- Known entry regime, executed-price gross PnL, fee sum and net PnL identity.
- Frozen quantity, candle alignment, ordered/non-overlapping trades, matching
  candidate holding horizon and complete containment in that sample's window.
  An exit equal to the train cutoff is allowed; an exit into test is not.
- Complete fixed-version summary statistics plus regime and remove-best evidence.

A declared captured-ledger version requires the fixed summary algorithm and a
present ledger for every train candidate. Missing rows cannot be hidden behind
a valid content hash. A present ledger with `Rows: []` or `Rows: null` represents
an explicitly evaluated empty sample (an omitted Rows field also decodes as empty).
A missing/null `Ledger` is not equivalent.
Unmarked ledgers and unknown versions are rejected by optional verification.

The success receipt exposes `train_ledger_version`, `train_trades` and
`train_summaries`. Summaries count every checked candidate, including empty and
unselected ones. Legacy reports without capture return an empty version and zero
verified train counts; they do not get invented ledgers or a statistics upgrade.

## Strict Recovery

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -verify-review -require-train-ledgers -require-test-statistics -report-path reports/checked-ledgers-001.json
```

ID/path are placeholders. `-require-train-ledgers` requires `-verify-review` and
rejects an archive lacking the captured train-ledger contract before file/stdout
publication. The known train contract also requires fixed test-summary statistics;
the test-statistics flag may be supplied explicitly for an operator's checklist.
Plain export and limited legacy verification remain available. Neither rewrites
or upgrades old archives. Later output failures preserve existing recovery receipts
and any already-published file. Journal SELECT remains the only database privilege.

## Bounds And Limits

Producer capture and verification share a limit of 100000 **combined** train/test
rows per report. Repeated trades in different rolling windows/candidates count
separately, not as one deduplicated record. The producer fails with no partial
result instead of truncating evidence. The verifier counts Rows/TestTrades across
all arrays, including case/Unicode aliases, before typed allocation/arithmetic.
Existing per-array/shape/number bounds and the archive/file 128 MiB byte limit
remain; row limits are not a total-memory, byte-size or hard-time guarantee.

Application callers opt in through `TrainLedgerVersion`; absence preserves legacy
omitted fields/settings hashes. Unknown or incompatible requested versions fail
before market-data access. No migration or source/status write is required.

This checks internal consistency of captured evidence, not its authenticity.
A coherently fabricated ledger and matching claims can still pass. It does not
rebuild signals/features from durable market observations or certify source/code
provenance. New reports with a separate [execution version](research-holding-modeled-execution.md)
also reconstruct modeled fills from captured reference prices/costs, not observed
historical fillability. Version v6 also supports
[archived execution candles](research-holding-candle-archive.md) to bind reference
prices, not to certify the provider or replay all signal inputs. Train/test permission flags
remain false; no research approval or PAPER/LIVE authority is created. The frozen
rejected experiment and historical 72/128 specification audit remain unchanged.
