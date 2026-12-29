package ownership

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// GitRemoteRefs reads git remote URLs from dir (including linked worktrees)
// and normalizes them into RepoRefs. It never runs git and never reads a
// transcript.
func GitRemoteRefs(dir string) []RepoRef {
	paths := findGitConfigPaths(dir)
	if len(paths) == 0 {
		return nil
	}
	var out []RepoRef
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, raw := range parseGitConfigRemotes(string(b)) {
			ref, ok := RepoFromRemote(raw)
			if !ok {
				continue
			}
			dup := false
			for _, existing := range out {
				if existing.URLSlug == ref.URLSlug {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, ref)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].URLSlug < out[j].URLSlug })
	return out
}

// WorktreeBranch reads the checked-out branch of dir's worktree from
// .git/HEAD without running git. It returns "" for a detached HEAD or a
// non-git directory.
func WorktreeBranch(dir string) string {
	gitDir := gitDirOf(dir)
	if gitDir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(b))
	ref, ok := strings.CutPrefix(line, "ref:")
	if !ok {
		return ""
	}
	ref = strings.TrimSpace(ref)
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok {
		return ""
	}
	return strings.TrimSpace(name)
}

func findGitConfigPaths(dir string) []string {
	if dir == "" {
		return nil
	}
	cur := filepath.Clean(dir)
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Stat(dotGit)
		if err == nil {
			if info.IsDir() {
				return []string{filepath.Join(dotGit, "config")}
			}
			b, rerr := os.ReadFile(dotGit)
			if rerr != nil {
				return nil
			}
			var gitdir string
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if len(line) >= len("gitdir:") && strings.EqualFold(line[:len("gitdir:")], "gitdir:") {
					gitdir = strings.TrimSpace(line[len("gitdir:"):])
					break
				}
			}
			if gitdir == "" {
				return nil
			}
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(cur, gitdir)
			}
			var paths []string
			if cb, cerr := os.ReadFile(filepath.Join(gitdir, "commondir")); cerr == nil {
				common := strings.TrimSpace(string(cb))
				if common != "" {
					if !filepath.IsAbs(common) {
						common = filepath.Join(gitdir, common)
					}
					paths = append(paths, filepath.Join(common, "config"))
				}
			}
			paths = append(paths, filepath.Join(gitdir, "config"))
			return paths
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func gitDirOf(dir string) string {
	if dir == "" {
		return ""
	}
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	b, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= len("gitdir:") && strings.EqualFold(line[:len("gitdir:")], "gitdir:") {
			gitdir := strings.TrimSpace(line[len("gitdir:"):])
			if gitdir == "" {
				return ""
			}
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(dir, gitdir)
			}
			return gitdir
		}
	}
	return ""
}

func stripGitConfigComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#', ';':
			if !inQuote {
				return line[:i]
			}
		}
	}
	return line
}

func parseGitConfigRemotes(data string) []string {
	var urls []string
	inRemote := false
	for _, rawLine := range strings.Split(data, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			inner := strings.TrimSpace(line[1 : len(line)-1])
			inRemote = len(inner) > len("remote") &&
				strings.EqualFold(inner[:len("remote")], "remote") &&
				(inner[len("remote")] == ' ' || inner[len("remote")] == '\t' || inner[len("remote")] == '"')
			continue
		}
		if !inRemote {
			continue
		}
		line = strings.TrimSpace(stripGitConfigComment(line))
		key, val, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), "'\"")
		if val == "" {
			continue
		}
		urls = append(urls, val)
	}
	return urls
}
