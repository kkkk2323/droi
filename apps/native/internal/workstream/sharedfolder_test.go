package workstream

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestSharedFolderSafeReadWriteListDelete(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	ctx := context.Background()

	// Reject path escapes and invalid segments.
	for _, bad := range []string{"", "../secret", "a/../b", "/etc/passwd", `a\b`, "C:foo", " lead", "trail ", "a/..", "a/./b"} {
		if _, err := f.c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{ID: made.WorkstreamID, Path: bad, Content: "x"}); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
		if _, err := f.c.ReadSharedFile(ctx, made.WorkstreamID, bad); err == nil {
			t.Errorf("expected read rejection for %q", bad)
		}
	}

	// Create-only and optimistic concurrency via baseFingerprint.
	meta, err := f.c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{
		ID: made.WorkstreamID, Path: "notes/plan.md", Content: "# Plan\nv1\n", CreateOnly: true,
	})
	if err != nil || meta.Path != "notes/plan.md" || meta.Fingerprint == "" {
		t.Fatalf("createOnly write: %+v, %v", meta, err)
	}
	if _, err := f.c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{
		ID: made.WorkstreamID, Path: "notes/plan.md", Content: "dup", CreateOnly: true,
	}); !isConflict(err) {
		t.Fatalf("expected 409 conflict on createOnly, got %v", err)
	}
	if _, err := f.c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{
		ID: made.WorkstreamID, Path: "notes/plan.md", Content: "stale", BaseFingerprint: "deadbeef",
	}); !isConflict(err) {
		t.Fatalf("expected 409 conflict on stale fingerprint, got %v", err)
	}
	meta2, err := f.c.WriteSharedFile(ctx, gateway.WriteSharedFileRequest{
		ID: made.WorkstreamID, Path: "notes/plan.md", Content: "# Plan\nv2\n", BaseFingerprint: meta.Fingerprint,
	})
	if err != nil || meta2.Fingerprint == meta.Fingerprint {
		t.Fatalf("expected updated write: %+v, %v", meta2, err)
	}

	got, err := f.c.ReadSharedFile(ctx, made.WorkstreamID, "notes/plan.md")
	if err != nil || got.Content != "# Plan\nv2\n" || got.Encoding != "utf8" || got.Fingerprint != meta2.Fingerprint {
		t.Fatalf("read back: %+v, %v", got, err)
	}

	// Symlink containment check.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o600)
	_ = os.Symlink(outside, filepath.Join(f.c.SharedFolder(made.WorkstreamID), "link.txt"))
	if _, err := f.c.ReadSharedFile(ctx, made.WorkstreamID, "link.txt"); err == nil {
		t.Fatal("expected symlink read to be refused")
	}

	entries, err := f.c.ListSharedFiles(ctx, made.WorkstreamID, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range entries {
		paths = append(paths, e.Path)
	}
	if !contains(paths, "notes/plan.md") || contains(paths, "link.txt") {
		t.Fatalf("unexpected entries %v", paths)
	}

	// Non-empty directory delete refused; file delete succeeds.
	if err := f.c.DeleteSharedEntry(ctx, made.WorkstreamID, "notes"); err == nil {
		t.Fatal("expected non-empty dir delete refusal")
	}
	if err := f.c.DeleteSharedEntry(ctx, made.WorkstreamID, "notes/plan.md"); err != nil {
		t.Fatal(err)
	}
	if err := f.c.DeleteSharedEntry(ctx, made.WorkstreamID, "notes"); err != nil {
		t.Fatal(err)
	}
}

func TestWriteSharedFileMCPTool(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	out, err := f.call(ToolWriteSharedFile, map[string]any{
		"path":    "plan.md",
		"content": "# Goal\nShip it.\n",
	}, made.OrchestratorID)
	if err != nil || !strings.Contains(out, `"path": "plan.md"`) {
		t.Fatalf("write_shared_file: %q, %v", out, err)
	}
	// An agent writes its deliverables there too, into its own Workstream's
	// folder only.
	ag := f.spawn(made.OrchestratorID, "API", "Work")
	out, err = f.call(ToolWriteSharedFile, map[string]any{"path": "reports/api.md", "content": "Done.\n"}, ag)
	if err != nil || !strings.Contains(out, `"path": "reports/api.md"`) {
		t.Fatalf("an agent's write_shared_file: %q, %v", out, err)
	}
	if b, err := os.ReadFile(filepath.Join(f.c.SharedFolder(made.WorkstreamID), "reports", "api.md")); err != nil || string(b) != "Done.\n" {
		t.Fatalf("the agent's file: %q, %v", b, err)
	}
	if _, err := f.call(ToolWriteSharedFile, map[string]any{"path": "../x.md", "content": "x"}, ag); err == nil {
		t.Fatal("an agent wrote outside the Shared Folder")
	}
	if slices.Contains(agentHidden(), hostToolsSelector(ToolWriteSharedFile)[0]) {
		t.Fatal("write_shared_file is hidden from agents")
	}
	if _, err := f.call(ToolWriteSharedFile, map[string]any{"path": "x.md", "content": "x"}, "no-such-session"); err == nil {
		t.Fatal("a Session of no Workstream wrote a shared file")
	}
}

func isConflict(err error) bool {
	var c *gateway.ConflictError
	return errors.As(err, &c)
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
