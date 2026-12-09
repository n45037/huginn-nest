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
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/huginn/huginn-nest/internal/id"
)

func insertMessageAt(t *testing.T, st *Store, channelID, authorID, nonce string, at time.Time) Message {
	t.Helper()
	messageID, err := id.New("msg")
	if err != nil {
		t.Fatalf("message id: %v", err)
	}
	message, err := st.CreateMessage(context.Background(), Message{
		ID:        messageID,
		ChannelID: channelID,
		AuthorID:  authorID,
		Content:   "hello",
		Embeds:    json.RawMessage(`[]`),
		Nonce:     nonce,
		CreatedAt: at,
	}, nil, nil)
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	return message
}

func messageCountRows(t *testing.T, st *Store) int64 {
	t.Helper()
	var count int64
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

func TestRetentionSettingsDefaultsAndUpdate(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	settings, err := st.RetentionSettings(ctx)
	if err != nil {
		t.Fatalf("RetentionSettings: %v", err)
	}
	if settings != DefaultRetentionSettings() {
		t.Fatalf("default settings = %+v, want %+v", settings, DefaultRetentionSettings())
	}

	status, err := st.RetentionStatus(ctx)
	if err != nil {
		t.Fatalf("RetentionStatus: %v", err)
	}
	if status.MessageCount != 0 || status.LastEvictedAt != nil || status.LastReconciledAt != nil {
		t.Fatalf("initial status = %+v", status)
	}

	updated := RetentionSettings{
		Enabled:         true,
		MaxMessages:     500,
		BatchSize:       50,
		CheckIntervalMS: 5000,
	}
	if err := st.UpdateRetentionSettings(ctx, updated, authTestNow); err != nil {
		t.Fatalf("UpdateRetentionSettings: %v", err)
	}
	settings, err = st.RetentionSettings(ctx)
	if err != nil {
		t.Fatalf("RetentionSettings after update: %v", err)
	}
	if settings != updated {
		t.Fatalf("updated settings = %+v, want %+v", settings, updated)
	}

	user := seedMember(t, st, testPublicKey("retention-settings"), "retentionsettings", authTestNow)
	_, channel := testChannel(t, st, "retention-settings")
	insertMessageAt(t, st, channel.ID, user.ID, "nonce-retention-0001", authTestNow)
	insertMessageAt(t, st, channel.ID, user.ID, "nonce-retention-0002", authTestNow.Add(time.Second))

	if _, err := st.db.Exec(`UPDATE nest_stats SET message_count = 42 WHERE id = 1`); err != nil {
		t.Fatalf("drift count: %v", err)
	}
	reconciledAt := authTestNow.Add(time.Minute)
	count, err := st.ReconcileMessageCount(ctx, reconciledAt)
	if err != nil {
		t.Fatalf("ReconcileMessageCount: %v", err)
	}
	if count != 2 {
		t.Fatalf("reconciled count = %d, want 2", count)
	}
	status, err = st.RetentionStatus(ctx)
	if err != nil {
		t.Fatalf("RetentionStatus after reconcile: %v", err)
	}
	if status.MessageCount != 2 || status.LastReconciledAt == nil ||
		!status.LastReconciledAt.Equal(reconciledAt) {
		t.Fatalf("reconciled status = %+v", status)
	}
}

func TestMessageCountTriggers(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("count-trigger"), "counttrigger", authTestNow)
	_, channel := testChannel(t, st, "count-trigger")

	first := insertMessageAt(t, st, channel.ID, user.ID, "nonce-count-0001", authTestNow)
	insertMessageAt(t, st, channel.ID, user.ID, "nonce-count-0002", authTestNow.Add(time.Second))

	count, err := st.MessageCount(ctx)
	if err != nil || count != 2 {
		t.Fatalf("count after insert = %d, %v; want 2", count, err)
	}

	deleted, err := st.DeleteMessage(ctx, first.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteMessage = %v, %v", deleted, err)
	}
	count, err = st.MessageCount(ctx)
	if err != nil || count != 1 {
		t.Fatalf("count after delete = %d, %v; want 1", count, err)
	}

	if err := st.DeleteChannel(ctx, channel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	count, err = st.MessageCount(ctx)
	if err != nil || count != 0 {
		t.Fatalf("count after channel delete = %d, %v; want 0", count, err)
	}
	if rows := messageCountRows(t, st); rows != 0 {
		t.Fatalf("message rows after channel delete = %d, want 0", rows)
	}
}

func TestPruneOldestMessages(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("prune-user"), "pruneuser", authTestNow)
	_, channelA := testChannel(t, st, "prune-a")
	_, channelB := testChannel(t, st, "prune-b")

	base := authTestNow
	firstA := insertMessageAt(t, st, channelA.ID, user.ID, "nonce-prune-a1", base)
	insertMessageAt(t, st, channelB.ID, user.ID, "nonce-prune-b1", base.Add(time.Second))
	insertMessageAt(t, st, channelA.ID, user.ID, "nonce-prune-a2", base.Add(2*time.Second))
	lastB := insertMessageAt(t, st, channelB.ID, user.ID, "nonce-prune-b2", base.Add(3*time.Second))
	lastA := insertMessageAt(t, st, channelA.ID, user.ID, "nonce-prune-a3", base.Add(4*time.Second))

	testAttachment(t, st, channelA.ID, user.ID, firstA.ID, "evicted-key", base)
	testAttachment(t, st, channelA.ID, user.ID, lastA.ID, "surviving-key", base)
	if _, err := st.db.Exec(`
		INSERT INTO message_mentions (message_id, user_id) VALUES (?, ?)
	`, firstA.ID, user.ID); err != nil {
		t.Fatalf("insert mention: %v", err)
	}
	if _, _, err := st.AddReaction(ctx, firstA.ID, user.ID, "👍", base); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}

	evictedAt := base.Add(time.Hour)
	result, err := st.PruneOldestMessages(ctx, 3, evictedAt)
	if err != nil {
		t.Fatalf("PruneOldestMessages: %v", err)
	}
	if result.Deleted != 3 {
		t.Fatalf("deleted = %d, want 3", result.Deleted)
	}
	groups := make(map[string]MessagePruneGroup, len(result.Groups))
	for _, group := range result.Groups {
		groups[group.ChannelID] = group
	}
	if group := groups[channelA.ID]; group.DeletedCount != 2 ||
		group.BeforeMessageID == nil || *group.BeforeMessageID != lastA.ID {
		t.Fatalf("channel A group = %+v", group)
	}
	if group := groups[channelB.ID]; group.DeletedCount != 1 ||
		group.BeforeMessageID == nil || *group.BeforeMessageID != lastB.ID {
		t.Fatalf("channel B group = %+v", group)
	}

	if rows := messageCountRows(t, st); rows != 2 {
		t.Fatalf("remaining rows = %d, want 2", rows)
	}
	count, err := st.MessageCount(ctx)
	if err != nil || count != 2 {
		t.Fatalf("stored count = %d, %v; want 2", count, err)
	}
	status, err := st.RetentionStatus(ctx)
	if err != nil {
		t.Fatalf("RetentionStatus: %v", err)
	}
	if status.LastEvictedAt == nil || !status.LastEvictedAt.Equal(evictedAt) {
		t.Fatalf("last_evicted_at = %v, want %v", status.LastEvictedAt, evictedAt)
	}

	var mentionCount, reactionCount int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM message_mentions WHERE message_id = ?`, firstA.ID).
		Scan(&mentionCount); err != nil {
		t.Fatalf("count mentions: %v", err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM reactions WHERE message_id = ?`, firstA.ID).
		Scan(&reactionCount); err != nil {
		t.Fatalf("count reactions: %v", err)
	}
	if mentionCount != 0 || reactionCount != 0 {
		t.Fatalf("cascade left mentions=%d reactions=%d", mentionCount, reactionCount)
	}

	due, err := st.DueFileDeletions(ctx, evictedAt.Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("DueFileDeletions: %v", err)
	}
	keys := make(map[string]bool, len(due))
	for _, deletion := range due {
		keys[deletion.StorageKey] = true
	}
	if !keys["evicted-key"] || keys["surviving-key"] {
		t.Fatalf("queued keys = %v", keys)
	}

	final, err := st.PruneOldestMessages(ctx, 10, evictedAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("PruneOldestMessages remaining: %v", err)
	}
	if final.Deleted != 2 || len(final.Groups) != 2 {
		t.Fatalf("final prune = %+v", final)
	}
	for _, group := range final.Groups {
		if group.BeforeMessageID != nil {
			t.Fatalf("empty channel boundary = %+v", group)
		}
	}
	if count, err := st.MessageCount(ctx); err != nil || count != 0 {
		t.Fatalf("final stored count = %d, %v; want 0", count, err)
	}
}

func TestPruneOldestMessagesInvalidLimit(t *testing.T) {
	st := openMigratedStore(t)
	for _, limit := range []int{0, -1, 10001} {
		if _, err := st.PruneOldestMessages(context.Background(), limit, authTestNow); err == nil {
			t.Fatalf("limit %d accepted", limit)
		}
	}
}

func TestPruneMessageCountConcurrentWriters(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("concurrent-prune"), "concurrentprune", authTestNow)
	_, channel := testChannel(t, st, "concurrent-prune")

	const initial = 20
	for i := 0; i < initial; i++ {
		insertMessageAt(t, st, channel.ID, user.ID,
			fmt.Sprintf("nonce-initial-%04d", i), authTestNow.Add(time.Duration(i)*time.Millisecond))
	}

	const writers = 4
	const perWriter = 10
	errs := make(chan error, writers+1)
	var wg sync.WaitGroup
	for writer := 0; writer < writers; writer++ {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				messageID, err := id.New("msg")
				if err != nil {
					errs <- err
					return
				}
				if _, err := st.CreateMessage(ctx, Message{
					ID:        messageID,
					ChannelID: channel.ID,
					AuthorID:  user.ID,
					Content:   "concurrent",
					Embeds:    json.RawMessage(`[]`),
					Nonce:     fmt.Sprintf("nonce-writer-%d-%04d", writer, i),
					CreatedAt: authTestNow.Add(time.Duration(initial+writer*perWriter+i) * time.Millisecond),
				}, nil, nil); err != nil {
					errs <- err
					return
				}
			}
		}(writer)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			if _, err := st.PruneOldestMessages(ctx, 2, authTestNow.Add(time.Hour)); err != nil {
				errs <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent writer: %v", err)
	}

	stored, err := st.MessageCount(ctx)
	if err != nil {
		t.Fatalf("MessageCount: %v", err)
	}
	actual := messageCountRows(t, st)
	if stored != actual {
		t.Fatalf("stored count = %d, actual = %d", stored, actual)
	}
	reconciled, err := st.ReconcileMessageCount(ctx, authTestNow.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("ReconcileMessageCount: %v", err)
	}
	if reconciled != actual {
		t.Fatalf("reconciled = %d, actual = %d", reconciled, actual)
	}
}

func TestReclaimDisk(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := seedMember(t, st, testPublicKey("reclaim-user"), "reclaimuser", authTestNow)
	_, channel := testChannel(t, st, "reclaim")
	for i := 0; i < 10; i++ {
		insertMessageAt(t, st, channel.ID, user.ID,
			fmt.Sprintf("nonce-reclaim-%04d", i), authTestNow.Add(time.Duration(i)*time.Second))
	}
	if _, err := st.PruneOldestMessages(ctx, 10, authTestNow.Add(time.Hour)); err != nil {
		t.Fatalf("PruneOldestMessages: %v", err)
	}
	if err := st.ReclaimDisk(ctx); err != nil {
		t.Fatalf("ReclaimDisk: %v", err)
	}

	var pageCount, freePages int
	if err := st.db.QueryRow(`PRAGMA page_count`).Scan(&pageCount); err != nil {
		t.Fatalf("page_count: %v", err)
	}
	if err := st.db.QueryRow(`PRAGMA freelist_count`).Scan(&freePages); err != nil {
		t.Fatalf("freelist_count: %v", err)
	}
	if freePages != 0 {
		t.Fatalf("freelist_count after reclaim = %d, want 0 (pages %d)", freePages, pageCount)
	}
}

func TestRetentionStatusMissingStatsRow(t *testing.T) {
	st := openMigratedStore(t)
	if _, err := st.db.Exec(`DELETE FROM nest_stats`); err != nil {
		t.Fatalf("delete stats: %v", err)
	}
	if _, err := st.RetentionStatus(context.Background()); err == nil {
		t.Fatal("RetentionStatus accepted a missing stats row")
	}
	if err := st.ReclaimDisk(context.Background()); err != nil {
		t.Fatalf("ReclaimDisk on empty database: %v", err)
	}
}

func TestDefaultRetentionSettings(t *testing.T) {
	want := RetentionSettings{
		Enabled:         false,
		MaxMessages:     100000,
		BatchSize:       1000,
		CheckIntervalMS: 30000,
	}
	if got := DefaultRetentionSettings(); got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}
}
