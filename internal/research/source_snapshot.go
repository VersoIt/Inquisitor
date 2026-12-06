package research

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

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

func ValidateSourceReadSnapshot(s SourceReadSnapshot) error {
	if s.Version != PostgresReadSnapshotVersion || s.StartedAt.IsZero() || s.Isolation != "repeatable read" || !s.ReadOnly || !validReadSnapshotID(s.ID) {
		return fmt.Errorf("invalid research snapshot metadata")
	}
	return nil
}

func validReadSnapshotID(id string) bool {
	if len(id) == 0 || len(id) > 65536 || strings.Trim(id, "0123456789:,") != "" {
		return false
	}
	parts := strings.Split(id, ":")
	if len(parts) != 3 {
		return false
	}
	min, e1 := strconv.ParseUint(parts[0], 10, 64)
	max, e2 := strconv.ParseUint(parts[1], 10, 64)
	if e1 != nil || e2 != nil || min > max {
		return false
	}
	if parts[2] == "" {
		return true
	}
	var previous uint64
	for i, raw := range strings.Split(parts[2], ",") {
		xid, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || xid < min || xid >= max || i > 0 && xid <= previous {
			return false
		}
		previous = xid
	}
	return true
}
