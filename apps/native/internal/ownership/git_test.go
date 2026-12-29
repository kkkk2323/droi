package ownership

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeOwnershipFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}

func TestGitRemoteRefsAndWorktreeBranch(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	config := "# remotes used for ownership tests\n" +
		"[core]\n" +
		"\tbare = false\n" +
		"[remote \"origin\"]\n" +
		"\turl = git@github.com:Example/Monorepo.git\n" +
		"[remote \"upstream\"]\n" +
		"\turl = https://gitlab.example.com/group/sub/proj.git ; trailing comment\n"
	writeOwnershipFile(t, filepath.Join(repo, ".git", "config"), config)
	writeOwnershipFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")

	refs := GitRemoteRefs(repo)
	var slugs []string
	for _, ref := range refs {
		slugs = append(slugs, ref.URLSlug)
	}
	want := []string{"github.com/example/monorepo", "gitlab.example.com/group/sub/proj"}
	if !reflect.DeepEqual(slugs, want) {
		t.Fatalf("GitRemoteRefs = %v, want %v", slugs, want)
	}
	if got := WorktreeBranch(repo); got != "main" {
		t.Fatalf("WorktreeBranch(repo) = %q, want main", got)
	}

	wt := filepath.Join(root, "wt")
	gitDir := filepath.Join(repo, ".git", "worktrees", "wt1")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeOwnershipFile(t, filepath.Join(wt, ".git"), "gitdir: "+gitDir+"\n")
	writeOwnershipFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/feat/Pay\n")
	writeOwnershipFile(t, filepath.Join(gitDir, "commondir"), "../..\n")
	if got := WorktreeBranch(wt); got != "feat/Pay" {
		t.Fatalf("WorktreeBranch(wt) = %q, want feat/Pay", got)
	}
	wtRefs := GitRemoteRefs(wt)
	if len(wtRefs) != 2 || wtRefs[0].URLSlug != want[0] {
		t.Fatalf("GitRemoteRefs(wt) = %+v", wtRefs)
	}

	writeOwnershipFile(t, filepath.Join(repo, ".git", "HEAD"), "0123456789abcdef\n")
	if got := WorktreeBranch(repo); got != "" {
		t.Fatalf("detached HEAD branch = %q, want empty", got)
	}
	if got := WorktreeBranch(filepath.Join(root, "not-git")); got != "" {
		t.Fatalf("non-git branch = %q, want empty", got)
	}
	if refs := GitRemoteRefs(filepath.Join(root, "not-git")); len(refs) != 0 {
		t.Fatalf("non-git remotes = %+v", refs)
	}
}
