package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/app"
	"github.com/kkkk2323/droi/apps/native/internal/computer"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func assertTesterClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("Untracked reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("StaticEffects: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("OwnedWrites: %v", got)
	}
	if got := tt.StoreWrites(); len(got) > 0 {
		t.Errorf("StoreWrites: %v", got)
	}
}

func hasText(tt *ui.Tester, sub string) bool {
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, sub) {
			return true
		}
	}
	return false
}

func untilFrame(t *testing.T, tt *ui.Tester, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tt.Frame()
		if ok() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never: %s; texts %q", what, tt.Texts())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPairingViewRememberedAndForget(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()

	store := prefs.Memory()
	mac := computer.Paired{ID: "mac-1", Name: "Work Mac", Gateway: "http://10.0.0.1:41499", Token: "tok-1"}
	linux := computer.Paired{ID: "lin-1", Name: "", Gateway: "http://10.0.0.2:41499", Token: "tok-2"}
	computer.Follow(store, mac)
	computer.Follow(store, linux)
	computer.UseThisComputer(store)

	p := newPhone(store, t.TempDir(), devVersion)
	var opened []computer.Paired
	p.openFn = func(to computer.Paired) *inside {
		opened = append(opened, to)
		return &inside{}
	}

	k := app.PrefsKit(store, "en-US")
	tt := ui.NewTester(func() {
		p.pairingView(k)
	}, 402, 874)
	tt.SetInsets(47, 0, 34, 0)
	tt.Frame()

	if !hasText(tt, "Pair with a computer") {
		t.Fatalf("missing heading; texts=%q", tt.Texts())
	}
	if !hasText(tt, "Work Mac") || !hasText(tt, "http://10.0.0.2:41499") {
		t.Fatalf("missing remembered computers; texts=%q", tt.Texts())
	}

	// Safe area band takes the pairing page background colour.
	img := tt.Image()
	b := img.Bounds()
	px := img.RGBAAt(b.Dx()/2, b.Max.Y-2)
	gotBG := s.RGB(px.R, px.G, px.B)
	wantBG := k.T.Background
	if gotBG.R != wantBG.R || gotBG.G != wantBG.G || gotBG.B != wantBG.B {
		t.Errorf("safe area band = %v, want %v", gotBG, wantBG)
	}

	// Forgetting a remembered computer removes its row reactively.
	if err := tt.Click("Forget Work Mac"); err != nil {
		t.Fatalf("click Forget Work Mac: %v", err)
	}
	tt.Frame()
	if hasText(tt, "Work Mac") {
		t.Errorf("Work Mac still shown after Forget; texts=%q", tt.Texts())
	}
	if !hasText(tt, "http://10.0.0.2:41499") {
		t.Errorf("other computer disappeared after Forget; texts=%q", tt.Texts())
	}

	// Clicking a remembered computer follows it and switches shown.
	if err := tt.Click("http://10.0.0.2:41499"); err != nil {
		t.Fatalf("click remembered computer: %v", err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].ID != "lin-1" {
		t.Fatalf("opened=%+v, want lin-1", opened)
	}
	if p.shown.Peek() == nil {
		t.Fatal("p.shown was not set after choosing a computer")
	}

	assertTesterClean(t, tt)
}

func TestPairingViewVerifyAndScanFlows(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()

	store := prefs.Memory()
	p := newPhone(store, t.TempDir(), devVersion)

	verifyCh := make(chan struct{})
	var mu sync.Mutex
	var gotLinks []string
	var opened []computer.Paired
	p.openFn = func(to computer.Paired) *inside {
		opened = append(opened, to)
		return &inside{}
	}
	p.scanFn = func() (string, error) {
		return "", context.DeadlineExceeded
	}
	p.verifyFn = func(_ context.Context, raw string) (computer.Paired, error) {
		mu.Lock()
		gotLinks = append(gotLinks, raw)
		mu.Unlock()
		if strings.Contains(raw, "bad") {
			return computer.Paired{}, errors.New("unreachable")
		}
		<-verifyCh
		return computer.Paired{ID: "mac-2", Name: "Studio", Gateway: "http://10.0.0.5:41499", Token: "tok-5"}, nil
	}

	k := app.PrefsKit(store, "en-US")
	tt := ui.NewTester(func() {
		p.pairingView(k)
	}, 402, 874)
	tt.Frame()

	// Scan QR deadline error renders status message.
	if err := tt.Click("Scan QR code"); err != nil {
		t.Fatalf("click Scan QR code: %v", err)
	}
	untilFrame(t, tt, "camera timeout error", func() bool {
		return hasText(tt, "The camera closed before it read a code.")
	})

	// Typing a bad link enables Connect and shows verify error.
	if err := tt.Click("Pairing link"); err != nil {
		t.Fatalf("click Pairing link: %v", err)
	}
	tt.Type("http://bad/#pair=1")
	tt.Frame()
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("click Connect: %v", err)
	}
	untilFrame(t, tt, "verify error", func() bool {
		return hasText(tt, "unreachable")
	})

	// Submitting a good link shows Checking state, then pairs and updates shown.
	if err := tt.Click("Pairing link"); err != nil {
		t.Fatalf("focus Pairing link: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("http://good/#pair=5")
	tt.Key(0, ui.KeyEnter)
	untilFrame(t, tt, "checking label", func() bool {
		return hasText(tt, "Checking the link…")
	})
	close(verifyCh)
	untilFrame(t, tt, "paired shown", func() bool {
		return p.shown.Peek() != nil
	})
	if len(opened) != 1 || opened[0].ID != "mac-2" {
		t.Fatalf("opened=%+v, want mac-2", opened)
	}
	if loaded := computer.Load(store); loaded == nil || loaded.ID != "mac-2" {
		t.Fatalf("computer.Load = %+v, want mac-2", loaded)
	}
	mu.Lock()
	gotCount := len(gotLinks)
	gotCopy := append([]string(nil), gotLinks...)
	mu.Unlock()
	if gotCount != 2 {
		t.Fatalf("verify calls = %v, want 2", gotCopy)
	}

	assertTesterClean(t, tt)
}
