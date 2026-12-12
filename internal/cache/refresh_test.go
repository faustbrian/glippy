package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	return store
}

func testKey(t *testing.T, name string) Key {
	t.Helper()
	input := testKeyInput()
	input.Namespace = name
	key, err := BuildKey(input)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func entryModified(t *testing.T, store *Store, key Key) time.Time {
	t.Helper()
	information, err := store.root.Stat(entryName(key))
	if err != nil {
		t.Fatal(err)
	}
	return information.ModTime()
}

func ageEntry(t *testing.T, store *Store, key Key, stamp time.Time) {
	t.Helper()
	if err := store.root.Chtimes(entryName(key), stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestStoreHitRefreshesOnlyEntriesOlderThanTheInterval(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t)
	key := testKey(t, "refresh")
	if err := store.Put(ctx, key, []byte("payload")); err != nil {
		t.Fatal(err)
	}
	recent := time.Now().Add(-refreshInterval / 2).Truncate(time.Second)
	ageEntry(t, store, key, recent)
	if _, found, err := store.Get(ctx, key); err != nil || !found {
		t.Fatalf("Get() = %t, %v", found, err)
	}
	if got := entryModified(t, store, key); !got.Equal(recent) {
		t.Fatalf("a hit on a recent entry moved its time from %v to %v", recent, got)
	}
	old := time.Unix(1, 0)
	ageEntry(t, store, key, old)
	before := time.Now().Add(-time.Second)
	if _, found, err := store.Get(ctx, key); err != nil || !found {
		t.Fatalf("Get() = %t, %v", found, err)
	}
	if got := entryModified(t, store, key); got.Before(before) {
		t.Fatalf("a hit on an old entry left its time at %v", got)
	}
	// Writing the stored value again refreshes it too.
	ageEntry(t, store, key, old)
	if err := store.Put(ctx, key, []byte("payload")); err != nil {
		t.Fatal(err)
	}
	if got := entryModified(t, store, key); got.Before(before) {
		t.Fatalf("an equal Put left the entry's time at %v", got)
	}
}

// TestStorePruneKeepsEntriesThatRunsStillHit covers a cache past its entry
// limit: the oldest entries a run still reads survive, and newer entries
// nothing read since are pruned instead.
func TestStorePruneKeepsEntriesThatRunsStillHit(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t)
	const total = 20
	keys := make([]Key, total)
	for index := range keys {
		keys[index] = testKey(t, fmt.Sprintf("entry-%02d", index))
		if err := store.Put(ctx, keys[index], []byte("payload")); err != nil {
			t.Fatal(err)
		}
		// Entry 0 was written first.
		ageEntry(t, store, keys[index], time.Unix(int64(1_000 + index), 0))
	}
	// A later run reads the first five entries.
	for _, key := range keys[:5] {
		if _, found, err := store.Get(ctx, key); err != nil || !found {
			t.Fatalf("Get() = %t, %v", found, err)
		}
	}
	result, err := store.Prune(ctx, PruneOptions{MaxEntries: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.EntriesAfter != 9 {
		t.Fatalf("Prune() kept %d entries, want 9", result.EntriesAfter)
	}
	for index, key := range keys {
		_, state, _, err := store.load(key)
		if err != nil {
			t.Fatal(err)
		}
		// The read entries and the four newest unread ones survive.
		want := index < 5 || index >= total - 4
		if (state == entryValid) != want {
			t.Fatalf("entry %d kept = %t, want %t", index, state == entryValid, want)
		}
	}
}

func TestStoreReplaceOverwritesAValidEntry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t)
	key := testKey(t, "replace")
	if err := store.Put(ctx, key, []byte("stale")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, key, []byte("fresh")); !errors.Is(err, ErrConflict) {
		t.Fatalf("Put() over a different value = %v, want ErrConflict", err)
	}
	if err := store.Replace(ctx, key, []byte("fresh")); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.Get(ctx, key)
	if err != nil || !found || !bytes.Equal(got, []byte("fresh")) {
		t.Fatalf("Get() after Replace = %q, %t, %v", got, found, err)
	}
	// Replace also writes a missing entry, and checks its size.
	missing := testKey(t, "replace-missing")
	if err := store.Replace(ctx, missing, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(ctx, missing); err != nil || !found {
		t.Fatalf("Get() after Replace of a missing key = %t, %v", found, err)
	}
	if err := store.Replace(ctx, missing, make([]byte, MaxEntrySize + 1)); err == nil {
		t.Fatal("Replace() accepted an oversized payload")
	}
}
