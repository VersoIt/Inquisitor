# Archived Execution Candles

New walk-forward CLI reports freeze
`Settings.CandleArchiveVersion = "closed-execution-candle-archive-v1"` and include
`CandleArchive`: the complete closed candle series for the source run's one market
and interval. This is persisted with the existing exact-byte diagnostic/file
artifact, not a separately mutable dataset or a new database table.

## Capture Contract

After validating the run/plan, the application makes one extra candle query for
the entire half-open source window, with a limit equal to its planned bar count.
The production CLI supplies this reader through the same pinned read-only
repeatable-read transaction as the remaining research/feature readers. A one-
connection PostgreSQL test checks that capture cannot fall back to a pooled reader.
The snapshot must commit before any report or diagnostic publication as before.

Capture requires exactly one closed, aligned, correctly scoped candle per planned
bar. Gaps, duplicates, reordered/unclosed/future/mixed-market rows and invalid
OHLC/volume/turnover fail rather than being repaired or silently truncated. The
archive owns a UTC-normalized copy. It includes the full window even when regime
coverage is incomplete, no train candidate qualifies, or no test trades exist.
Consequently, a run with incomplete execution candles now fails capture even if
the old diagnostic could have skipped all trading without reading those candles.

`SHA256` hashes a canonical JSON header (version, source run ID, market/interval,
UTC start/end), followed by every full candle in order, each encoded with a
newline by Go's JSON encoder. It excludes the digest field itself. All OHLCV and
turnover values are bound, not only the prices used by a particular trade. This
is a typed-data fingerprint, not a provider signature or the original wire bytes.

## Price References

Consistency version `holding-review-consistency-v6` validates the archive's scope,
structure and digest, then reconciles every captured train/test trade against it:

- Entry reference equals the archived entry candle's open price.
- Exit reference equals the archived close of the candle ending at trade exit.
- Reference times must be aligned and inside the archived source series; an exit
  exactly at the source/window cutoff remains legal.
- These checks cover unselected train candidates and follow the existing ledger,
  fixed-summary, modeled execution, train selection and review consistency checks.

The new capture version requires the modeled-execution contract, which already
requires captured train ledgers and fixed summaries. The producer also reconciles
references before returning: a direct caller whose source prices drift between
capture and sample reads receives no partial report. This is not a replacement
for snapshot isolation across all feature/market inputs.

Receipts expose `candle_archive_version`, `candle_archive_sha256`, `source_candles`
and `candle_reference_trades`. Candle rows are stored once; references count every
checked train/test trade, including repeated use in rolling train windows.
Zero-trade reports can have a complete candle archive and zero references without
implying a passing strategy. Legacy reports return empty/zero fields instead of
invented source history.

```powershell
go run ./cmd/research-walk-forward-report -config configs/config.example.yaml -diagnostic-id holding_diagnostic_001 -verify-review -require-source-candles -report-path reports/checked-source-001.json
```

ID/path are placeholders. The strict flag requires `-verify-review` and rejects
missing legacy capture before file/stdout publication. Plain and limited verified
export remain available, preserving original bytes. Expected-report-SHA pins,
no-replace files and post-publication recovery receipts remain unchanged. The
reader needs journal SELECT only and does not consult the current candle table.
Application callers opt in through the version field; omission preserves legacy
JSON/settings fingerprints. Unknown/incompatible versions fail before candle reads.

## Bounds And Remaining Scope

There are at most 100000 archived source candles, separately from the combined
100000 captured train/test trade limit. The strict JSON scanner counts candle
arrays globally, including case/Unicode aliases, before typed allocation. Decimal
scale is bounded to +/-128 with at most 2048 coefficient bits before comparisons
or hashing. The existing 128 MiB diagnostic/file limit also includes these candles;
more data may exceed that byte limit even while row counts fit. These limits are
not a total-memory, process-wide allocation or hard-time guarantee.

This archives the execution-price candle series, not feature warmup candles,
regime derivation, public trades, orderbooks, hypothesis source/code builds or
all six sources required for an independent signal/feature replay. Changed volume
with a new matching archive hash can still pass a price-only consistency check;
the verifier does not pretend to have rerun volume-based signals. A coherently
fabricated dataset and matching report can also pass. Provider authenticity,
historical fillability and full provenance remain open. No research outcome,
approval, PAPER/LIVE permission or order is created. The frozen rejected experiment
and historical 72/128 specification audit remain unchanged.
