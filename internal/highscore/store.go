// Package highscore stores the shared top-N high-score entries.
package highscore

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
)

// Entry is a single high-score record.
type Entry struct {
	Name  string `json:"name"`
	Score int    `json:"score"`
	At    int64  `json:"at"`
}

// Store is a concurrency-safe, top-N high-score store shared across all
// SSH connections. Entries are kept sorted descending by Score.
type Store struct {
	mu   sync.RWMutex
	path string
	max  int
	ents []Entry
}

// LoadStore reads the JSON file at path and returns a Store holding at
// most max entries. A missing file is treated as an empty store, not an
// error. Malformed JSON returns an error.
func LoadStore(path string, max int) (*Store, error) {
	s := &Store{path: path, max: max}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil // missing file => empty store (not fatal)
		}
		return nil, err
	}

	var ents []Entry
	if err := json.Unmarshal(data, &ents); err != nil {
		return nil, err
	}

	sort.Slice(ents, func(i, j int) bool { return ents[i].Score > ents[j].Score })
	if len(ents) > max {
		ents = ents[:max]
	}
	s.ents = ents
	return s, nil
}

// Qualifies reports whether a score of the given value would earn a slot:
// true while the store is below capacity, or when the score beats the
// current lowest entry.
func (s *Store) Qualifies(score int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.ents) < s.max {
		return true
	}
	lowest := s.ents[len(s.ents)-1].Score
	return score > lowest
}

// Add inserts a new entry, keeps the store sorted descending by Score and
// truncated to max entries, and persists it atomically to disk.
func (s *Store) Add(name string, score int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	e := Entry{Name: name, Score: score}
	i := sort.Search(len(s.ents), func(i int) bool { return s.ents[i].Score < score })
	s.ents = append(s.ents, Entry{})
	copy(s.ents[i+1:], s.ents[i:])
	s.ents[i] = e

	if len(s.ents) > s.max {
		s.ents = s.ents[:s.max]
	}

	return s.persistLocked()
}

// Top returns a copy of the current entries, sorted descending by Score,
// safe for concurrent readers.
func (s *Store) Top() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Entry, len(s.ents))
	copy(out, s.ents)
	return out
}

// splitPath splits a slash-separated path into its directory and base
// components (same semantics as path/filepath for slash paths) without
// importing path/filepath.
func splitPath(path string) (dir, base string) {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			dir, base = path[:i], path[i+1:]
			if dir == "" {
				dir = "/" // absolute path with single slash, e.g. "/file"
			}
			return dir, base
		}
	}
	return ".", path
}

// persistLocked writes the store to s.path atomically via a temp file plus
// rename. The caller must hold s.mu.
func (s *Store) persistLocked() error {
	data, err := json.MarshalIndent(s.ents, "", "  ")
	if err != nil {
		return err
	}

	dir, base := splitPath(s.path)
	tmp, err := os.CreateTemp(dir, base+".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	defer os.Remove(tmpName) // no-op once renamed; cleans up on failure paths

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	return nil
}
