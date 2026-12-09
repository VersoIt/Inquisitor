# Walk-Forward Read Snapshot

`cmd/research-walk-forward` now evaluates the entire request inside one PostgreSQL
`REPEATABLE READ, READ ONLY` transaction. All candidates, windows and feature reads
use this view, versioned `postgres-repeatable-read-v1`. Concurrent committed data
updates cannot mix older train inputs with newer test inputs within that invocation.

## Source And Lifecycle Contract

The adapter pins the snapshot before loading the source research run or invoking
the evaluator. The same transaction supplies hypotheses, runs, candles, regimes,
public trades and orderbook snapshots, including the feature assembler's readers.
It reuses the existing repository query/scan/validation code, not duplicate SQL
implementations or a partially transactional collection of pooled repositories.
Normal repository constructors and their existing writes retain their behavior.

The adapter verifies the server's actual transaction isolation and read-only mode.
Snapshot-bound repositories reject nonempty write operations before starting an
inner write transaction; ordinary no-op empty batches remain no-ops. PostgreSQL
also runs the underlying transaction read-only. Source readers never fall back to
the connection pool. A retained reader fails with a closed-transaction error after
the callback ends rather than silently opening a fresh view.

Begin, snapshot pinning, source reads, evaluation and commit must all succeed.
Callback errors/cancellation roll back and release the lease. A commit error
returns no successful snapshot metadata or report. JSON serialization/output occurs
only after commit, so a failed read transaction cannot leave a success-shaped
partial evaluation on stdout. An output-stream error after commit is still returned;
this command has not persisted a research result or approval to recover.

The command's existing timeout bounds the read transaction: two minutes by default,
at most thirty. A caller of the lower-level callback API is responsible for a
bounded context and for returning from its callback. Long-lived snapshots retain
old row versions while active; do not extend diagnostic timeouts casually or run
schema migrations concurrently with a replay. Use a dedicated read-only DB role
as an additional operational boundary.

## Report Metadata

Successful command reports include optional `SourceSnapshot` metadata:

| Field | Meaning |
| --- | --- |
| `version` | `postgres-repeatable-read-v1` |
| `id` | PostgreSQL transaction snapshot visibility bounds/active transaction IDs |
| `started_at` | Database transaction start time, normalized to UTC |
| `isolation` | Server-confirmed `repeatable read` |
| `read_only` | Server-confirmed `true` |

Metadata text is bounded and checked before evaluation. The ID is **not** a unique
run ID, row-content fingerprint, durable archive, signature or an exported snapshot
lease that can be imported later. Separate transactions can have the same visibility
bounds. After this transaction closes, the ID cannot reproduce its source contents.
`SettingsSHA256` remains a settings/source-run fingerprint, not a dataset checksum.

The general application service remains usable with other repository implementations;
it does not assert PostgreSQL consistency on its own. Direct calls without this
adapter retain absent `SourceSnapshot` metadata. Older JSON is not rewritten or
retrospectively relabeled as snapshot-consistent. No database migration is needed.

## Verification And Limits

Table-driven SQL-mock tests cover begin/pin/evaluation/commit failures, incorrect
server modes, malformed metadata, no callback before a valid pin and no JSON before
commit. PostgreSQL tests commit updates through another connection to all six sources
after pinning but before the first source read: the active view stays unchanged and
the next view sees the updates. Tests also reject writes through every source,
verify escaped-reader failure and reclaim a one-connection pool after error/cancel.

The command integration uses real candle/trade/orderbook/feature/research readers
with only one pool connection. An accidental pooled reader would block; the
snapshot-bound path completes and releases the connection before writing JSON.
It creates no research result and does not authorize PAPER/LIVE.

This solves consistency during one invocation, not permanent dataset/code/config
freezing, independent verification of stored feature/regime causality, parameter
stability, immutable artifact import or trained-validation approval integration.
The fixed-horizon/R-risk limitations remain. The frozen rejected trend v1 experiment
is not rerun or retuned, and the historical 72/128 specification audit is unchanged.

New CLI reports now also [archive the execution candle series](research-holding-candle-archive.md)
through this same snapshot. Those price inputs can be recovered/reconciled later;
feature warmup candles and the other source families are not archived by that slice.
