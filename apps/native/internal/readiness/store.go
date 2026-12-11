package readiness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"
)

const (
	localReportDir  = ".factory"
	localReportFile = "readiness-report.json"
	maxHistory      = 30
)

// FindRepoRoot walks up from dir until it finds a .git entry, returning dir
// itself if none is found.
func FindRepoRoot(dir string) string {
	dir = filepath.Clean(dir)
	if dir == "" || dir == "." {
		return ""
	}
	cur := dir
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return dir
		}
		cur = parent
	}
}

// LocalReportPath returns <repoRoot>/.factory/readiness-report.json.
func LocalReportPath(repoRoot string) string {
	if repoRoot == "" {
		return ""
	}
	return filepath.Join(repoRoot, localReportDir, localReportFile)
}

// LoadLocal reads .factory/readiness-report.json from workspace (or its git
// root). Missing files return (nil, nil).
func LoadLocal(workspace string) (*Report, string, error) {
	if strings.TrimSpace(workspace) == "" {
		return nil, "", nil
	}
	root := FindRepoRoot(workspace)
	if root == "" {
		return nil, "", nil
	}
	p := LocalReportPath(root)
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			// Fall back to checking workspace directly if root differed.
			if root != filepath.Clean(workspace) {
				p2 := LocalReportPath(filepath.Clean(workspace))
				b, err = os.ReadFile(p2)
				if err != nil {
					if os.IsNotExist(err) {
						return nil, root, nil
					}
					return nil, root, err
				}
				p = p2
			} else {
				return nil, root, nil
			}
		} else {
			return nil, root, err
		}
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, root, err
	}
	if r.CreatedAt == 0 {
		if fi, err := os.Stat(p); err == nil {
			r.CreatedAt = fi.ModTime().UnixMilli()
		}
	}
	r.Source = "local"
	return &r, root, nil
}

// IsReadinessStoreTool reports whether toolName is Droid's readiness store tool.
func IsReadinessStoreTool(toolName string) bool {
	switch toolName {
	case "analytics.readiness_store", "tools.analytics.readiness_store", "store_agent_readiness_report", "readiness_store":
		return true
	}
	return strings.HasSuffix(toolName, ".readiness_store")
}

// ExtractFromMessages scans a Session's messages for the newest readiness_store
// tool invocation and converts its input into a Report. This lets Droi display
// reports immediately even when Droid uploaded the report remotely instead of
// writing .factory/readiness-report.json.
func ExtractFromMessages(messages []protocol.FactoryDroidMessage, sessionID string) (*Report, bool) {
	var found *Report
	for _, msg := range messages {
		if msg.Role != protocol.MessageRoleAssistant {
			continue
		}
		for _, block := range msg.Content {
			if block.Type != protocol.ContentBlockTypeToolUse {
				continue
			}
			if !bytes.Contains(block.Raw, []byte("readiness_store")) &&
				!bytes.Contains(block.Raw, []byte("store_agent_readiness_report")) {
				continue
			}
			var use protocol.ToolUse
			if json.Unmarshal(block.Raw, &use) != nil || !IsReadinessStoreTool(use.Name) {
				continue
			}
			var raw struct {
				Input json.RawMessage `json:"input"`
			}
			if json.Unmarshal(block.Raw, &raw) != nil || len(raw.Input) == 0 {
				continue
			}
			var r Report
			if json.Unmarshal(raw.Input, &r) != nil || len(r.Report) == 0 {
				continue
			}
			r.SourceSessionID = sessionID
			if r.CreatedAt == 0 {
				if msg.CreatedAt > 0 {
					r.CreatedAt = int64(msg.CreatedAt)
				} else {
					r.CreatedAt = time.Now().UnixMilli()
				}
			}
			if r.ModelUsed == nil && msg.ModelID != "" {
				r.ModelUsed = &ModelUsed{
					ID:              msg.ModelID,
					ReasoningEffort: string(msg.ReasoningEffort),
				}
			}
			r.Source = "cache"
			found = &r
		}
	}
	if found == nil {
		return nil, false
	}
	return found, true
}

// CacheEntry stores the latest cached report and score history for one repo.
type CacheEntry struct {
	Report  *Report        `json:"report,omitempty"`
	History []HistoryPoint `json:"history,omitempty"`
}

// Cache persists captured readiness reports and score history per workspace.
type Cache struct {
	mu      sync.Mutex
	path    string
	entries map[string]*CacheEntry
}

// OpenCache loads the cache at path, or starts an in-memory cache if path is "".
func OpenCache(path string) *Cache {
	c := &Cache{
		path:    path,
		entries: map[string]*CacheEntry{},
	}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var m map[string]*CacheEntry
			if json.Unmarshal(b, &m) == nil && m != nil {
				c.entries = m
			}
		}
	}
	return c
}

func cacheKey(workspace string) string {
	return filepath.Clean(strings.TrimSpace(workspace))
}

// Record stores report for workspace if it is newer than or differs from what
// is cached, appending a HistoryPoint and saving to disk. Returns true if the
// cache changed.
func (c *Cache) Record(workspace string, report *Report) bool {
	if c == nil || report == nil || strings.TrimSpace(workspace) == "" {
		return false
	}
	key := cacheKey(workspace)
	sc := Score(report)

	c.mu.Lock()
	entry := c.entries[key]
	if entry == nil {
		entry = &CacheEntry{}
		c.entries[key] = entry
	}
	if entry.Report != nil && report.CreatedAt > 0 && entry.Report.CreatedAt > 0 &&
		report.CreatedAt <= entry.Report.CreatedAt &&
		entry.Report.ReportID == report.ReportID &&
		entry.Report.CommitHash == report.CommitHash &&
		len(entry.Report.Report) == len(report.Report) {
		c.mu.Unlock()
		return false
	}
	clone := *report
	entry.Report = &clone
	pt := HistoryPoint{
		CreatedAt:      report.CreatedAt,
		Level:          sc.Level,
		OverallPercent: sc.OverallPercent,
		CommitHash:     report.CommitHash,
	}
	if pt.CreatedAt == 0 {
		pt.CreatedAt = time.Now().UnixMilli()
	}
	if n := len(entry.History); n == 0 ||
		entry.History[n-1].CreatedAt != pt.CreatedAt ||
		entry.History[n-1].Level != pt.Level ||
		entry.History[n-1].CommitHash != pt.CommitHash {
		entry.History = append(entry.History, pt)
		if len(entry.History) > maxHistory {
			entry.History = slices.Clone(entry.History[len(entry.History)-maxHistory:])
		}
	}
	var payload []byte
	var err error
	if c.path != "" {
		payload, err = json.MarshalIndent(c.entries, "", "  ")
	}
	c.mu.Unlock()

	if c.path != "" && err == nil {
		_ = os.MkdirAll(filepath.Dir(c.path), 0o700)
		tmp := c.path + ".tmp"
		if os.WriteFile(tmp, payload, 0o600) == nil {
			_ = os.Rename(tmp, c.path)
		}
	}
	return true
}

// Get returns a copy of the cached report and history for workspace.
func (c *Cache) Get(workspace string) (*Report, []HistoryPoint) {
	if c == nil || strings.TrimSpace(workspace) == "" {
		return nil, nil
	}
	key := cacheKey(workspace)
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return nil, nil
	}
	var r *Report
	if e.Report != nil {
		cp := *e.Report
		r = &cp
	}
	return r, slices.Clone(e.History)
}

// LoadForWorkspace reads both .factory/readiness-report.json (when readDisk is
// true) and the local Cache, returning whichever is newer alongside score
// history.
func (c *Cache) LoadForWorkspace(workspace, label string, readDisk bool) RepoSnapshot {
	snap := RepoSnapshot{
		Workspace: workspace,
		Label:     label,
		RepoRoot:  workspace,
	}
	var local *Report
	if readDisk {
		r, root, err := LoadLocal(workspace)
		if root != "" {
			snap.RepoRoot = root
		}
		if err == nil && r != nil {
			local = r
		}
	}

	cached, hist := c.Get(snap.RepoRoot)
	if cached == nil && snap.RepoRoot != workspace {
		cached, hist = c.Get(workspace)
	}

	chosen := cached
	if local != nil && (chosen == nil || local.CreatedAt >= chosen.CreatedAt) {
		chosen = local
		if c != nil {
			c.Record(snap.RepoRoot, local)
			_, hist = c.Get(snap.RepoRoot)
		}
	}

	if chosen != nil {
		snap.Report = chosen
		snap.Score = Score(chosen)
		snap.HasReport = true
		snap.History = hist
	}
	return snap
}
