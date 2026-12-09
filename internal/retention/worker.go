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

package retention

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/store"
)

const (
	defaultCheckInterval = 30 * time.Second
	eventMessagesPruned  = "messages.pruned"
)

// Store is the persistence surface used by the retention worker.
type Store interface {
	RetentionSettings(ctx context.Context) (store.RetentionSettings, error)
	UpdateRetentionSettings(ctx context.Context, settings store.RetentionSettings, now time.Time) error
	RetentionStatus(ctx context.Context) (store.RetentionStatus, error)
	ReconcileMessageCount(ctx context.Context, now time.Time) (int64, error)
	MessageCount(ctx context.Context) (int64, error)
	OldestMessageAt(ctx context.Context) (time.Time, bool, error)
	PruneOldestMessages(ctx context.Context, limit int, now time.Time) (store.MessagePruneResult, error)
	ReclaimDisk(ctx context.Context) error
}

// Publisher sends channel-scoped gateway dispatches.
type Publisher interface {
	PublishChannel(channelID, event string, data any) error
}

// PrunedEvent is the messages.pruned payload. BeforeMessageID is the oldest
// surviving message in the channel after the batch, or nil when it is empty.
type PrunedEvent struct {
	ChannelID       string  `json:"channel_id"`
	BeforeMessageID *string `json:"before_message_id"`
	DeletedCount    int     `json:"deleted_count"`
}

// Worker applies retention settings and evicts over-limit messages in the
// background. Wakeups are coalesced and never block the request path.
type Worker struct {
	store     Store
	publisher Publisher
	logger    *slog.Logger
	now       func() time.Time

	enabled atomic.Bool
	wake    chan struct{}

	mu               sync.Mutex
	pendingDrain     bool
	pendingReconcile bool
}

// NewWorker builds a retention worker. A nil publisher skips events.
func NewWorker(st Store, publisher Publisher, logger *slog.Logger) *Worker {
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{
		store:     st,
		publisher: publisher,
		logger:    logger,
		now:       time.Now,
		wake:      make(chan struct{}, 1),
	}
}

// Status returns the stored settings and counters.
func (w *Worker) Status(ctx context.Context) (Status, error) {
	raw, err := w.store.RetentionStatus(ctx)
	if err != nil {
		return Status{}, err
	}
	return statusFromStore(raw), nil
}

// Update atomically persists a validated partial update and wakes the worker.
// Enabling retention requests a reconciliation before the drain.
func (w *Worker) Update(ctx context.Context, update Update) (Status, error) {
	raw, err := w.store.RetentionSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	current := settingsFromStore(raw)
	next, err := update.Apply(current)
	if err != nil {
		return Status{}, err
	}
	if err := w.store.UpdateRetentionSettings(ctx, next.toStore(), w.now().UTC().Truncate(time.Millisecond)); err != nil {
		return Status{}, err
	}
	w.enabled.Store(next.Enabled)
	if next.Enabled {
		w.signal(!current.Enabled)
	}
	return w.Status(ctx)
}

// Notify requests a non-blocking drain check after a message insert. It is a
// no-op while retention is disabled.
func (w *Worker) Notify() {
	if !w.enabled.Load() {
		return
	}
	w.signal(false)
}

// Run reconciles the count and drains once, then processes timer and signal
// wakeups until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	w.runPass(ctx, true)

	timer := time.NewTimer(w.nextInterval(ctx))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			drain, reconcile := w.takeWake()
			if reconcile {
				w.runPass(ctx, true)
			} else if drain {
				w.runPass(ctx, false)
			}
			timer.Reset(w.nextInterval(ctx))
		case <-timer.C:
			w.runPass(ctx, false)
			timer.Reset(w.nextInterval(ctx))
		}
	}
}

func (w *Worker) runPass(ctx context.Context, reconcile bool) {
	if ctx.Err() != nil {
		return
	}
	if reconcile {
		if _, err := w.ReconcileOnce(ctx); err != nil && ctx.Err() == nil {
			w.logger.Warn("retention reconciliation failed", "error", err)
		}
	}
	if _, err := w.DrainOnce(ctx); err != nil && ctx.Err() == nil {
		w.logger.Warn("retention drain failed", "error", err)
	}
}

// ReconcileOnce repairs the stored count from COUNT(*) and returns it.
func (w *Worker) ReconcileOnce(ctx context.Context) (int64, error) {
	count, err := w.store.ReconcileMessageCount(ctx, w.now().UTC().Truncate(time.Millisecond))
	if err != nil {
		return 0, err
	}
	w.logger.Info("retention reconciled message count", "message_count", count)
	return count, nil
}

// DrainOnce evicts oldest messages until the stored count is at or below the
// configured limit. It returns the number of messages deleted in this pass.
func (w *Worker) DrainOnce(ctx context.Context) (int, error) {
	raw, err := w.store.RetentionSettings(ctx)
	if err != nil {
		return 0, err
	}
	settings := settingsFromStore(raw)
	w.enabled.Store(settings.Enabled)
	if !settings.Enabled {
		return 0, nil
	}

	startedAt := w.now().UTC().Truncate(time.Millisecond)
	lag := time.Duration(0)
	if oldest, ok, err := w.store.OldestMessageAt(ctx); err == nil && ok {
		lag = startedAt.Sub(oldest)
		if lag < 0 {
			lag = 0
		}
	}

	deleted := 0
	var drainErr error
	for ctx.Err() == nil && w.enabled.Load() {
		count, err := w.store.MessageCount(ctx)
		if err != nil {
			drainErr = err
			break
		}
		if count <= int64(settings.MaxMessages) {
			break
		}
		limit := settings.BatchSize
		excess := count - int64(settings.MaxMessages)
		if int64(limit) > excess {
			limit = int(excess)
		}
		result, err := w.store.PruneOldestMessages(ctx, limit, w.now().UTC().Truncate(time.Millisecond))
		if err != nil {
			drainErr = err
			break
		}
		if result.Deleted == 0 {
			break
		}
		deleted += result.Deleted
		w.publishPruned(result)
	}

	if deleted > 0 {
		if ctx.Err() == nil {
			if err := w.store.ReclaimDisk(ctx); err != nil {
				w.logger.Warn("retention disk reclamation failed", "error", err)
			}
		}
		count, countErr := w.store.MessageCount(ctx)
		if countErr != nil {
			count = -1
		}
		w.logger.Info("retention evicted messages",
			"deleted", deleted,
			"message_count", count,
			"max_messages", settings.MaxMessages,
			"lag_seconds", lag.Seconds(),
			"last_run_at", protocol.FormatTimestamp(startedAt),
		)
		if count > int64(settings.MaxMessages) {
			w.logger.Warn("retention is not keeping up with inserts",
				"message_count", count,
				"max_messages", settings.MaxMessages,
			)
		}
	}
	return deleted, drainErr
}

func (w *Worker) publishPruned(result store.MessagePruneResult) {
	if w.publisher == nil {
		return
	}
	for _, group := range result.Groups {
		payload := PrunedEvent{
			ChannelID:       group.ChannelID,
			BeforeMessageID: group.BeforeMessageID,
			DeletedCount:    group.DeletedCount,
		}
		if err := w.publisher.PublishChannel(group.ChannelID, eventMessagesPruned, payload); err != nil {
			w.logger.Warn("retention event publish failed",
				"event", eventMessagesPruned,
				"channel_id", group.ChannelID,
				"error", err,
			)
		}
	}
}

func (w *Worker) signal(reconcile bool) {
	w.mu.Lock()
	if reconcile {
		w.pendingReconcile = true
	} else {
		w.pendingDrain = true
	}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Worker) takeWake() (drain, reconcile bool) {
	w.mu.Lock()
	drain = w.pendingDrain
	reconcile = w.pendingReconcile
	w.pendingDrain = false
	w.pendingReconcile = false
	w.mu.Unlock()
	return drain, reconcile
}

func (w *Worker) nextInterval(ctx context.Context) time.Duration {
	if ctx.Err() != nil {
		return defaultCheckInterval
	}
	raw, err := w.store.RetentionSettings(ctx)
	if err != nil {
		w.logger.Warn("retention settings unavailable; using default interval", "error", err)
		return defaultCheckInterval
	}
	settings := settingsFromStore(raw)
	if settings.CheckIntervalMS < MinCheckIntervalMS {
		return defaultCheckInterval
	}
	return settings.Interval()
}
