package highscore

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// addNEntries loads an empty store at path and adds n entries with
// ascending scores 1..n so tests can assert truncation and sorting.
func addNEntries(t *testing.T, path string, max, n int) *Store {
	t.Helper()

	s, err := LoadStore(path, max)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	for i := 1; i <= n; i++ {
		if err := s.Add("piper", i); err != nil {
			t.Fatalf("Add score %d: %v", i, err)
		}
	}
	return s
}

// TestTopTruncatesToMaxAndSortsDesc: add 12 entries => Top() has len 10,
// sorted descending.
func TestTopTruncatesToMaxAndSortsDesc(t *testing.T) {
	path := filepath.Join(t.TempDir(), "highscores.json")
	s := addNEntries(t, path, 10, 12)

	got := s.Top()
	if len(got) != 10 {
		t.Fatalf("Top() len = %d, want 10", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Score < got[i].Score {
			t.Fatalf("Top() not sorted desc at %d: %d < %d", i, got[i-1].Score, got[i].Score)
		}
	}
	// With scores 1..12 added, the top-10 must be scores 3..12 desc.
	if got[0].Score != 12 || got[len(got)-1].Score != 3 {
		t.Fatalf("Top() = [%d..%d], want [12..3]", got[0].Score, got[len(got)-1].Score)
	}
}

// TestQualifiesUnderCapacity: true when <10 entries stored.
func TestQualifiesUnderCapacity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "highscores.json")
	s := addNEntries(t, path, 10, 9) // 9 entries < max 10

	if !s.Qualifies(1) {
		t.Fatalf("Qualifies(1) with 9/10 entries = false, want true")
	}
	// A score below the current lowest still qualifies because the store
	// is not full.
	if !s.Qualifies(0) {
		t.Fatalf("Qualifies(0) below lowest with free slots = false, want true")
	}
}

// TestQualifiesFullStore: at 10 entries, true only when it beats the
// lowest; false when at or below the lowest.
func TestQualifiesFullStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "highscores.json")
	s := addNEntries(t, path, 10, 10) // 10 entries, scores 1..10, lowest = 1

	if !s.Qualifies(5) {
		t.Fatalf("Qualifies(5) at 10/10 beats lowest 1 = false, want true")
	}
	if s.Qualifies(1) {
		t.Fatalf("Qualifies(1) at 10/10 == lowest 1 = true, want false")
	}
	if s.Qualifies(0) {
		t.Fatalf("Qualifies(0) at 10/10 below lowest 1 = true, want false")
	}
}

// TestLoadStoreRoundTrip: LoadStore round-trips a file written by a prior Add.
func TestLoadStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "highscores.json")

	// Prior session: write a file via Add.
	before := addNEntries(t, path, 10, 3) // scores 1,2,3
	want := before.Top()
	if len(want) != 3 {
		t.Fatalf("setup: Top() len = %d, want 3", len(want))
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("Add did not persist file: %v", err)
	}

	// New session: load the same file.
	after, err := LoadStore(path, 10)
	if err != nil {
		t.Fatalf("LoadStore round-trip: %v", err)
	}
	got := after.Top()
	if len(got) != len(want) {
		t.Fatalf("round-trip len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("round-trip entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestLoadStoreMissingFile: a missing file yields an empty store, not an error.
func TestLoadStoreMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "highscores.json")

	s, err := LoadStore(path, 10)
	if err != nil {
		t.Fatalf("LoadStore(missing) = %v, want nil error", err)
	}
	if got := len(s.Top()); got != 0 {
		t.Fatalf("LoadStore(missing) Top() len = %d, want 0", got)
	}
}

// TestConcurrentAccess exercises the race detector over shared-store access:
// Add/Top/Qualifies all take the mutex and the store is shared across all
// SSH connections.
func TestConcurrentAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "highscores.json")
	s, err := LoadStore(path, 10)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s.Add("piper", i*100+j)
				s.Qualifies(j)
				s.Top()
			}
		}(i)
	}
	wg.Wait()
	if got := len(s.Top()); got != 10 {
		t.Fatalf("after concurrent adds Top() len = %d, want 10", got)
	}
}
