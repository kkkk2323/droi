package icons

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestEveryIconParses(t *testing.T) {
	entries, err := fs.ReadDir(files, "svg")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 50 {
		t.Fatalf("only %d icons", len(entries))
	}
	for _, e := range entries {
		Get(strings.TrimSuffix(e.Name(), ".svg"))
	}
}

func TestRegisterAddsAnIconAndKeepsDrois(t *testing.T) {
	defer func() {
		mu.Lock()
		delete(added, "corp-test-mark")
		delete(added, "check")
		mu.Unlock()
	}()
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 4h16v16H4z"/></svg>`)
	Register("corp-test-mark", svg)
	if Get("corp-test-mark") == nil || Stroked("corp-test-mark", 1.5) == nil {
		t.Fatal("the registered icon does not draw")
	}
	Register("check", svg)
	if b, _ := source("check"); string(b) == string(svg) {
		t.Error("a registered icon replaced Droi's")
	}
}

func TestRetainedViewAndDynamicIcon(t *testing.T) {
	name := ui.NewSignal("check")
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(4), s.Gap(4)).Children(func() {
			View("check", 16, s.Hex("#171717"))
			Dynamic(name.Get, 16, s.Palette.Text)
		})
	}, 64, 32)
	tt.Frame()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	before := bytes.Clone(tt.Image().Pix)

	name.Set("x")
	tt.Frame()
	if bytes.Equal(before, tt.Image().Pix) {
		t.Error("dynamic icon did not repaint when name changed")
	}
}
