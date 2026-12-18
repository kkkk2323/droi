package host_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/workstream"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// TestLiveOverlaySkills starts a real Daemon with the Workstream skills in
// its Runtime Overlay (ADR 0043) and checks what Droi relies on: the Daemon
// lists each skill for a Session, as one a user can run, and a starter's
// brief reaches a Session without starting a turn. No message goes to a
// model, so it costs nothing. Run it for each new droid: a skill of droid's
// own with one of these names would be replaced in every Session.
//
// With FACTORY_API_KEY set, or DROI_LIVE_USE_CLI_LOGIN=1 to use this
// computer's droid login in a throwaway HOME; DROID_PATH picks the droid.
func TestLiveOverlaySkills(t *testing.T) {
	key, useLogin := os.Getenv("FACTORY_API_KEY"), os.Getenv("DROI_LIVE_USE_CLI_LOGIN") == "1"
	if key == "" && !useLogin {
		t.Skip("FACTORY_API_KEY is not set (and DROI_LIVE_USE_CLI_LOGIN != 1)")
	}
	realHome, _ := os.UserHomeDir()
	droidPath := os.Getenv("DROID_PATH")
	if droidPath == "" {
		droidPath = filepath.Join(realHome, ".local", "bin", "droid")
		if p, err := exec.LookPath("droid"); err == nil {
			droidPath = p
		}
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	home, workspace := filepath.Join(root, "home"), filepath.Join(root, "workspace")
	if err := os.MkdirAll(filepath.Join(home, ".factory"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Mkdir(workspace, 0o755)
	if key == "" {
		for _, name := range []string{"auth.v2.file", "auth.v2.key"} {
			b, err := os.ReadFile(filepath.Join(realHome, ".factory", name))
			if err != nil {
				t.Skipf("no droid login on this computer: %v", err)
			}
			if err := os.WriteFile(filepath.Join(home, ".factory", name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	overlay := filepath.Join(root, "runtime-overlay.json")
	if err := host.WriteRuntimeOverlay(overlay, host.BuildRuntimeOverlayWith(host.MemoryAttachment{}, host.OverlayOptions{Skills: workstream.Skills()})); err != nil {
		t.Fatal(err)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(droidPath, host.DaemonArgs(port, []string{"--parent-pid", fmt.Sprint(os.Getpid())}, overlay)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HOME="+home)
	if key != "" {
		cmd.Env = append(cmd.Env, "FACTORY_API_KEY="+key)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cred := &droid.Credential{APIKey: key}
	if key == "" {
		h := host.New(host.Config{UserData: filepath.Join(root, "data"), Home: home, FactoryRoot: home, Env: func(string) string { return "" }})
		var err error
		if cred, err = h.Credential(ctx); err != nil {
			t.Fatalf("the droid login gives no credential: %v", err)
		}
	}
	var c *droid.Client
	var err error
	for i := 0; i < 150 && c == nil; i++ {
		if c, err = droid.Dial(ctx, droid.Options{URL: fmt.Sprintf("ws://127.0.0.1:%d", port), Credential: cred}); c == nil {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if c == nil {
		t.Fatalf("the Daemon did not take a connection: %v", err)
	}
	defer c.Close()
	out, _ := exec.Command(droidPath, "--version").Output()
	t.Logf("droid %s", strings.TrimSpace(string(out)))

	init, err := c.InitializeSession(ctx, protocol.InitializeSessionParams{MachineID: "local", Cwd: workspace, AutonomyLevel: protocol.AutonomyLevelLow})
	if err != nil {
		t.Fatal(err)
	}
	withContent := true
	listed, err := c.ListSkills(ctx, protocol.ListSkillsParams{SessionID: init.SessionID, IncludeContent: &withContent})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range sessions.WorkstreamSkills {
		var found []protocol.SkillInfo
		for _, sk := range listed.Skills {
			if sk.Name == name {
				found = append(found, sk)
			}
		}
		if len(found) != 1 {
			t.Errorf("the Daemon lists %d skills named %s", len(found), name)
			continue
		}
		sk := found[0]
		if sk.UserInvocable == nil || !*sk.UserInvocable || sk.Enabled != nil && !*sk.Enabled || len(sk.FrontmatterIssues) > 0 {
			t.Errorf("%s as the Daemon lists it: %+v", name, sk)
		}
		if !strings.HasPrefix(sk.Content, "# Autoresearch") || !strings.Contains(sk.Content, "write_shared_file") {
			t.Errorf("%s has another's words: %.200q", name, sk.Content)
		}
		t.Logf("%s: location %s, %d characters", name, sk.Location, len(sk.Content))
	}

	// A starter's brief, as hostsession.Runner.Brief sends it.
	if _, err := c.LoadSession(ctx, protocol.LoadSessionParams{SessionID: init.SessionID}); err != nil {
		t.Fatal(err)
	}
	skip := true
	if _, err := c.AddUserMessage(ctx, protocol.AddUserMessageParams{SessionID: init.SessionID, Text: "<system-reminder>\nA brief.\n</system-reminder>", SkipAgentLoop: &skip, Visibility: protocol.MessageVisibilityLLMOnly}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		opened, err := c.ListOpenedSessions(ctx, protocol.ListOpenedSessionsParams{})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range opened.Sessions {
			if o.SessionID == init.SessionID && o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle {
				_, _ = c.InterruptSession(ctx, protocol.InterruptSessionParams{SessionID: init.SessionID})
				t.Fatalf("the brief started a turn: %s", o.WorkingState)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	hundred := float64(100)
	page, err := c.GetSessionMessages(ctx, protocol.GetSessionMessagesParams{SessionID: init.SessionID, Limit: &hundred})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Visibility != protocol.MessageVisibilityLLMOnly {
		t.Fatalf("the Session's messages after the brief: %+v", page.Messages)
	}
}
