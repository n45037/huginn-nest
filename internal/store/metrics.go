// Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
// Copyright (C) 2026 Artemii Fedotov (n45037)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// MetricsSnapshot is one point-in-time set of database counters used by the
// metrics collector.
type MetricsSnapshot struct {
	Messages         int64
	Attachments      int64
	PendingDeletions int64
}

// MetricsSnapshot reads the counters exposed to Prometheus.
func (s *Store) MetricsSnapshot(ctx context.Context) (MetricsSnapshot, error) {
	var snapshot MetricsSnapshot
	err := s.db.QueryRowContext(ctx, `SELECT message_count FROM nest_stats WHERE id = 1`).
		Scan(&snapshot.Messages)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		snapshot.Messages = 0
	case err != nil:
		return MetricsSnapshot{}, fmt.Errorf("read message count: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments`).
		Scan(&snapshot.Attachments); err != nil {
		return MetricsSnapshot{}, fmt.Errorf("count attachments: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_file_deletions`).
		Scan(&snapshot.PendingDeletions); err != nil {
		return MetricsSnapshot{}, fmt.Errorf("count pending deletions: %w", err)
	}
	return snapshot, nil
}
