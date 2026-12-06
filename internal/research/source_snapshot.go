package research

import "time"

const PostgresReadSnapshotVersion = "postgres-repeatable-read-v1"

// SourceReadSnapshot describes one live database read view, not a durable data
// archive, content hash, exported snapshot lease or trading authorization.
type SourceReadSnapshot struct {
	Version   string    `json:"version"`
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
	Isolation string    `json:"isolation"`
	ReadOnly  bool      `json:"read_only"`
}
