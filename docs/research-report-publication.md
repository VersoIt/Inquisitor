# Walk-Forward Report Publication

`cmd/research-walk-forward -report-path PATH` optionally saves the complete JSON
report to a new file. Default stdout-only behavior and the report schema remain
unchanged. This is diagnostic artifact storage, not a persisted validation verdict,
report import, research approval or permission to trade.

## Publication Contract

The destination's parent directory must already exist and be operator-controlled.
Existing files, directories and symlinks, including dangling symlinks, are rejected
before configuration/database access. This preflight is not a reservation: the
final publication also atomically rejects any competing destination.

After evaluation and successful snapshot commit, the command encodes the report
into a private temporary file in the same directory. The store enforces a 128 MiB
cumulative write limit, detects short writes and preserves underlying I/O errors,
even if an encoder ignores them. It computes SHA256 from the exact written bytes,
syncs and closes the temporary file, and checks cancellation before publication.
No ready report is created on failures before publication.

The final name is published using a same-filesystem hard link, not a rename that
could replace an existing destination. Unsupported filesystems fail closed; there
is no overwrite/copy fallback. Concurrent writers have at most one winner, whose
complete bytes are preserved. The private name is then removed. Temp files are
created with mode 0600, subject to the host filesystem's permission/ACL semantics.

Only after publication does the command emit its usual report JSON on stdout.
A separate stderr receipt records the absolute path, byte count and SHA256.
Successful stdout and the saved file contain identical JSON bytes; the receipt
does not modify the report or get mixed into its JSON stream.

Example, using an already-created trusted `reports` directory and a source run
whose bounds satisfy the rolling-window contract:

```powershell
go run ./cmd/research-walk-forward -config configs/config.example.yaml -run-id EXISTING_SOURCE_RUN -train-bars 2160 -test-bars 720 -holdings 1,2,4,8 -min-train-trades 100 -report-path reports/walk-forward-001.json
Get-FileHash -LiteralPath reports/walk-forward-001.json -Algorithm SHA256
```

The source ID is a placeholder, not a seeded or approved experiment. Reusing the
path fails rather than retuning/replacing earlier evidence. Use a new explicit
path for a genuinely new evaluation.

## Failure And Durability Boundaries

Before publication, encoding/size/write/sync/close errors or cancellation discard
the private file. Cleanup is attempted on every ordinary failure, and cleanup
errors are surfaced rather than hidden. A failed cleanup can leave an identifiable
`.inquisitor-report-*` private file, never a successful final report.

Publication is the commit point. If cancellation races after the atomic link,
stdout fails, receipt output fails or private-name cleanup fails, the already
published report is not deleted. The command can return an error despite a valid
saved artifact; inspect that path and any stderr receipt before retrying. This is
not a transaction spanning the filesystem, stdout and stderr. It never writes
`research_results`, updates the source run, changes approvals or places orders.

When optional [diagnostic journaling](research-holding-journal.md) is also requested,
its separate commit precedes file publication. A later file error does not undo
that journal row; inspect the diagnostic ID/receipt rather than erasing evidence.

The no-overwrite rule is enforced by this publisher, not by an immutable storage
medium. A user with filesystem access can still modify/delete the file. The digest
is an integrity fingerprint, not a signature, source-data archive or semantic
validation. No importer trusts this file for PAPER/LIVE admission.

Atomic visibility and file sync do not guarantee survival of every power-loss or
network-filesystem scenario: directory-entry durability is filesystem-dependent.
An abrupt process/host crash can leave private files; automatic crash scavenging
is not implemented. Trusted parent-directory ownership is required; this is not
a sandbox against hostile directory replacement. The 128 MiB limit bounds stored
bytes, not the JSON encoder's peak memory use.

Trusted trained-validation verdicts, strict report import/revalidation, complete
dataset/code/config provenance and stability/approval integration remain open.
The frozen rejected trend artifact and historical 72/128 audit are unchanged.
