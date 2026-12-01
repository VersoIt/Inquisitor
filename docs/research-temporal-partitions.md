# Research Temporal Partitions

New fixed-horizon split and fixed-fold reports use `closed-by-cutoff-v1`.
This closes an entry-time-only classification bug: a position opened during train
could previously contribute a result that became known only after train ended.
The original trade ledger and total PnL are not rewritten.

## Boundary Contract

For a split at `cutoff`, a trade belongs to exactly one accounting partition:

| Condition | Partition |
| --- | --- |
| Entry before cutoff, exit at or before cutoff | In sample |
| Entry before cutoff, exit after cutoff | Purged |
| Entry at or after cutoff | Out of sample |

Purged trades do not contribute to either train or OOS statistics. They are not
relabeled OOS or artificially closed at the boundary. Their count, net PnL and
fees remain visible separately; all three partitions reconcile with the full
ledger. All timestamps must be known, and exit cannot precede entry. Equivalent
time instants in different time zones have the same classification.

Fixed chronological folds use half-open entry windows `[start, end)`. A trade
must also exit at or before its entry fold's end to contribute to that fold's
score. Crossing trades are purged once from their entry fold and once in the
aggregate purge accounting, never duplicated into later folds. Exits exactly at
the boundary are known there; entries exactly there belong to the next fold.
An exit beyond the final window is purged, not counted as a completed fold trade.

Fold lookup uses the actual published boundaries, including nanosecond remainders
when a window is not evenly divisible. Arithmetic avoids multiplying a long
duration by a fold index. Supported windows must fit a `time.Duration`; each fold
must have positive width, with at most 10,000 folds and 100,000 input trades.
Invalid inputs fail rather than overflowing or constructing zero-width folds.

## Evidence And Admission

`Metrics.temporal_partition_version` identifies the producer's boundary contract.
New split reports persist in-sample/OOS fees and optional purged count/PnL/fees.
Fold reports persist eligible aggregate PnL/fees and optional purged accounting.
Counts and exact decimal PnL/fees must each reconcile to the complete ledger,
independently for split and fold partitions. Empty partitions cannot contain
nonzero money; absent purges omit their monetary fields. Monetary input is bounded
fixed-point decimal text, not unbounded exponent notation.

Validation and direct gate evaluation reject inconsistent or unknown-version
accounting. A policy requiring OOS or walk-forward also requires the current
version; old boolean flags alone cannot pass. Configured PAPER grant and current
entry authorization apply this requirement through the existing research gates.
Legacy results without the new fields remain readable, but cannot acquire current
authority from historical OOS/fold flags. Existing historical receipts are not
retroactively reissued, and source metrics are never silently backfilled.

No database migration is needed: new fields live in the existing metrics JSON.
Show remains a historical view, not an authorization assertion. Revocation remains
available independently of malformed research evidence. The PostgreSQL regression
test checks current resolution, new grants, legacy reads, unchanged stored JSON
and revocation after corrupt monetary/version metadata.

## Limits

The version is a producer declaration plus consistency checks, not cryptographic
proof of dataset/code provenance. Financial reconciliation alone cannot establish
that externally supplied trades were assigned honestly; use trusted producers.

This is not trained walk-forward: no train-window parameter search, selection,
parameter stability, embargo or feature-window overlap analysis is added here.
It does not rerun each fold with reset capital or replay boundary exits. Trades
still originate from the existing continuous generator, so a cross-boundary
position can affect later entry availability. Purging its score does not establish
independent fold paths, marked-to-market equity or general freedom from lookahead.

The generic fixed-horizon engine still lacks initial-stop-risk observations and
remains INCONCLUSIVE under configured R gates. Per-regime performance and the
other research gaps remain open. No frozen experiment is rerun, retuned or
relabeled; the frozen v1 trend candidate remains REJECTED. This slice does not
grant trading permission or change the historical 72/128 specification audit.

## Verification

Table-driven regressions cover exact and crossing boundaries, non-divisible and
long windows, malformed times/counts/decimals, future-outcome isolation, immutable
input trades, count/PnL/fee reconciliation, legacy compatibility, JSON/Markdown
reports and current PAPER authorization. Application tests preserve full totals
while excluding crossing outcomes from train and fold scores.
