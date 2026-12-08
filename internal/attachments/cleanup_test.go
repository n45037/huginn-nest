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
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/store"
)

type retryCall struct {
	ID       string
	Attempts int
	Next     time.Time
}

type fakeDeletionStore struct {
	due        []store.FileDeletion
	completed  []string
	retried    []retryCall
	pruned     int
	pruneStart time.Time
	dueErr     error
	retryErr   error
	pruneErr   error
}

func (f *fakeDeletionStore) DueFileDeletions(context.Context, time.Time, int) ([]store.FileDeletion, error) {
	return f.due, f.dueErr
}

func (f *fakeDeletionStore) CompleteFileDeletion(_ context.Context, deletionID string) error {
	f.completed = append(f.completed, deletionID)
	return nil
}

func (f *fakeDeletionStore) RetryFileDeletion(_ context.Context, deletionID string, attempts int, next time.Time) error {
	f.retried = append(f.retried, retryCall{ID: deletionID, Attempts: attempts, Next: next})
	return f.retryErr
}

func (f *fakeDeletionStore) PruneUnattachedAttachments(_ context.Context, olderThan time.Time) (int, error) {
	f.pruneStart = olderThan
	return f.pruned, f.pruneErr
}

type fakeDeleter struct {
	deleted []string
	err     error
}

func (f *fakeDeleter) Delete(key string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = append(f.deleted, key)
	return nil
}

func testWorker(t *testing.T, store *fakeDeletionStore, files *fakeDeleter) (*CleanupWorker, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	worker := NewCleanupWorker(store, files, slog.New(slog.NewTextHandler(io.Discard, nil)))
	worker.now = func() time.Time { return now }
	return worker, now
}

func TestCleanupDrainSuccess(t *testing.T) {
	store := &fakeDeletionStore{due: []store.FileDeletion{
		{ID: "fdl_1", StorageKey: "key-one"},
		{ID: "fdl_2", StorageKey: "key-two"},
	}}
	files := &fakeDeleter{}
	worker, _ := testWorker(t, store, files)

	completed, err := worker.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("DrainOnce: %v", err)
	}
	if completed != 2 || len(store.completed) != 2 {
		t.Fatalf("completed = %d/%v", completed, store.completed)
	}
	if len(files.deleted) != 2 || files.deleted[0] != "key-one" {
		t.Fatalf("deleted = %v", files.deleted)
	}
	if len(store.retried) != 0 {
		t.Fatalf("retried = %+v", store.retried)
	}
}

func TestCleanupDrainRetries(t *testing.T) {
	store := &fakeDeletionStore{due: []store.FileDeletion{
		{ID: "fdl_1", StorageKey: "key-one", Attempts: 2},
	}}
	files := &fakeDeleter{err: errors.New("disk offline")}
	worker, now := testWorker(t, store, files)

	completed, err := worker.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("DrainOnce: %v", err)
	}
	if completed != 0 || len(store.completed) != 0 {
		t.Fatalf("completed = %d/%v", completed, store.completed)
	}
	if len(store.retried) != 1 {
		t.Fatalf("retried = %+v", store.retried)
	}
	retry := store.retried[0]
	if retry.ID != "fdl_1" || retry.Attempts != 3 {
		t.Fatalf("retry = %+v", retry)
	}
	if want := now.Add(20 * time.Second); !retry.Next.Equal(want) {
		t.Fatalf("next = %s, want %s", retry.Next, want)
	}
}

func TestCleanupPrunesUnattached(t *testing.T) {
	store := &fakeDeletionStore{pruned: 3}
	worker, now := testWorker(t, store, &fakeDeleter{})
	pruned, err := worker.PruneOnce(context.Background())
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}
	if pruned != 3 {
		t.Fatalf("pruned = %d", pruned)
	}
	if want := now.Add(-UnattachedTTL); !store.pruneStart.Equal(want) {
		t.Fatalf("prune cutoff = %s, want %s", store.pruneStart, want)
	}
}

func TestCleanupRunStopsOnCancel(t *testing.T) {
	store := &fakeDeletionStore{}
	worker, _ := testWorker(t, store, &fakeDeleter{})
	worker.interval = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	time.Sleep(15 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

func TestRetryBackoff(t *testing.T) {
	if got := retryBackoff(1); got != 5*time.Second {
		t.Fatalf("backoff 1 = %s", got)
	}
	if got := retryBackoff(4); got != 40*time.Second {
		t.Fatalf("backoff 4 = %s", got)
	}
	if got := retryBackoff(20); got != time.Hour {
		t.Fatalf("backoff cap = %s", got)
	}
}
