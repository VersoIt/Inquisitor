# Single-Trade Dependency Guard

Specification sections 14-15 require that one lucky trade must not create the
strategy's profitability. New fixed-horizon reports capture `remove-best-net-v1`
evidence from actual modeled round trips rather than inferring it from average
expectancy or an old CANDIDATE flag.

## Contract

The diagnostic removes exactly one best **net-after-cost** outcome. It records
the sample's count, net PnL and total fees plus the best trade's net PnL and fees.
`OutlierSample.WithoutBest()` derives the remaining count, net PnL and fees by
exact decimal subtraction. Fees are already included in net PnL, not charged
again. Ties in net PnL remove the higher-fee trade, making the stored money
independent of input ordering. No trade identity is invented for this diagnostic.

Passing requires at least one remaining trade and **strictly positive** remaining
net PnL. Zero is a failure, even when the original sample was profitable. Empty
samples, single winners and all-loss samples cannot pass. This does not impose
the original minimum-trade threshold again on the reduced sample; that remains
an independent gate over the original evaluated sample.

Configured research policies always require this guard. Current PAPER policy
validation rejects policies with it disabled. Full-ledger and OOS samples must
each pass when OOS is required; train profits cannot cover an OOS failure. Enabled
fixed-fold gates check each fold's eligible outcomes independently. Their OOS
requirement is disabled because the fold is already a test sample, not because
outlier checks are bypassed. All other numeric gate thresholds remain unchanged.

The OOS sample uses entries at or after the configured cutoff. A pre-cutoff entry
closing after the cutoff remains part of the complete ledger, but is purged from
train/OOS partition scores and never relabeled OOS. Fold diagnostics exclude
cross-boundary outcomes according to the existing
[close-by-cutoff contract](research-temporal-partitions.md).

## Evidence And Compatibility

`Metrics.outlier_robustness` is optional for historical JSON compatibility. New
fixed-horizon runs always produce it, including with gates disabled. Full and OOS
counts, PnL and fees must match their corresponding metrics exactly. OOS evidence
requires the current temporal-partition version. An OOS maximum cannot exceed
the full-ledger maximum; fee/count inclusion and equal-net tie rules are checked.
The best outcome cannot be below the sample's mean; a singleton must reconcile
exactly, and an empty sample cannot invent a best trade or money.

Malformed metadata fails result validation, direct gate evaluation and report
rendering even when gates are disabled. The producer bounds numeric scales before
arithmetic/formatting and verifies times, quantity, executed-price PnL and fee sums.
It supports at most 100,000 trades, exponents within +/-128 and coefficients of
at most 2048 bits. Persisted monetary text is fixed-point, at most 1024 characters.
Cancellation discards partial evidence. Constructors/reports own copies of nested
evidence, so later caller mutations cannot silently rewrite their report.

Legacy results and policies retain their serialized shape when the optional fields
are absent/false. A current policy with missing evidence produces INCONCLUSIVE,
not an invented pass. Complete evidence that fails removal is a failed gate;
existing incomplete-validation rules still take precedence over a final rejection.
An old policy with this requirement disabled cannot authorize current PAPER.

New JSON/Markdown reports expose the evidence and reduced results; safety gaps
distinguish missing evidence from a failed diagnostic. No database migration or
historical metrics backfill is required. PostgreSQL tests verify grant/resolve
denial for missing, corrupt and genuinely dependent samples, historical reads,
unchanged source JSON and revocation without valid research evidence. Existing
historical receipts are not reissued as current permission.

## Limits

This is a fixed-ledger leave-one-out diagnostic, not a counterfactual replay with
recomputed sizing, entry availability, capital or costs. It does not recompute
remaining R expectancy, profit factor, drawdown or marked equity, remove clusters
of related trades, run bootstrap tests, or establish statistical significance.
Passing shows only that this realized sample remains positive without its best
net trade; it does not prove a persistent profitable edge.

The producer version and reconciled totals are not cryptographic code/data/trade
provenance. Feasible aggregate metadata alone cannot prove that an external source
reported its true maximum. Use trusted source-backed producers; the broader exact
research-to-strategy/config provenance gap remains open.

The frozen rejected v1 trend experiment is not rerun or retuned. Trained walk-forward,
parameter stability, complete risk/execution metrics and other specification gaps
remain open. Generic fixed-horizon runs still lack initial-stop-risk observations
and remain INCONCLUSIVE under configured R gates. This slice grants no permission
to trade and does not reclassify the historical 72/128 specification audit.
