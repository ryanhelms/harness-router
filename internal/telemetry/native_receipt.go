package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// HandoffTime resolves an already-flushed decision after a daemon restart.
// Query by both its opaque ID and the native workspace/harness boundary.
func (s *Store) HandoffTime(ctx context.Context, cwd, harness, id string) (time.Time, bool, error) {
	if err := s.ready(); err != nil {
		return time.Time{}, false, err
	}
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT timestamp FROM events WHERE id=? AND cwd=? AND harness=? AND tier='provider'", id, cwd, harness).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return time.Unix(0, at), err == nil, err
}
