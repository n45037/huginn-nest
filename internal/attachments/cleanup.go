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

package attachments

import (
	"context"
	"log/slog"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

const (
	defaultCleanupInterval = 30 * time.Second
	defaultCleanupBatch    = 100
	maxRetryBackoff        = time.Hour
)

// DeletionStore is the file-deletion queue persistence surface.
type DeletionStore interface {
	DueFileDeletions(ctx context.Context, now time.Time, limit int) ([]store.FileDeletion, error)
	CompleteFileDeletion(ctx context.Context, deletionID string) error
	RetryFileDeletion(ctx context.Context, deletionID string, attempts int, next time.Time) error
	PruneUnattachedAttachments(ctx context.Context, olderThan time.Time) (int, error)
}

// FileDeleter removes a stored file by key.
type FileDeleter interface {
	Delete(key string) error
}

// CleanupWorker drains queued attachment deletions and prunes stale unattached
// uploads. It retries failures with exponential backoff.
type CleanupWorker struct {
	store    DeletionStore
	files    FileDeleter
	logger   *slog.Logger
	now      func() time.Time
	interval time.Duration
	batch    int
}

// NewCleanupWorker builds the worker.
func NewCleanupWorker(store DeletionStore, files FileDeleter, logger *slog.Logger) *CleanupWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &CleanupWorker{
		store:    store,
		files:    files,
		logger:   logger,
		now:      time.Now,
		interval: defaultCleanupInterval,
		batch:    defaultCleanupBatch,
	}
}

// Run drains the queue until ctx is cancelled. It does one pass immediately.
func (w *CleanupWorker) Run(ctx context.Context) {
	w.runOnce(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

// DrainOnce removes due files. Successful removals complete the row; failures
// increment attempts and schedule the next retry.
func (w *CleanupWorker) DrainOnce(ctx context.Context) (int, error) {
	deletions, err := w.store.DueFileDeletions(ctx, w.now().UTC().Truncate(time.Millisecond), w.batch)
	if err != nil {
		return 0, err
	}
	completed := 0
	for _, deletion := range deletions {
		if err := w.files.Delete(deletion.StorageKey); err != nil {
			attempts := deletion.Attempts + 1
			next := w.now().UTC().Truncate(time.Millisecond).Add(retryBackoff(attempts))
			if retryErr := w.store.RetryFileDeletion(ctx, deletion.ID, attempts, next); retryErr != nil {
				return completed, retryErr
			}
			w.logger.Warn("attachment deletion failed",
				"storage_key", deletion.StorageKey,
				"attempts", attempts,
				"error", err,
			)
			continue
		}
		if err := w.store.CompleteFileDeletion(ctx, deletion.ID); err != nil {
			return completed, err
		}
		completed++
	}
	return completed, nil
}

// PruneOnce queues and removes unattached uploads older than UnattachedTTL.
func (w *CleanupWorker) PruneOnce(ctx context.Context) (int, error) {
	cutoff := w.now().UTC().Truncate(time.Millisecond).Add(-UnattachedTTL)
	pruned, err := w.store.PruneUnattachedAttachments(ctx, cutoff)
	if err != nil {
		return 0, err
	}
	if pruned > 0 {
		w.logger.Info("pruned unattached attachments", "count", pruned)
	}
	return pruned, nil
}

func (w *CleanupWorker) runOnce(ctx context.Context) {
	if _, err := w.DrainOnce(ctx); err != nil && ctx.Err() == nil {
		w.logger.Warn("attachment cleanup drain failed", "error", err)
	}
	if _, err := w.PruneOnce(ctx); err != nil && ctx.Err() == nil {
		w.logger.Warn("attachment cleanup prune failed", "error", err)
	}
}

func retryBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 12 {
		attempts = 12
	}
	backoff := 5 * time.Second * time.Duration(1<<uint(attempts-1))
	if backoff > maxRetryBackoff {
		return maxRetryBackoff
	}
	return backoff
}
