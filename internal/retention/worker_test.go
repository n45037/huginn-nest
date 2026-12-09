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
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func ptr[T any](value T) *T {
	return &value
}

type publishedEvent struct {
	ChannelID string
	Event     string
	Data      any
}

type fakePublisher struct {
	mu     sync.Mutex
	events []publishedEvent
	err    error
}

func (f *fakePublisher) PublishChannel(channelID, event string, data any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, publishedEvent{ChannelID: channelID, Event: event, Data: data})
	return f.err
}

func (f *fakePublisher) snapshot() []publishedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]publishedEvent(nil), f.events...)
}

type fakeStore struct {
	mu sync.Mutex

	settings  store.RetentionSettings
	count     int64
	reconcile int64

	pruneGroups  []store.MessagePruneGroup
	pruneDeleted int
	pruneNoop    bool
	pruneErr     error
	pruneCalls   int
	pruneLimits  []int

	reconcileCalls int
	reclaimCalls   int
	updateCalls    int
	oldest         time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings:     store.DefaultRetentionSettings(),
		reconcile:    -1,
		pruneDeleted: 1,
	}
}

func (f *fakeStore) RetentionSettings(context.Context) (store.RetentionSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings, nil
}

func (f *fakeStore) UpdateRetentionSettings(_ context.Context, settings store.RetentionSettings, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings = settings
	f.updateCalls++
	return nil
}

func (f *fakeStore) RetentionStatus(context.Context) (store.RetentionStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return store.RetentionStatus{Settings: f.settings, MessageCount: f.count}, nil
}

func (f *fakeStore) ReconcileMessageCount(context.Context, time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconcileCalls++
	if f.reconcile >= 0 {
		f.count = f.reconcile
	}
	return f.count, nil
}

func (f *fakeStore) MessageCount(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count, nil
}

func (f *fakeStore) OldestMessageAt(context.Context) (time.Time, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oldest.IsZero() {
		return time.Time{}, false, nil
	}
	return f.oldest, true, nil
}

func (f *fakeStore) PruneOldestMessages(_ context.Context, limit int, _ time.Time) (store.MessagePruneResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneCalls++
	f.pruneLimits = append(f.pruneLimits, limit)
	if f.pruneErr != nil {
		return store.MessagePruneResult{}, f.pruneErr
	}
	if f.pruneNoop {
		return store.MessagePruneResult{}, nil
	}
	deleted := f.pruneDeleted
	if deleted < 1 {
		deleted = 1
	}
	if deleted > limit {
		deleted = limit
	}
	if int64(deleted) > f.count {
		deleted = int(f.count)
	}
	f.count -= int64(deleted)
	groups := f.pruneGroups
	if groups == nil {
		groups = []store.MessagePruneGroup{{
			ChannelID:       "chn_fake",
			BeforeMessageID: ptr("msg_boundary"),
			DeletedCount:    deleted,
		}}
	}
	return store.MessagePruneResult{Deleted: deleted, Groups: groups}, nil
}

func (f *fakeStore) ReclaimDisk(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reclaimCalls++
	return nil
}

func (f *fakeStore) counters() (prune, reconcile, reclaim, update int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pruneCalls, f.reconcileCalls, f.reclaimCalls, f.updateCalls
}

func (f *fakeStore) setCount(count int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count = count
}

func (f *fakeStore) limits() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.pruneLimits...)
}

func TestUpdateApplyValidation(t *testing.T) {
	current := DefaultSettings()
	tests := []struct {
		name  string
		apply Update
		field string
	}{
		{name: "empty", apply: Update{}, field: "request"},
		{name: "max too small", apply: Update{MaxMessages: ptr(MinMaxMessages - 1)}, field: "max_messages"},
		{name: "max too large", apply: Update{MaxMessages: ptr(MaxMaxMessages + 1)}, field: "max_messages"},
		{name: "batch too small", apply: Update{BatchSize: ptr(MinBatchSize - 1)}, field: "batch_size"},
		{name: "batch too large", apply: Update{BatchSize: ptr(MaxBatchSize + 1)}, field: "batch_size"},
		{name: "interval too small", apply: Update{CheckIntervalMS: ptr(MinCheckIntervalMS - 1)}, field: "check_interval_ms"},
		{name: "interval too large", apply: Update{CheckIntervalMS: ptr(MaxCheckIntervalMS + 1)}, field: "check_interval_ms"},
		{
			name:  "batch exceeds max",
			apply: Update{MaxMessages: ptr(100), BatchSize: ptr(101)},
			field: "batch_size",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.apply.Apply(current)
			var fieldErr *FieldError
			if !errors.As(err, &fieldErr) {
				t.Fatalf("error = %v, want FieldError", err)
			}
			if fieldErr.Field != tt.field {
				t.Fatalf("field = %q, want %q", fieldErr.Field, tt.field)
			}
		})
	}

	next, err := (Update{
		Enabled:         ptr(true),
		MaxMessages:     ptr(500),
		BatchSize:       ptr(50),
		CheckIntervalMS: ptr(5000),
	}).Apply(current)
	if err != nil {
		t.Fatalf("valid update: %v", err)
	}
	want := Settings{Enabled: true, MaxMessages: 500, BatchSize: 50, CheckIntervalMS: 5000}
	if next != want {
		t.Fatalf("next = %+v, want %+v", next, want)
	}
	if current != DefaultSettings() {
		t.Fatalf("Apply mutated its input: %+v", current)
	}
}

func TestUpdatePersistsAndSignals(t *testing.T) {
	st := newFakeStore()
	worker := NewWorker(st, nil, testLogger())
	ctx := context.Background()

	status, err := worker.Update(ctx, Update{Enabled: ptr(true), MaxMessages: ptr(500), BatchSize: ptr(100)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !status.Settings.Enabled || status.Settings.MaxMessages != 500 || status.Settings.BatchSize != 100 {
		t.Fatalf("status = %+v", status)
	}
	if _, _, _, updates := st.counters(); updates != 1 {
		t.Fatalf("updates = %d, want 1", updates)
	}
	drain, reconcile := worker.takeWake()
	if drain || !reconcile {
		t.Fatalf("wake after enable = drain %v reconcile %v", drain, reconcile)
	}

	worker.Notify()
	drain, reconcile = worker.takeWake()
	if !drain || reconcile {
		t.Fatalf("wake after notify = drain %v reconcile %v", drain, reconcile)
	}

	if _, err := worker.Update(ctx, Update{Enabled: ptr(false)}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	worker.Notify()
	if drain, reconcile = worker.takeWake(); drain || reconcile {
		t.Fatalf("wake while disabled = drain %v reconcile %v", drain, reconcile)
	}
}

func TestUpdateValidationDoesNotPersist(t *testing.T) {
	st := newFakeStore()
	worker := NewWorker(st, nil, testLogger())
	if _, err := worker.Update(context.Background(), Update{BatchSize: ptr(10001)}); err == nil {
		t.Fatal("invalid update succeeded")
	}
	if _, _, _, updates := st.counters(); updates != 0 {
		t.Fatalf("updates = %d, want 0", updates)
	}
}

func TestDrainOnceDisabledIsNoop(t *testing.T) {
	st := newFakeStore()
	st.setCount(1000)
	worker := NewWorker(st, nil, testLogger())
	deleted, err := worker.DrainOnce(context.Background())
	if err != nil || deleted != 0 {
		t.Fatalf("DrainOnce = %d, %v", deleted, err)
	}
	if prune, _, reclaim, _ := st.counters(); prune != 0 || reclaim != 0 {
		t.Fatalf("prune = %d, reclaim = %d", prune, reclaim)
	}
}

func TestDrainOnceHysteresisAndEvents(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 4
	settings.BatchSize = 2
	st.settings = settings
	st.setCount(10)
	st.pruneDeleted = 2
	st.pruneGroups = []store.MessagePruneGroup{
		{ChannelID: "chn_a", BeforeMessageID: ptr("msg_next"), DeletedCount: 2},
	}
	publisher := &fakePublisher{}
	worker := NewWorker(st, publisher, testLogger())

	deleted, err := worker.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("DrainOnce: %v", err)
	}
	if deleted != 6 {
		t.Fatalf("deleted = %d, want 6", deleted)
	}
	if count, _ := st.MessageCount(context.Background()); count != 4 {
		t.Fatalf("remaining count = %d, want 4", count)
	}
	prune, _, reclaim, _ := st.counters()
	if prune != 3 {
		t.Fatalf("prune calls = %d, want 3", prune)
	}
	if reclaim != 1 {
		t.Fatalf("reclaim calls = %d, want 1", reclaim)
	}
	events := publisher.snapshot()
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	for _, event := range events {
		if event.Event != "messages.pruned" || event.ChannelID != "chn_a" {
			t.Fatalf("event = %+v", event)
		}
		payload, ok := event.Data.(PrunedEvent)
		if !ok {
			t.Fatalf("payload type = %T", event.Data)
		}
		if payload.BeforeMessageID == nil || *payload.BeforeMessageID != "msg_next" || payload.DeletedCount != 2 {
			t.Fatalf("payload = %+v", payload)
		}
	}
}

func TestDrainOnceStopsAtLimit(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 4
	settings.BatchSize = 2
	st.settings = settings
	st.setCount(4)
	worker := NewWorker(st, nil, testLogger())

	deleted, err := worker.DrainOnce(context.Background())
	if err != nil || deleted != 0 {
		t.Fatalf("DrainOnce = %d, %v", deleted, err)
	}
	if prune, _, reclaim, _ := st.counters(); prune != 0 || reclaim != 0 {
		t.Fatalf("prune = %d, reclaim = %d", prune, reclaim)
	}
}

func TestDrainOnceDoesNotOvershootLimit(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 100
	settings.BatchSize = 100
	st.settings = settings
	st.setCount(101)
	st.pruneDeleted = 100
	worker := NewWorker(st, nil, testLogger())

	deleted, err := worker.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("DrainOnce: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if count, _ := st.MessageCount(context.Background()); count != 100 {
		t.Fatalf("remaining count = %d, want 100", count)
	}
	if limits := st.limits(); len(limits) != 1 || limits[0] != 1 {
		t.Fatalf("prune limits = %v, want [1]", limits)
	}
	prune, _, reclaim, _ := st.counters()
	if prune != 1 || reclaim != 1 {
		t.Fatalf("prune = %d, reclaim = %d", prune, reclaim)
	}
}

func TestDrainOnceNoProgressStops(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 1
	settings.BatchSize = 1
	st.settings = settings
	st.setCount(10)
	st.pruneNoop = true
	worker := NewWorker(st, nil, testLogger())

	deleted, err := worker.DrainOnce(context.Background())
	if err != nil || deleted != 0 {
		t.Fatalf("DrainOnce = %d, %v", deleted, err)
	}
	if prune, _, reclaim, _ := st.counters(); prune != 1 || reclaim != 0 {
		t.Fatalf("prune = %d, reclaim = %d", prune, reclaim)
	}
}

func TestDrainOncePruneError(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 1
	settings.BatchSize = 1
	st.settings = settings
	st.setCount(10)
	st.pruneErr = errors.New("boom")
	worker := NewWorker(st, nil, testLogger())

	if _, err := worker.DrainOnce(context.Background()); !errors.Is(err, st.pruneErr) {
		t.Fatalf("error = %v", err)
	}
}

func TestPrunedEventNullBoundary(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 1
	settings.BatchSize = 1
	st.settings = settings
	st.setCount(2)
	st.pruneDeleted = 1
	st.pruneGroups = []store.MessagePruneGroup{{ChannelID: "chn_empty", DeletedCount: 1}}
	publisher := &fakePublisher{}
	worker := NewWorker(st, publisher, testLogger())

	if _, err := worker.DrainOnce(context.Background()); err != nil {
		t.Fatalf("DrainOnce: %v", err)
	}
	events := publisher.snapshot()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	payload, ok := events[0].Data.(PrunedEvent)
	if !ok || payload.BeforeMessageID != nil || payload.DeletedCount != 1 {
		t.Fatalf("payload = %+v (%T)", events[0].Data, events[0].Data)
	}
}

func TestPublishFailureDoesNotStopDrain(t *testing.T) {
	st := newFakeStore()
	settings := store.DefaultRetentionSettings()
	settings.Enabled = true
	settings.MaxMessages = 1
	settings.BatchSize = 1
	st.settings = settings
	st.setCount(2)
	st.pruneDeleted = 1
	publisher := &fakePublisher{err: errors.New("gateway down")}
	worker := NewWorker(st, publisher, testLogger())

	deleted, err := worker.DrainOnce(context.Background())
	if err != nil || deleted != 1 {
		t.Fatalf("DrainOnce = %d, %v", deleted, err)
	}
	if count, _ := st.MessageCount(context.Background()); count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

func TestRunReconcilesAtStartupAndStops(t *testing.T) {
	st := newFakeStore()
	st.setCount(7)
	st.reconcile = 7
	worker := NewWorker(st, nil, testLogger())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, reconcile, _, _ := st.counters(); reconcile > 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("worker did not reconcile at startup")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
}

func TestNextIntervalFallsBack(t *testing.T) {
	st := newFakeStore()
	worker := NewWorker(st, nil, testLogger())
	settings := store.DefaultRetentionSettings()
	settings.CheckIntervalMS = 5000
	st.settings = settings
	if got := worker.nextInterval(context.Background()); got != 5*time.Second {
		t.Fatalf("interval = %v, want 5s", got)
	}
	settings.CheckIntervalMS = 0
	st.settings = settings
	if got := worker.nextInterval(context.Background()); got != defaultCheckInterval {
		t.Fatalf("fallback interval = %v, want %v", got, defaultCheckInterval)
	}
}
