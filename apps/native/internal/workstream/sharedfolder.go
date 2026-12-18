package workstream

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

const (
	maxSharedFileBytes   = 15 << 20
	maxSharedListEntries = 25000
)

func (c *Coordinator) sharedRootFor(wsID string) (string, error) {
	c.mu.Lock()
	w := c.all[wsID]
	c.mu.Unlock()
	if w == nil {
		return "", refuse("There is no workstream %s.", wsID)
	}
	shared := c.SharedFolder(w.ID)
	if err := os.MkdirAll(shared, 0o777); err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(shared)
	if err != nil {
		return "", err
	}
	return realRoot, nil
}

func (c *Coordinator) sharedMutex(wsID string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sharedMu == nil {
		c.sharedMu = map[string]*sync.Mutex{}
	}
	m := c.sharedMu[wsID]
	if m == nil {
		m = &sync.Mutex{}
		c.sharedMu[wsID] = m
	}
	return m
}

// parseSharedPath validates a relative Shared Folder path, rejecting NULs,
// absolute paths, drive prefixes, traversal, dot-segments, and whitespace-padded segments.
func parseSharedPath(rel string) (string, []string, error) {
	if rel == "" {
		return "", nil, refuse("Path is empty.")
	}
	if strings.ContainsRune(rel, 0) {
		return "", nil, refuse("Path contains NUL byte.")
	}
	if strings.TrimSpace(rel) != rel {
		return "", nil, refuse("Path cannot have leading or trailing whitespace.")
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || strings.Contains(rel, `\`) {
		return "", nil, refuse("Path must be a relative slash-separated path.")
	}
	if len(rel) >= 2 && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) && rel[1] == ':' {
		return "", nil, refuse("Path cannot contain a drive prefix.")
	}
	rawSegs := strings.Split(rel, "/")
	segs := make([]string, 0, len(rawSegs))
	for _, s := range rawSegs {
		if s == "" || s == "." || s == ".." || strings.TrimSpace(s) != s || strings.Trim(s, ". ") == "" {
			return "", nil, refuse("Invalid path segment %q.", s)
		}
		segs = append(segs, s)
	}
	return strings.Join(segs, "/"), segs, nil
}

func insideRoot(realRoot, target string) bool {
	if target == realRoot {
		return true
	}
	return strings.HasPrefix(target, realRoot+string(filepath.Separator))
}

func resolveExistingInside(realRoot string, segs []string) (string, fs.FileInfo, error) {
	cur := realRoot
	var info fs.FileInfo
	for _, seg := range segs {
		next := filepath.Join(cur, seg)
		fi, err := os.Lstat(next)
		if err != nil {
			return "", nil, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", nil, refuse("Symlinks are not allowed in the shared folder.")
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", nil, err
		}
		if !insideRoot(realRoot, resolved) {
			return "", nil, refuse("Path escapes the shared folder.")
		}
		cur = resolved
		info = fi
	}
	return cur, info, nil
}

func resolveWritableParent(realRoot string, parentSegs []string) (string, error) {
	cur := realRoot
	for _, seg := range parentSegs {
		next := filepath.Join(cur, seg)
		fi, err := os.Lstat(next)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Mkdir(next, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			fi, err = os.Lstat(next)
			if err != nil {
				return "", err
			}
		case err != nil:
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", refuse("Symlinks are not allowed in the shared folder.")
		}
		if !fi.IsDir() {
			return "", refuse("Parent %q is not a directory.", seg)
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", err
		}
		if !insideRoot(realRoot, resolved) {
			return "", refuse("Path escapes the shared folder.")
		}
		cur = resolved
	}
	return cur, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ListSharedFiles implements gateway.WorkstreamSharedFolder.
func (c *Coordinator) ListSharedFiles(_ context.Context, wsID, prefix string) ([]gateway.SharedFileEntry, error) {
	realRoot, err := c.sharedRootFor(wsID)
	if err != nil {
		return nil, err
	}
	startDir := realRoot
	relBase := ""
	includeHidden := false
	if prefix != "" {
		clean, segs, err := parseSharedPath(strings.TrimSuffix(prefix, "/"))
		if err != nil {
			return nil, err
		}
		relBase = clean
		includeHidden = strings.HasPrefix(segs[0], ".")
		resolved, info, err := resolveExistingInside(realRoot, segs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return []gateway.SharedFileEntry{}, nil
			}
			return nil, err
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return nil, refuse("%s is not a regular file.", clean)
			}
			if err := checkSingleLink(info); err != nil {
				return nil, err
			}
			return []gateway.SharedFileEntry{{
				Path:         clean,
				IsDir:        false,
				Size:         info.Size(),
				ModifiedAtMs: info.ModTime().UnixMilli(),
			}}, nil
		}
		startDir = resolved
	}
	var out []gateway.SharedFileEntry
	err = filepath.WalkDir(startDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == startDir {
			return nil
		}
		name := d.Name()
		if !includeHidden && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(realRoot, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if relBase != "" && rel != relBase && !strings.HasPrefix(rel, relBase+"/") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if d.IsDir() {
			out = append(out, gateway.SharedFileEntry{
				Path:         rel,
				IsDir:        true,
				ModifiedAtMs: info.ModTime().UnixMilli(),
			})
		} else if info.Mode().IsRegular() && checkSingleLink(info) == nil {
			out = append(out, gateway.SharedFileEntry{
				Path:         rel,
				IsDir:        false,
				Size:         info.Size(),
				ModifiedAtMs: info.ModTime().UnixMilli(),
			})
		}
		if len(out) >= maxSharedListEntries {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b gateway.SharedFileEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

// readSharedRegular reads the file relPath names in wsID's Shared Folder: a
// regular file inside it, reached through no link, of at most limit bytes.
// clean is the path as the Shared Folder names it.
func (c *Coordinator) readSharedRegular(wsID, relPath string, limit int64) (clean string, raw []byte, info fs.FileInfo, err error) {
	realRoot, err := c.sharedRootFor(wsID)
	if err != nil {
		return "", nil, nil, err
	}
	clean, segs, err := parseSharedPath(relPath)
	if err != nil {
		return "", nil, nil, err
	}
	target, info, err := resolveExistingInside(realRoot, segs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, nil, refuse("%s does not exist.", clean)
		}
		return "", nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, nil, refuse("%s is not a regular file.", clean)
	}
	if err := checkSingleLink(info); err != nil {
		return "", nil, nil, err
	}
	if info.Size() > limit {
		return "", nil, nil, refuse("%s exceeds %d bytes.", clean, limit)
	}
	raw, err = os.ReadFile(target)
	if err != nil {
		return "", nil, nil, err
	}
	if int64(len(raw)) > limit {
		return "", nil, nil, refuse("%s exceeds %d bytes.", clean, limit)
	}
	return clean, raw, info, nil
}

// ReadSharedFile implements gateway.WorkstreamSharedFolder.
func (c *Coordinator) ReadSharedFile(_ context.Context, wsID, relPath string) (gateway.SharedFileContent, error) {
	clean, raw, info, err := c.readSharedRegular(wsID, relPath, maxSharedFileBytes)
	if err != nil {
		return gateway.SharedFileContent{}, err
	}
	encoding := "utf8"
	content := string(raw)
	if !utf8.Valid(raw) || strings.ContainsRune(content, 0) {
		encoding = "base64"
		content = base64.StdEncoding.EncodeToString(raw)
	}
	return gateway.SharedFileContent{
		Path:         clean,
		Content:      content,
		Encoding:     encoding,
		Size:         int64(len(raw)),
		Fingerprint:  sha256Hex(raw),
		ModifiedAtMs: info.ModTime().UnixMilli(),
	}, nil
}

// WriteSharedFile implements gateway.WorkstreamSharedFolder.
func (c *Coordinator) WriteSharedFile(_ context.Context, req gateway.WriteSharedFileRequest) (gateway.SharedFileMeta, error) {
	realRoot, err := c.sharedRootFor(req.ID)
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	clean, segs, err := parseSharedPath(req.Path)
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	raw, err := decodeSharedPayload(req.Content, req.Encoding)
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	if len(raw) > maxSharedFileBytes {
		return gateway.SharedFileMeta{}, refuse("File content exceeds %d bytes.", maxSharedFileBytes)
	}
	m := c.sharedMutex(req.ID)
	m.Lock()
	defer m.Unlock()

	parentDir, err := resolveWritableParent(realRoot, segs[:len(segs)-1])
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	target := filepath.Join(parentDir, segs[len(segs)-1])
	fi, statErr := os.Lstat(target)
	switch {
	case statErr == nil:
		if fi.Mode()&os.ModeSymlink != 0 {
			return gateway.SharedFileMeta{}, refuse("Symlinks are not allowed in the shared folder.")
		}
		if !fi.Mode().IsRegular() {
			return gateway.SharedFileMeta{}, refuse("%s is not a regular file.", clean)
		}
		if err := checkSingleLink(fi); err != nil {
			return gateway.SharedFileMeta{}, err
		}
		if req.CreateOnly {
			return gateway.SharedFileMeta{}, &gateway.ConflictError{Code: "exists", Reason: fmt.Sprintf("%s already exists.", clean)}
		}
		if req.BaseFingerprint != "" {
			cur, err := os.ReadFile(target)
			if err != nil {
				return gateway.SharedFileMeta{}, err
			}
			if sha256Hex(cur) != req.BaseFingerprint {
				return gateway.SharedFileMeta{}, &gateway.ConflictError{Code: "changed", Reason: fmt.Sprintf("%s changed since it was last read.", clean)}
			}
		}
	case errors.Is(statErr, os.ErrNotExist):
		if req.BaseFingerprint != "" {
			return gateway.SharedFileMeta{}, &gateway.ConflictError{Code: "changed", Reason: fmt.Sprintf("%s does not exist to match baseFingerprint.", clean)}
		}
	default:
		return gateway.SharedFileMeta{}, statErr
	}

	if err := writeAtomicFile(parentDir, segs[len(segs)-1], raw); err != nil {
		return gateway.SharedFileMeta{}, err
	}
	after, err := os.Stat(target)
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	c.changed()
	return gateway.SharedFileMeta{
		Path:         clean,
		ByteLength:   int64(len(raw)),
		Fingerprint:  sha256Hex(raw),
		ModifiedAtMs: after.ModTime().UnixMilli(),
	}, nil
}

// DeleteSharedEntry implements gateway.WorkstreamSharedFolder.
func (c *Coordinator) DeleteSharedEntry(_ context.Context, wsID, relPath string) error {
	realRoot, err := c.sharedRootFor(wsID)
	if err != nil {
		return err
	}
	clean, segs, err := parseSharedPath(relPath)
	if err != nil {
		return err
	}
	m := c.sharedMutex(wsID)
	m.Lock()
	defer m.Unlock()

	target, info, err := resolveExistingInside(realRoot, segs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return refuse("%s does not exist.", clean)
		}
		return err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return refuse("%s is not a regular file.", clean)
		}
		if err := checkSingleLink(info); err != nil {
			return err
		}
	} else {
		entries, err := os.ReadDir(target)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return refuse("Directory %s is not empty.", clean)
		}
	}
	if err := os.Remove(target); err != nil {
		return err
	}
	c.changed()
	return nil
}

func decodeSharedPayload(content, encoding string) ([]byte, error) {
	switch encoding {
	case "", "utf8":
		if int64(len(content)) > maxSharedFileBytes {
			return nil, refuse("File content exceeds %d bytes.", maxSharedFileBytes)
		}
		return []byte(content), nil
	case "base64":
		if int64(base64.StdEncoding.DecodedLen(len(content))) > maxSharedFileBytes+3 {
			return nil, refuse("File content exceeds %d bytes.", maxSharedFileBytes)
		}
		raw, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return nil, refuse("Invalid base64 content: %v", err)
		}
		return raw, nil
	default:
		return nil, refuse("Unsupported encoding %q.", encoding)
	}
}

func writeAtomicFile(dir, name string, raw []byte) error {
	tmp, err := os.CreateTemp(dir, name+".tmp.*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
