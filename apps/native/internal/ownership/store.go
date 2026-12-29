package ownership

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type diskFile struct {
	Version int     `json:"version"`
	PRs     []Entry `json:"prs"`
}

// Store is the atomic JSON cache of PR ownership records.
type Store struct {
	path string
	now  func() time.Time
	log  func(string)

	mu      sync.Mutex
	entries []Entry
}

// Open loads path (or starts empty when it does not exist). Corrupt files are
// logged and ignored rather than blocking the Host.
func Open(path string, now func() time.Time, log func(string)) *Store {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = func(string) {}
	}
	s := &Store{path: path, now: now, log: log}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err != nil {
		log("ownership: read cache: " + err.Error())
		return s
	}
	var f diskFile
	if err := json.Unmarshal(b, &f); err != nil {
		log("ownership: decode cache: " + err.Error())
		return s
	}
	seen := make([]Entry, 0, len(f.PRs))
	for _, e := range f.PRs {
		e = cleanEntry(e)
		if e.WorkstreamID == "" || e.PRNumber <= 0 || !validRepo(e.Repo) {
			continue
		}
		dup := false
		for i := range seen {
			if sameEntry(seen[i], e) {
				dup = true
				break
			}
		}
		if !dup {
			seen = append(seen, e)
		}
	}
	s.entries = trimEntries(seen)
	return s
}

func validRepo(r RepoRef) bool {
	r = normalizeRef(r)
	return r.NativeKey != "" || r.URLSlug != ""
}

func cleanEntry(e Entry) Entry {
	e.Repo = normalizeRef(e.Repo)
	e.WorkstreamID = strings.TrimSpace(e.WorkstreamID)
	e.AgentSessionID = strings.TrimSpace(e.AgentSessionID)
	e.TaskID = strings.TrimSpace(e.TaskID)
	e.Source = strings.ToLower(strings.TrimSpace(e.Source))
	e.SourceBranch = strings.TrimSpace(e.SourceBranch)
	e.URL = strings.TrimSpace(e.URL)
	e.UpdatedAt = strings.TrimSpace(e.UpdatedAt)
	return e
}

func sameEntry(a, b Entry) bool {
	return a.WorkstreamID == b.WorkstreamID &&
		a.AgentSessionID == b.AgentSessionID &&
		a.PRNumber == b.PRNumber &&
		Matches(a.Repo, b.Repo)
}

func (s *Store) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.entries)
}

// Record adds or updates e. It writes ownership.json only when the cache
// changed. It returns true when the entry was new or changed.
func (s *Store) Record(e Entry) bool {
	return s.record(e, false)
}

// RecordOwned writes e even when an entry with the same source and target
// already exists, refreshing its timestamp (used for branch-hit feedback).
func (s *Store) RecordOwned(e Entry) bool {
	return s.record(e, true)
}

func (s *Store) record(e Entry, refresh bool) bool {
	e = cleanEntry(e)
	if e.WorkstreamID == "" || e.PRNumber <= 0 || !validRepo(e.Repo) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC().Format(time.RFC3339)
	idx := -1
	for i := range s.entries {
		if sameEntry(s.entries[i], e) {
			idx = i
			break
		}
	}
	changed := false
	if idx >= 0 {
		old := s.entries[idx]
		merged := mergeEntry(old, e)
		merged.Repo = normalizeRef(merged.Repo)
		if !refresh && sameEntryContent(old, merged) {
			return false
		}
		if merged.UpdatedAt == "" || (refresh && e.UpdatedAt == "") {
			merged.UpdatedAt = now
		}
		s.entries[idx] = merged
		changed = true
	} else {
		if e.UpdatedAt == "" {
			e.UpdatedAt = now
		}
		e.Repo = normalizeRef(e.Repo)
		s.entries = append(s.entries, e)
		changed = true
	}
	s.entries = trimEntries(s.entries)
	if changed {
		if err := s.saveLocked(); err != nil {
			s.log("ownership: save cache: " + err.Error())
		}
	}
	return changed
}

func sourceRank(source string) int {
	switch source {
	case SourceTask:
		return 3
	case SourceReport, SourceReply, SourceArtifact:
		return 2
	case SourceBranch:
		return 1
	default:
		return 0
	}
}

// mergeEntry keeps the stronger source when two sources describe the same
// PR/Agent entry. A lower-priority report or branch hit may fill empty
// fields, but never downgrades a Task record.
func mergeEntry(old, next Entry) Entry {
	merged := next
	if sourceRank(old.Source) > sourceRank(merged.Source) {
		merged.Source = old.Source
	}
	if merged.TaskID == "" {
		merged.TaskID = old.TaskID
	}
	if merged.URL == "" {
		merged.URL = old.URL
	}
	if merged.SourceBranch == "" {
		merged.SourceBranch = old.SourceBranch
	}
	if merged.Repo.Platform == "" {
		merged.Repo.Platform = old.Repo.Platform
	}
	if merged.Repo.NativeKey == "" {
		merged.Repo.NativeKey = old.Repo.NativeKey
	}
	if merged.Repo.URLSlug == "" {
		merged.Repo.URLSlug = old.Repo.URLSlug
	}
	if merged.Repo.Host == "" {
		merged.Repo.Host = old.Repo.Host
	}
	return merged
}

func sameEntryContent(old, next Entry) bool {
	return old.WorkstreamID == next.WorkstreamID &&
		old.AgentSessionID == next.AgentSessionID &&
		old.PRNumber == next.PRNumber &&
		old.Source == next.Source &&
		old.TaskID == next.TaskID &&
		old.SourceBranch == next.SourceBranch &&
		old.URL == next.URL &&
		old.Repo == next.Repo
}

func trimEntries(entries []Entry) []Entry {
	if len(entries) > MaxEntries {
		entries = evictOldest(entries, len(entries)-MaxEntries, "")
	}
	// Enforce per-Workstream cap, evicting the oldest records of that
	// Workstream while keeping all other Workstreams untouched.
	for {
		counts := map[string]int{}
		for _, e := range entries {
			counts[e.WorkstreamID]++
		}
		over := ""
		for ws, n := range counts {
			if n > MaxPerWorkstream {
				over = ws
				break
			}
		}
		if over == "" {
			break
		}
		entries = evictOldest(entries, counts[over]-MaxPerWorkstream, over)
	}
	return entries
}

func evictOldest(entries []Entry, drop int, workstream string) []Entry {
	if drop <= 0 {
		return entries
	}
	type ranked struct {
		i int
		t time.Time
	}
	var candidates []ranked
	for i, e := range entries {
		if workstream != "" && e.WorkstreamID != workstream {
			continue
		}
		t, _ := time.Parse(time.RFC3339, e.UpdatedAt)
		candidates = append(candidates, ranked{i: i, t: t})
	}
	slices.SortStableFunc(candidates, func(a, b ranked) int {
		if a.t.Equal(b.t) {
			return a.i - b.i
		}
		if a.t.Before(b.t) {
			return -1
		}
		return 1
	})
	dropAt := map[int]bool{}
	for i := 0; i < drop && i < len(candidates); i++ {
		dropAt[candidates[i].i] = true
	}
	out := make([]Entry, 0, len(entries)-len(dropAt))
	for i, e := range entries {
		if !dropAt[i] {
			out = append(out, e)
		}
	}
	return out
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(diskFile{Version: 1, PRs: s.entries}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ownership-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return rename(tmpName, s.path)
}
