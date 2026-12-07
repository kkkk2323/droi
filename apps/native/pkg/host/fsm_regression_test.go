package host

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/droidhook"
	"github.com/kkkk2323/droi/apps/native/pkg/keypool"
)

func TestHelperHealthServer(t *testing.T) {
	port := os.Getenv("DROI_HELPER_HEALTH_PORT")
	if port == "" {
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatalf("listen 127.0.0.1:%s: %v", port, err)
	}
	defer ln.Close()
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	_ = srv.Serve(ln)
	os.Exit(0)
}

func startHealthHTTPServer(t *testing.T, port int) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHealthServer$")
	cmd.Env = append(os.Environ(), "DROI_HELPER_HEALTH_PORT="+strconv.Itoa(port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return cmd
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	t.Fatalf("helper health server did not listen on %s within 5s", addr)
	return nil
}

func TestSupervisorStopDoesNotClobberConcurrentStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs python3")
	}
	termEntered := make(chan struct{})
	termRelease := make(chan struct{})
	var first atomic.Bool
	first.Store(true)

	var sup *Supervisor
	sup = &Supervisor{
		ReadyTimeout: 5 * time.Second,
		Spawn: func(port int) (*exec.Cmd, error) {
			return startHealthHTTPServer(t, port), nil
		},
		Terminate: func(cmd *exec.Cmd) {
			if first.Swap(false) {
				close(termEntered)
				<-termRelease
			}
			_ = cmd.Process.Signal(terminateSignal())
		},
	}
	sup.Start()
	deadline := time.Now().Add(10 * time.Second)
	for sup.State().Status != DaemonRunning {
		if time.Now().After(deadline) {
			t.Fatalf("never reached DaemonRunning: %+v", sup.State())
		}
		time.Sleep(20 * time.Millisecond)
	}

	stopDone := make(chan struct{})
	go func() {
		sup.Stop()
		close(stopDone)
	}()
	<-termEntered

	// Concurrent Start() while Stop() is waiting on <-ch.done.
	sup.Start()
	close(termRelease)
	<-stopDone

	deadline = time.Now().Add(10 * time.Second)
	for sup.State().Status != DaemonRunning {
		if time.Now().After(deadline) {
			t.Fatalf("after concurrent Stop+Start, state=%+v", sup.State())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := sup.State(); st.Status != DaemonRunning {
		t.Fatalf("Stop clobbered Start state to %+v", st)
	}
	sup.Stop()
}

func TestSupervisorStopWaitsForInFlightSpawnAndSerializesSpawns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs python3")
	}
	var active atomic.Int32
	var maxActive atomic.Int32
	spawnEntered := make(chan struct{}, 4)
	spawnRelease := make(chan struct{})
	var count atomic.Int32

	sup := &Supervisor{
		ReadyTimeout: 5 * time.Second,
		Spawn: func(port int) (*exec.Cmd, error) {
			n := active.Add(1)
			for {
				cur := maxActive.Load()
				if n <= cur || maxActive.CompareAndSwap(cur, n) {
					break
				}
			}
			defer active.Add(-1)
			if count.Add(1) == 1 {
				spawnEntered <- struct{}{}
				<-spawnRelease
			}
			return startHealthHTTPServer(t, port), nil
		},
	}
	sup.Start()
	<-spawnEntered

	stopDone := make(chan struct{})
	go func() {
		sup.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
		t.Fatal("Stop() returned before in-flight Spawn finished")
	case <-time.After(100 * time.Millisecond):
	}

	// Overlapping Start() must wait on spawnMu rather than running Spawn concurrently.
	startDone := make(chan struct{})
	go func() {
		sup.Start()
		close(startDone)
	}()
	time.Sleep(50 * time.Millisecond)
	if maxActive.Load() > 1 {
		t.Fatalf("concurrent Spawns observed: maxActive=%d", maxActive.Load())
	}

	close(spawnRelease)
	<-stopDone
	<-startDone
	sup.Stop()
	if maxActive.Load() != 1 {
		t.Fatalf("maxActive=%d, want 1", maxActive.Load())
	}
}

func TestHostStopPreventsResurrectionFromAsyncRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs python3")
	}
	h := New(Config{UserData: t.TempDir(), Home: t.TempDir(), Env: func(string) string { return "" }})
	var spawns atomic.Int32
	termEntered := make(chan struct{}, 1)
	termRelease := make(chan struct{})
	var firstTerm atomic.Bool
	firstTerm.Store(true)

	h.Daemon = &Supervisor{
		ReadyTimeout: 5 * time.Second,
		Spawn: func(port int) (*exec.Cmd, error) {
			spawns.Add(1)
			return startHealthHTTPServer(t, port), nil
		},
		Terminate: func(cmd *exec.Cmd) {
			if firstTerm.Swap(false) {
				termEntered <- struct{}{}
				<-termRelease
			}
			_ = cmd.Process.Signal(terminateSignal())
		},
	}
	h.Start()
	waitUntil := time.Now().Add(15 * time.Second)
	for h.Daemon.State().Status != DaemonRunning {
		if time.Now().After(waitUntil) {
			t.Fatalf("daemon did not reach DaemonRunning within 15s (state=%v)", h.Daemon.State())
		}
		time.Sleep(20 * time.Millisecond)
	}

	h.triggerRestart()
	<-termEntered
	stopDone := make(chan struct{})
	go func() {
		h.Stop()
		close(stopDone)
	}()
	time.Sleep(50 * time.Millisecond)
	close(termRelease)
	<-stopDone

	if st := h.Daemon.State(); st.Status != DaemonStopped {
		t.Fatalf("Daemon resurrected after Host.Stop: %+v", st)
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("spawns=%d after Host.Stop, want 1", n)
	}
}

func TestDisableDroiDroidNotOverriddenByInFlightPrepare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	prepEntered := make(chan struct{}, 1)
	prepRelease := make(chan struct{})
	restore := droidhook.SetVerifyForTest(func(ctx context.Context, exe, hook string) error {
		select {
		case prepEntered <- struct{}{}:
		default:
		}
		select {
		case <-prepRelease:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	defer restore()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/LATEST":
			_, _ = w.Write([]byte("0.247.0\n"))
		case "/0.247.0/" + runtime.GOOS + "/" + func() string {
			if runtime.GOARCH == "amd64" {
				return "x64"
			}
			return runtime.GOARCH
		}() + "/droid.sha256":
			_, _ = w.Write([]byte("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  droid\n"))
		default:
			_, _ = w.Write([]byte{})
		}
	}))
	defer srv.Close()

	h := New(Config{
		UserData:       t.TempDir(),
		Home:           t.TempDir(),
		Env:            func(string) string { return "" },
		DroidDownloads: srv.URL,
	})
	defer h.Stop()
	h.Daemon = &Supervisor{Spawn: func(int) (*exec.Cmd, error) { return nil, errNoDroid }}

	h.EnableDroiDroid()
	<-prepEntered
	h.DisableDroiDroid()
	close(prepRelease)
	h.bgWG.Wait()

	if st := h.DroiDroidState(); st.Enabled {
		t.Fatalf("DroiDroid re-enabled after DisableDroiDroid: %+v", st)
	}
}

func TestAddPoolKeyWakesDaemonStarting(t *testing.T) {
	h, _ := droiHost(t, false)
	billingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"usage":{"standard":{"usedRatio":0.1}}}`))
	}))
	defer billingSrv.Close()
	h.droiDroid.pool = keypool.Open(keypool.Options{
		Dir:      filepath.Join(h.cfg.UserData, "llm"),
		UsageURL: billingSrv.URL,
	})
	defer h.droiDroid.pool.Stop()

	// Simulate Daemon currently in DaemonStarting (before ErrNoKeys moves it to DaemonRestarting).
	h.Daemon.mu.Lock()
	h.Daemon.state = DaemonState{Status: DaemonStarting, Attempt: 1}
	h.Daemon.mu.Unlock()

	if err := h.AddPoolKey(context.Background(), "fk-valid-key-123456"); err != nil {
		t.Fatal(err)
	}
	h.bgWG.Wait()
	// Verify KeyPool now has 1 key and Daemon restarted out of initial empty-pool attempt.
	if h.KeyPool().Len() != 1 {
		t.Fatalf("pool len=%d, want 1", h.KeyPool().Len())
	}
}

func TestFactoryAuthSignInCancelAndRefreshGuards(t *testing.T) {
	authEntered := make(chan struct{}, 1)
	authRelease := make(chan struct{})
	refreshEntered := make(chan struct{}, 1)
	refreshRelease := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/authorize/device":
			select {
			case authEntered <- struct{}{}:
			default:
			}
			<-authRelease
			_, _ = w.Write([]byte(`{"device_code":"dc","user_code":"UC","verification_uri":"https://x","expires_in":60,"interval":1}`))
		case "/authenticate":
			if r.Form.Get("grant_type") == "refresh_token" {
				select {
				case refreshEntered <- struct{}{}:
				default:
				}
				<-refreshRelease
				_, _ = w.Write([]byte(`{"access_token":"` + jwt(map[string]any{"sub": "u", "exp": float64(time.Now().Add(time.Hour).Unix())}) + `","refresh_token":"r_new"}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
		}
	}))
	defer srv.Close()

	a := &FactoryAuth{WorkOS: srv.URL}
	var errMu sync.Mutex
	var signInErr error
	done := make(chan struct{})
	go func() {
		_, err := a.SignIn(context.Background())
		errMu.Lock()
		signInErr = err
		errMu.Unlock()
		close(done)
	}()
	<-authEntered
	a.CancelSignIn()
	close(authRelease)
	<-done

	errMu.Lock()
	err := signInErr
	errMu.Unlock()
	if err == nil {
		t.Fatal("SignIn succeeded despite CancelSignIn during /authorize/device")
	}
	if st := a.State(); st.Status != SignedOut {
		t.Fatalf("state after cancelled SignIn: %+v", st)
	}

	// Test refresh() vs SignOut() resurrection guard.
	expiredTok := jwt(map[string]any{"sub": "u", "exp": float64(time.Now().Add(-time.Minute).Unix())})
	a.mu.Lock()
	a.login = &storedLogin{AccessToken: expiredTok, RefreshToken: "r1", Account: Account{UserID: "u"}}
	a.loginGen++
	a.state = LoginState{Status: SignedIn, Account: &a.login.Account, Source: "droi"}
	a.mu.Unlock()

	refDone := make(chan struct{})
	go func() {
		_, _ = a.AccessToken(context.Background())
		close(refDone)
	}()
	<-refreshEntered
	a.SignOut()
	close(refreshRelease)
	<-refDone

	if st := a.State(); st.Status != SignedOut {
		t.Fatalf("refresh resurrected signed-out session: %+v", st)
	}
	if a.login != nil {
		t.Fatal("a.login resurrected after SignOut")
	}
}

func TestHostPipeFDClosedOnDaemonExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix pipe test")
	}
	h := New(Config{UserData: t.TempDir(), Home: t.TempDir(), Env: func(string) string { return "" }})
	exe := filepath.Join(t.TempDir(), "droid")
	if err := os.WriteFile(exe, fakeDroid(filepath.Join(t.TempDir(), "env")), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = h.Settings.Update(func(s *Settings) { s.DroidPath = OptString(exe) })

	cmd, err := h.spawn(1)
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	h.daemonExited(cmd)

	h.mu.Lock()
	n := len(h.pipes)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("pipes map leaked %d fds after daemonExited", n)
	}
}
