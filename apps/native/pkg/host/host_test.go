package host

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSettingsCreatesTokenAndKeepsComputerID(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	s := OpenSettings(file, func(string) string { return "" })
	first := s.Get()
	if first.PairingToken == "" || first.ComputerID == "" {
		t.Fatalf("new settings lack ids: %+v", first)
	}
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("settings file mode: %v %v", st, err)
	}
	if err := s.Update(func(x *Settings) { x.ScratchFolder = OptString("/tmp/chats") }); err != nil {
		t.Fatal(err)
	}
	again := OpenSettings(file, func(string) string { return "" }).Get()
	if again.ComputerID != first.ComputerID || deref(again.ScratchFolder) != "/tmp/chats" {
		t.Fatalf("reload: %+v", again)
	}
}

func TestSettingsReadsDesktopShellFile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(file, []byte(`{"remoteAccess":false,"droidPath":null,"factoryApiBaseUrl":"http://127.0.0.1:9","appendSystemPrompt":"Be brief","pairingHost":null,"scratchFolder":null,"memoryEnabled":true,"memoryModel":null,"pairingToken":"tok","computerId":"cid","apiKey":"fk-x","login":null}`), 0o600)
	s := OpenSettings(file, func(string) string { return "" })
	g := s.Get()
	if g.PairingToken != "tok" || g.ComputerID != "cid" || deref(g.AppendSystemPrompt) != "Be brief" || !g.MemoryEnabled || s.APIKey() != "fk-x" {
		t.Fatalf("%+v", g)
	}
	if g.MemoryModelOrDefault() != DefaultMemoryModel {
		t.Fatal(g.MemoryModelOrDefault())
	}
	if len(g.RelayID) < 16 || OpenSettings(file, nil).Get().RelayID != g.RelayID {
		t.Fatalf("Relay Id %q is not made once and kept", g.RelayID)
	}
	env := OpenSettings(file, func(k string) string {
		if k == "FACTORY_API_KEY" {
			return "fk-env"
		}
		return ""
	})
	if env.APIKey() != "fk-env" {
		t.Fatal("env key does not win")
	}
}

func TestScratchFolderParsing(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"~": "/h", "~/x/../y": "/h/y", "/abs/": "/abs", "rel": "", "": ""} {
		if got := deref(ScratchFolderOf(in, "/h")); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestRelayAddressParsing(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{
		"https://relay.example.com/#key=Zk3-x_9": {"https://relay.example.com", "Zk3-x_9"},
		" https://relay.example.com#key=Zk3 ":    {"https://relay.example.com", "Zk3"},
		"relay.example.com":                      {"https://relay.example.com", ""},
		" https://relay.example.com/ ":           {"https://relay.example.com", ""},
		"http://10.0.0.5:8787/#key=k":            {"http://10.0.0.5:8787", "k"},
		"https://example.com/droi/":              {"https://example.com/droi", ""},
		"https://relay.example.com/#key=":        {"", ""},
		"https://relay.example.com/#other":       {"", ""},
		"ftp://relay.example.com":                {"", ""},
		"https://relay.example.com/?a=1":         {"", ""},
		"":                                       {"", ""},
		"not a host!":                            {"", ""},
	} {
		address, key := RelayAddressOf(in)
		if got := [2]string{deref(address), deref(key)}; got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestTheRelayAddressInRelayURLCarriesItsKey(t *testing.T) {
	t.Parallel()
	h := New(Config{UserData: t.TempDir(), Home: t.TempDir(), Env: func(string) string { return "" }})
	_ = h.Settings.Update(func(s *Settings) {
		s.RelayURL = OptString("https://relay.example.com/#key=from-the-address")
		s.RelayKey = OptString("ignored")
	})
	got := h.GatewayOptions("1.0.0", nil).Relay()
	if got.URL != "https://relay.example.com" || got.Key != "from-the-address" || got.ID == "" {
		t.Fatalf("%+v", got)
	}
}

func TestDroidInstallDirs(t *testing.T) {
	t.Parallel()
	if got := droidInstallDirs("darwin", "/h"); !reflect.DeepEqual(got, []string{filepath.Join("/h", ".local", "bin")}) {
		t.Errorf("darwin: %q", got)
	}
	if got := droidInstallDirs("windows", "/h"); !reflect.DeepEqual(got, []string{filepath.Join("/h", "bin"), filepath.Join("/h", ".local", "bin")}) {
		t.Errorf("windows: %q", got)
	}
}

func TestLocateDroidOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mk := func(p string) string {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
		return p
	}
	home := filepath.Join(dir, "home")
	local := mk(filepath.Join(home, ".local", "bin", droidBinary()))
	bin := filepath.Join(dir, "bin")
	if got := LocateDroid("", bin, home); got != local {
		t.Fatalf("fallback: %q", got)
	}
	onPath := mk(filepath.Join(bin, droidBinary()))
	if got := LocateDroid("", bin, home); got != onPath {
		t.Fatalf("PATH: %q", got)
	}
	over := mk(filepath.Join(dir, "custom"))
	if got := LocateDroid(over, bin, home); got != over {
		t.Fatalf("override: %q", got)
	}
	if got := LocateDroid(filepath.Join(dir, "missing"), "", filepath.Join(dir, "none")); got != "" {
		t.Fatalf("none: %q", got)
	}
}

func TestDroidBuildReplaced(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "droid")
	os.WriteFile(p, []byte("a"), 0o755)
	b := BuildOf(p)
	if b.Replaced() {
		t.Fatal("same file counts as replaced")
	}
	next := p + ".new"
	os.WriteFile(next, []byte("b"), 0o755)
	os.Chtimes(next, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	os.Rename(next, p)
	if !b.Replaced() {
		t.Fatal("replacement not noticed")
	}
	os.Remove(p)
	if b.Replaced() {
		t.Fatal("a missing file is not newer")
	}
}

func TestDaemonArgs(t *testing.T) {
	t.Parallel()
	got := strings.Join(DaemonArgs(4242, []string{"--liveness-fd", "3"}, ""), " ")
	if got != "daemon --host 127.0.0.1 --port 4242 --liveness-fd 3" {
		t.Fatal(got)
	}
}

func encrypt(t *testing.T, key []byte, plain string) string {
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCMWithNonceSize(block, 16)
	iv := []byte("0123456789abcdef")
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	ct, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	enc := base64.StdEncoding.EncodeToString
	return enc(iv) + ":" + enc(tag) + ":" + enc(ct)
}

func jwt(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"
}

func TestCliLoginFromFileStore(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	key := []byte("0123456789abcdef0123456789abcdef")
	os.WriteFile(filepath.Join(home, "auth.v2.key"), []byte(base64.StdEncoding.EncodeToString(key)), 0o600)
	token := jwt(map[string]any{"sub": "workos_user", "email": "dev@example.com"})
	creds, _ := json.Marshal(map[string]any{"access_token": token, "refresh_token": "r", "active_organization_id": "org_1"})
	os.WriteFile(filepath.Join(home, "auth.v2.file"), []byte(encrypt(t, key, string(creds))), 0o600)
	os.WriteFile(filepath.Join(home, "host.json"), []byte(`{"computerRegistration":{"userId":"factory_user","firestoreOrgId":"org_f"}}`), 0o600)

	r := &CliLoginReader{FactoryHome: home, ReadSecureKey: func(string) string { return "" }}
	login := r.Read()
	if login == nil || login.AccessToken != token || login.Account.UserID != "factory_user" || deref(login.Account.OrgID) != "org_1" || deref(login.Account.Email) != "dev@example.com" {
		t.Fatalf("%+v", login)
	}
	os.Remove(filepath.Join(home, "auth.v2.file"))
	if r.Read() != nil {
		t.Fatal("logged-out CLI still reads as a login")
	}
}

func TestWriteCliLoginIsTheCLIsLogin(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	key := []byte("0123456789abcdef0123456789abcdef")
	os.WriteFile(filepath.Join(home, "auth.v2.key"), []byte(base64.StdEncoding.EncodeToString(key)), 0o600)
	// An earlier login under a key-store key, which droid would read first.
	os.WriteFile(filepath.Join(home, "auth.v2.keyring"), []byte("old"), 0o600)
	token := jwt(map[string]any{"sub": "workos_user", "org_id": "org_w", "external_org_id": "fs_w"})
	if err := WriteCliLogin(home, token, "refresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "auth.v2.keyring")); !os.IsNotExist(err) {
		t.Error("the earlier secure login stays")
	}
	b, _ := os.ReadFile(filepath.Join(home, "auth.v2.file"))
	var creds map[string]any
	if err := json.Unmarshal([]byte(Decrypt(string(b), key)), &creds); err != nil {
		t.Fatalf("not under the existing key: %v", err)
	}
	if creds["access_token"] != token || creds["refresh_token"] != "refresh" || creds["active_organization_id"] != "fs_w" {
		t.Errorf("%v", creds)
	}
	r := &CliLoginReader{FactoryHome: home, ReadSecureKey: func(string) string { return "" }}
	if login := r.Read(); login == nil || login.AccessToken != token {
		t.Fatalf("%+v", login)
	}
	if err := RemoveCliLogin(home); err != nil || r.Read() != nil {
		t.Fatalf("signed out: %v %+v", err, r.Read())
	}
	if _, err := os.Stat(filepath.Join(home, "auth.v2.key")); err != nil {
		t.Error("signing out removed the key")
	}
}

func TestWriteCliLoginMakesAKey(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), ".factory")
	if err := WriteCliLogin(home, jwt(map[string]any{"sub": "u"}), "r"); err != nil {
		t.Fatal(err)
	}
	r := &CliLoginReader{FactoryHome: home, ReadSecureKey: func(string) string { return "" }}
	if r.Read() == nil {
		t.Fatal("no login under the new key")
	}
}

func TestAStoredDroiLoginMovesToTheCLI(t *testing.T) {
	t.Parallel()
	home, data := t.TempDir(), t.TempDir()
	cfg := Config{UserData: data, Home: home, Env: func(string) string { return "" }}
	login, _ := json.Marshal(storedLogin{AccessToken: jwt(map[string]any{"sub": "u"}), RefreshToken: "r", Account: Account{UserID: "u"}})
	if err := New(cfg).Settings.Update(func(s *Settings) { s.Login = OptString(string(login)) }); err != nil {
		t.Fatal(err)
	}
	h := New(cfg)
	if h.cli(h.FactoryHome()).Read() == nil {
		t.Fatal("the CLI has no login")
	}
	if h.Settings.Get().Login != nil && *h.Settings.Get().Login != "" {
		t.Error("Droi kept its own copy")
	}
	if s := h.LoginState(); s.Status != SignedIn || s.Source != "cli" {
		t.Errorf("%+v", s)
	}
}

func TestSupervisorRestartsAfterCrash(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	// A Daemon that exits at once: never healthy, so it is restarted.
	var mu sync.Mutex
	var states []DaemonStatus
	spawns := 0
	s := &Supervisor{
		Backoff:      []time.Duration{10 * time.Millisecond},
		ReadyTimeout: 300 * time.Millisecond,
		Spawn: func(port int) (*exec.Cmd, error) {
			mu.Lock()
			spawns++
			mu.Unlock()
			cmd := exec.Command("/bin/sh", "-c", "exit 3")
			return cmd, cmd.Start()
		},
		OnState: func(st DaemonState) {
			mu.Lock()
			states = append(states, st.Status)
			mu.Unlock()
		},
	}
	s.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := spawns
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Stop()
	mu.Lock()
	defer mu.Unlock()
	if spawns < 3 {
		t.Fatalf("spawned %d times, states %v", spawns, states)
	}
	if s.State().Status != DaemonStopped {
		t.Fatalf("state after Stop: %v", s.State())
	}
}

// Stop asks through Terminate and waits StopGrace before it kills; Exited
// hears of the end either way.
func TestSupervisorStopsThroughTerminate(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("needs sleep")
	}
	var mu sync.Mutex
	var terminated, exited []*exec.Cmd
	spawned := make(chan *exec.Cmd, 1)
	s := &Supervisor{
		ReadyTimeout: 10 * time.Second,
		StopGrace:    200 * time.Millisecond,
		Spawn: func(int) (*exec.Cmd, error) {
			cmd := exec.Command("/bin/sleep", "30")
			err := cmd.Start()
			spawned <- cmd
			return cmd, err
		},
		Terminate: func(cmd *exec.Cmd) { mu.Lock(); terminated = append(terminated, cmd); mu.Unlock() },
		Exited:    func(cmd *exec.Cmd) { mu.Lock(); exited = append(exited, cmd); mu.Unlock() },
	}
	s.Start()
	cmd := <-spawned
	// The child is the Supervisor's once launch took it.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		s.mu.Lock()
		taken := s.child != nil
		s.mu.Unlock()
		if taken {
			break
		}
	}
	start := time.Now()
	s.Stop()
	if took := time.Since(start); took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("Stop took %v, want the grace and then a kill", took)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(terminated) != 1 || terminated[0] != cmd || len(exited) != 1 || exited[0] != cmd {
		t.Fatalf("terminated %v, exited %v", terminated, exited)
	}
}

func TestSupervisorKeepsWhyTheLastAttemptFailed(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var states []DaemonState
	s := &Supervisor{
		Backoff: []time.Duration{10 * time.Millisecond},
		Spawn:   func(int) (*exec.Cmd, error) { return nil, errNoDroid },
		OnState: func(st DaemonState) {
			mu.Lock()
			states = append(states, st)
			mu.Unlock()
		},
	}
	s.Start()
	defer s.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		var first, retry *DaemonState
		for i := range states {
			if states[i].Status != DaemonStarting {
				continue
			}
			if states[i].Attempt == 1 && first == nil {
				first = &states[i]
			} else if states[i].Attempt > 1 && retry == nil {
				retry = &states[i]
			}
		}
		mu.Unlock()
		if first != nil && retry != nil {
			if first.Reason != "" {
				t.Fatalf("the first attempt has a reason: %+v", *first)
			}
			if !retry.DroidMissing() {
				t.Fatalf("a retry forgot why: %+v", *retry)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no retry: %+v", states)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
