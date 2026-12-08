package workstream

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// gitTimeout bounds one git command.
const gitTimeout = 15 * time.Second

// gitError is a git command's failure: its message, wrapping its exit.
type gitError struct {
	msg string
	err error
}

func (e *gitError) Error() string { return e.msg }
func (e *gitError) Unwrap() error { return e.err }

// git runs git in dir, without a shell, and answers its trimmed output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", &gitError{msg: strings.TrimSpace(string(exit.Stderr)), err: err}
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// isGitRepo reports that dir is in the work tree of a git repository with a
// commit: one without has nothing to cut an agent's branch from.
func isGitRepo(ctx context.Context, dir string) bool {
	out, err := git(ctx, dir, "rev-parse", "--is-inside-work-tree")
	if err != nil || out != "true" {
		return false
	}
	_, err = git(ctx, dir, "rev-parse", "--verify", "-q", "HEAD")
	return err == nil
}

// currentBranch is dir's branch, or its commit when it has none checked out.
func currentBranch(ctx context.Context, dir string) string {
	out, err := git(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err == nil && out != "HEAD" {
		return out
	}
	out, _ = git(ctx, dir, "rev-parse", "HEAD")
	return out
}

// repositoryOf is the top folder of dir's repository, and dir's folder in
// it, "" when dir is the top.
func repositoryOf(ctx context.Context, dir string) (repository, subfolder string) {
	prefix, err := git(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil || prefix == "" {
		return dir, ""
	}
	subfolder = filepath.FromSlash(strings.TrimSuffix(prefix, "/"))
	// Cut from dir as the user gave it, which git may name otherwise (through
	// a symbolic link, say).
	if clean := filepath.Clean(dir); strings.HasSuffix(clean, string(filepath.Separator)+subfolder) {
		return strings.TrimSuffix(clean, string(filepath.Separator)+subfolder), subfolder
	}
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return dir, ""
	}
	return filepath.FromSlash(top), subfolder
}

// hasRef reports that dir's repository has the full git ref name.
func hasRef(ctx context.Context, dir, ref string) bool {
	_, err := git(ctx, dir, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// hasBranch reports that dir's repository has the local branch name.
func hasBranch(ctx context.Context, dir, name string) bool {
	return hasRef(ctx, dir, "refs/heads/"+name)
}

// baseRefs returns local refs to compare against base (base itself, plus
// origin/<base> if present locally).
func baseRefs(ctx context.Context, dir, base string) []string {
	refs := []string{base}
	if !strings.HasPrefix(base, "origin/") && hasRef(ctx, dir, "refs/remotes/origin/"+base) {
		refs = append(refs, "origin/"+base)
	}
	return refs
}

// unmergedWork says what a worktree holds that its base does not: changes
// not committed, or commits not in base; "" for nothing, which includes a
// branch merged, rebased, or squash-merged into base or origin/<base>.
func unmergedWork(ctx context.Context, worktree, base string) (string, error) {
	status, err := git(ctx, worktree, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "it has uncommitted changes", nil
	}
	if base == "" {
		return "its base branch is not known", nil
	}
	var lastErr error
	checkedAny := false
	for _, ref := range baseRefs(ctx, worktree, base) {
		_, err = git(ctx, worktree, "merge-base", "--is-ancestor", "HEAD", ref)
		var exit *exec.ExitError
		switch {
		case err == nil:
			return "", nil
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			checkedAny = true
			if isCherryOrSquashMerged(ctx, worktree, ref) {
				return "", nil
			}
		default:
			lastErr = err
		}
	}
	if checkedAny {
		return "its branch has commits not merged into " + base, nil
	}
	return "", lastErr
}

// isCherryOrSquashMerged detects rebased commits (git cherry) or a squash
// merge commit on ref whose tree matches HEAD against the merge-base.
func isCherryOrSquashMerged(ctx context.Context, worktree, ref string) bool {
	if cherry, err := git(ctx, worktree, "cherry", ref, "HEAD"); err == nil && noUnpickedCommits(cherry) {
		return true
	}
	mb, err := git(ctx, worktree, "merge-base", ref, "HEAD")
	if err != nil || mb == "" {
		return false
	}
	tmp, err := git(ctx, worktree, "-c", "user.name=droi", "-c", "user.email=droi@invalid", "commit-tree", "HEAD^{tree}", "-p", mb, "-m", "squash-check")
	if err != nil || tmp == "" {
		return false
	}
	cherry, err := git(ctx, worktree, "cherry", ref, tmp)
	return err == nil && noUnpickedCommits(cherry)
}

func noUnpickedCommits(cherry string) bool {
	for line := range strings.SplitSeq(cherry, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "+") {
			return false
		}
	}
	return true
}
