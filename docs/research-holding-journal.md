# Holding Walk-Forward Diagnostic Journal

Optional `cmd/research-walk-forward -diagnostic-id ID` records the newly generated
report in `research_holding_diagnostics` after the read-only snapshot commits.
Apply migration `032_holding_diagnostics.sql` first. The default command still
writes no database rows. No file-import or approval mode is added.

```powershell
go run ./cmd/research-walk-forward -config configs/config.example.yaml -run-id EXISTING_SOURCE_RUN -train-bars 2160 -test-bars 720 -holdings 1,2,4,8 -min-train-trades 100 -diagnostic-id holding_diagnostic_001 -report-path reports/holding-diagnostic-001.json
```

IDs are placeholders. Source bounds must satisfy the rolling plan; the optional
report directory must already exist and be trusted. IDs require 8-128 ASCII
letters, digits, underscores or hyphens. No ID is automatically generated/reused.
The configured database role needs source SELECT access plus INSERT/SELECT on
the new table. It needs no UPDATE/DELETE privileges. An entirely read-only role
can still evaluate without `-diagnostic-id`, but cannot record diagnostics.

## Record Contract

Version `holding-walk-forward-diagnostic-v1` stores the diagnostic ID, source run
ID, settings/report SHA256, first recording time and exact UTF-8 JSON bytes. BYTEA
preserves whitespace and the final newline, unlike JSONB normalization. The
shared encoder makes the journal payload, optional file and successful stdout
byte-identical. Size is limited to 128 MiB; encoding can still require memory
before that write bound is checked.

Application recording checks settings/source identity and recomputes the existing
settings fingerprint. Domain validation requires the current report version,
valid source-run/snapshot metadata, current sensitivity version and explicit false
PAPER/LIVE permission fields. Top-level duplicate keys, including case aliases,
invalid UTF-8 and trailing JSON are rejected. The constructor owns its byte slice;
recording times are canonicalized to UTC microseconds for PostgreSQL round trips.

This is **envelope/integrity validation**, not a semantic importer. Nested
performance claims, trade ledgers, gate results and sensitivity assessments are
not independently reconstructed on journal read. Do not treat stored bytes or
their checksums as verified profitability, stable parameters, complete provenance
or current trading authority. No admission code reads this table for approval.

The database independently checks byte length/hash, supported envelope versions,
source/settings identity and explicit no-trading flags. The source-run foreign
key prevents deletion/renaming while referenced. Ordinary UPDATE/DELETE/TRUNCATE
are blocked by triggers, including no-op updates. This is not WORM storage against
a database owner who can drop objects/disable guards, nor an authenticated signature.
The source run's other fields can evolve; the report retains its captured snapshot,
not an assertion that it matches every current source field.

## Retries And Failures

The repository returns a receipt only after commit. Re-recording the same ID with
identical report bytes/identity returns the existing hash and first timestamp with
`Inserted=false`; a caller's later recording time cannot replace the original.
Different bytes under the same ID return `ErrHoldingDiagnosticConflict` without
modification. Concurrent contenders use INSERT/no-replace followed by a fresh READ
COMMITTED SELECT, so they observe the committed winner rather than an old CTE view.
Reads revalidate stored envelopes and hashes and reject corrupt evidence.

**Re-running the CLI is a new evaluation, not an identical retry.** Its snapshot
timestamp/read view changes, so even unchanged prices can produce different bytes
and correctly conflict under an existing ID. Use a new explicit ID for a new run;
never erase earlier evidence to make reruns succeed.

With both outputs requested, order is snapshot commit, journal commit, optional
file publication, stdout, stderr receipts. They do not form one distributed
transaction. Later file/stdout/receipt failure or cancellation does not delete a
committed journal row. The CLI reports committed ID/hash/time when possible.
A failed commit acknowledgement can be ambiguous: inspect the supplied ID before
retrying; never infer that an error means no row exists. Repository lookup exposes
the original bytes.

Use the [read-only report command](research-holding-journal-read.md) to recover the
original bytes by ID, optionally pinning the hash from a previous receipt. It
does not rerun evaluation, require source-table permissions or create new rows.
For database-level metadata inspection:

```sql
SELECT diagnostic_id, source_run_id, report_sha256, recorded_at,
       octet_length(report_json) AS report_bytes
FROM research_holding_diagnostics
WHERE diagnostic_id = 'holding_diagnostic_001';
```

The journal never writes `research_results`, changes run status, grants/revokes
approval, starts PAPER/LIVE or places orders. Durable diagnostic storage is now
present; trusted trained-validation verdicts, strict semantic import/revalidation,
full dataset/code/config provenance, stability acceptance and admission integration
remain open. The frozen rejected trend result and historical 72/128 audit remain
unchanged; phase 5 is not declared complete.
