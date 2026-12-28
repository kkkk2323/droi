package gitprovider

import (
	"os"
	"path/filepath"
	"strings"
)

// Git configuration readers used by the Host's poller (and the window's PR
// planner through them). They read .git files without running git.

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
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if val != "" {
			urls = append(urls, val)
		}
	}
	return urls
}

// GitRemotes returns the repository's configured remote URLs.
func GitRemotes(dir string) []string {
	var out []string
	for _, p := range findGitConfigPaths(dir) {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out = append(out, parseGitConfigRemotes(string(b))...)
	}
	return out
}

// GitDirOf returns the .git directory of dir, following a worktree's gitdir
// pointer, or "" when dir is not in a Git working tree.
func GitDirOf(dir string) string {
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

// GitCommonDir follows a worktree's commondir file.
func GitCommonDir(gitDir string) string {
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		common := strings.TrimSpace(string(b))
		if common != "" {
			if !filepath.IsAbs(common) {
				common = filepath.Join(gitDir, common)
			}
			return common
		}
	}
	return gitDir
}

// WorktreeHeadBranch reads the checked-out branch from .git/HEAD without
// running git; "" for a detached HEAD.
func WorktreeHeadBranch(dir string) string {
	gitDir := GitDirOf(dir)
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
	name, ok := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/")
	if !ok {
		return ""
	}
	return strings.TrimSpace(name)
}

// GitDefaultBranch reads origin's default branch from
// refs/remotes/origin/HEAD.
func GitDefaultBranch(dir string) string {
	gitDir := GitDirOf(dir)
	if gitDir == "" {
		return ""
	}
	for _, gd := range []string{gitDir, GitCommonDir(gitDir)} {
		p := filepath.Join(gd, "refs", "remotes", "origin", "HEAD")
		if target, err := os.Readlink(p); err == nil {
			target = strings.TrimSpace(target)
			if name, ok := strings.CutPrefix(target, "refs/remotes/origin/"); ok {
				return name
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		line := strings.TrimSpace(string(b))
		line = strings.TrimSpace(strings.TrimPrefix(line, "ref:"))
		if name, ok := strings.CutPrefix(line, "refs/remotes/origin/"); ok {
			return name
		}
	}
	return ""
}

// IsLikelyDefaultBranch reports main, master, or origin's default branch.
func IsLikelyDefaultBranch(dir, branch string) bool {
	if branch == "" || branch == "main" || branch == "master" {
		return true
	}
	return branch == GitDefaultBranch(dir)
}

// RemoteRepoSlug returns host/path for a remote URL, lowercased.
func RemoteRepoSlug(remote string) string {
	ref, ok := ParseRemote(remote)
	if !ok {
		return ""
	}
	return ref.RepoSlug()
}
