package workstream

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	pkgworkstream "github.com/kkkk2323/droi/apps/native/pkg/workstream"
)

const (
	ledgersDirName      = "ledgers"
	legacyLedgerDirName = "ledger"
	legacyProgressPath  = "ledger/progress.json"
	maxLedgerBytes      = 256 << 10
)

var ledgerIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func ledgerIDFromPath(rel string) string {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "/")
	if rel == legacyProgressPath {
		return "progress"
	}
	parts := strings.Split(rel, "/")
	if len(parts) != 2 || parts[0] != ledgersDirName || !strings.HasSuffix(parts[1], ".json") {
		return ""
	}
	id := strings.TrimSuffix(parts[1], ".json")
	if !ledgerIDRe.MatchString(id) {
		return ""
	}
	return id
}

func cleanSharedDocPath(stated string) (string, bool) {
	stated = strings.TrimSpace(stated)
	if stated == "" || strings.HasPrefix(stated, "//") || strings.Contains(stated, "\\") {
		return "", false
	}
	if i := strings.Index(stated, ":"); i > 0 {
		// Reject URI schemes such as https: or file:.
		scheme := stated[:i]
		isScheme := true
		for j, r := range scheme {
			if j == 0 && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
				isScheme = false
				break
			}
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '+' || r == '-' || r == '.') {
				isScheme = false
				break
			}
		}
		if isScheme {
			return "", false
		}
	}
	p := strings.TrimPrefix(stated, "./")
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return p, true
}

func parseLedgerTaskIDs(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range arr {
		id, ok := item.(string)
		if !ok || id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func parseLedgerJSON(rel string, data []byte, modMs int64) (gateway.WorkstreamLedger, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return gateway.WorkstreamLedger{}, errors.New("invalid JSON")
	}
	if raw == nil {
		return gateway.WorkstreamLedger{}, errors.New("ledger must be a JSON object")
	}
	id := ledgerIDFromPath(rel)
	out := gateway.WorkstreamLedger{
		ID:           id,
		Path:         rel,
		ModifiedAtMs: modMs,
		Documents:    []gateway.WorkstreamLedgerDocument{},
		Efforts:      []gateway.WorkstreamLedgerEffort{},
		History:      []gateway.WorkstreamLedgerHistory{},
	}
	if s, ok := raw["title"].(string); ok {
		out.Title = strings.TrimSpace(s)
	}
	if s, ok := raw["about"].(string); ok {
		out.About = strings.TrimSpace(s)
	}
	if b, ok := raw["promised"].(bool); ok && b {
		out.Promised = true
	} else if rel == legacyProgressPath {
		out.Promised = true
	}
	if s, ok := raw["state"].(string); ok {
		switch s {
		case "done", "dropped":
			out.State = s
		}
	}
	if v, ok := pkgworkstream.ParseProgressEstimate(raw["progressEstimate"]); ok {
		out.ProgressEstimate = &v
	}
	out.TaskIDs = parseLedgerTaskIDs(raw["taskIds"])

	if docs, ok := raw["documents"].([]any); ok {
		seen := map[string]bool{}
		for _, item := range docs {
			m, ok := item.(map[string]any)
			if !ok {
				out.SkippedDocuments++
				continue
			}
			rawPath, _ := m["path"].(string)
			clean, valid := cleanSharedDocPath(rawPath)
			if !valid {
				out.SkippedDocuments++
				continue
			}
			if seen[clean] {
				continue
			}
			seen[clean] = true
			label, _ := m["label"].(string)
			out.Documents = append(out.Documents, gateway.WorkstreamLedgerDocument{
				Path:  clean,
				Label: strings.TrimSpace(label),
			})
		}
	}

	if cur, ok := raw["current"].(map[string]any); ok {
		if s, ok := cur["status"].(string); ok {
			out.Status = s
		}
		if s, ok := cur["summary"].(string); ok {
			out.Summary = s
		}
		if s, ok := cur["remainingWork"].(string); ok {
			out.RemainingWork = s
		}
		if efforts, ok := cur["efforts"].([]any); ok {
			seen := map[string]bool{}
			for _, item := range efforts {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				eid, okID := m["id"].(string)
				title, okTitle := m["title"].(string)
				if !okID || !okTitle || eid == "" || seen[eid] {
					continue
				}
				seen[eid] = true
				desc, _ := m["description"].(string)
				eff := gateway.WorkstreamLedgerEffort{
					ID:          eid,
					Title:       title,
					Description: desc,
					TaskIDs:     parseLedgerTaskIDs(m["taskIds"]),
					Agents:      []gateway.WorkstreamLedgerAgent{},
				}
				if ags, ok := m["agents"].([]any); ok {
					seenAg := map[string]bool{}
					for _, ai := range ags {
						am, ok := ai.(map[string]any)
						if !ok {
							continue
						}
						sid, okSID := am["sessionId"].(string)
						if !okSID || sid == "" || seenAg[sid] {
							continue
						}
						seenAg[sid] = true
						asgn, _ := am["assignment"].(string)
						eff.Agents = append(eff.Agents, gateway.WorkstreamLedgerAgent{
							SessionID:  sid,
							Assignment: asgn,
						})
					}
				}
				out.Efforts = append(out.Efforts, eff)
			}
		}
	}

	if hist, ok := raw["history"].([]any); ok {
		seen := map[string]bool{}
		for _, item := range hist {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			hid, okID := m["id"].(string)
			title, okTitle := m["title"].(string)
			if !okID || !okTitle || hid == "" || seen[hid] {
				continue
			}
			seen[hid] = true
			desc, _ := m["description"].(string)
			entry := gateway.WorkstreamLedgerHistory{
				ID:          hid,
				Title:       title,
				Description: desc,
				TaskIDs:     parseLedgerTaskIDs(m["taskIds"]),
			}
			if recAt, ok := m["recordedAt"].(string); ok && recAt != "" {
				if _, err := time.Parse(time.RFC3339, recAt); err == nil {
					entry.RecordedAt = recAt
				} else if _, err := time.Parse(time.RFC3339Nano, recAt); err == nil {
					entry.RecordedAt = recAt
				}
			}
			if k, ok := m["kind"].(string); ok && k == "decision" {
				entry.Kind = "decision"
			}
			out.History = append(out.History, entry)
		}
	}
	return out, nil
}

// ListLedgers implements gateway.WorkstreamLedgerStore.
func (c *Coordinator) ListLedgers(_ context.Context, wsID string) (gateway.WorkstreamLedgers, error) {
	c.mu.Lock()
	w := c.all[wsID]
	c.mu.Unlock()
	if w == nil {
		return gateway.WorkstreamLedgers{}, refuse("There is no workstream %s.", wsID)
	}
	out := gateway.WorkstreamLedgers{
		Ledgers:    []gateway.WorkstreamLedger{},
		Unreadable: []gateway.WorkstreamLedgerUnreadable{},
	}
	var candidates []string
	root := c.SharedFolder(wsID)

	if entries, err := os.ReadDir(filepath.Join(root, ledgersDirName)); err == nil {
		for _, e := range entries {
			if e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			rel := ledgersDirName + "/" + e.Name()
			if ledgerIDFromPath(rel) != "" {
				candidates = append(candidates, rel)
			}
		}
	}
	if _, err := os.Lstat(filepath.Join(root, legacyLedgerDirName, "progress.json")); err == nil {
		candidates = append(candidates, legacyProgressPath)
	}

	for _, rel := range candidates {
		clean, raw, info, err := c.readSharedRegular(wsID, rel, maxLedgerBytes)
		if err != nil {
			out.Unreadable = append(out.Unreadable, gateway.WorkstreamLedgerUnreadable{
				Path:   rel,
				Reason: err.Error(),
			})
			continue
		}
		parsed, err := parseLedgerJSON(clean, raw, info.ModTime().UnixMilli())
		if err != nil {
			out.Unreadable = append(out.Unreadable, gateway.WorkstreamLedgerUnreadable{
				Path:   clean,
				Reason: err.Error(),
			})
			continue
		}
		out.Ledgers = append(out.Ledgers, parsed)
	}

	// Open ledgers first, then done, then dropped; newest modified first within each group.
	stateRank := func(st string) int {
		switch st {
		case "":
			return 0
		case "done":
			return 1
		case "dropped":
			return 2
		}
		return 0
	}
	slices.SortStableFunc(out.Ledgers, func(a, b gateway.WorkstreamLedger) int {
		return cmp.Or(
			cmp.Compare(stateRank(a.State), stateRank(b.State)),
			cmp.Compare(b.ModifiedAtMs, a.ModifiedAtMs),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return out, nil
}
