package app

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func TestPastingAnImageAttachesIt(t *testing.T) {
	var clip []byte
	h := newHarnessWith(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "One", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}}}}}, "", func(cfg *Config) {
		cfg.ReadImage = func() []byte { return clip }
	})
	h.openSession("One")
	// Text on the clipboard pastes as text, once the Session is loaded.
	h.tt.SetClipboard("plain words")
	h.until("a text paste", func() bool {
		if _, ok := h.tt.Find("Message"); !ok {
			return false
		}
		_ = h.tt.Click("Message")
		h.frame()
		h.tt.Command("paste")
		h.frame()
		return h.a.views[h.a.Route().SessionID].composer.textSig.Peek() == "plain words"
	})
	if v := h.a.views[h.a.Route().SessionID]; len(v.composer.imagesSig.Peek()) != 0 {
		t.Fatalf("a text paste attached %d images", len(v.composer.imagesSig.Peek()))
	}

	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	clip = b.Bytes()
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.frame()
	v := h.a.views[h.a.Route().SessionID]
	if imgs := v.composer.imagesSig.Peek(); len(imgs) != 1 || imgs[0].MediaType != "image/png" {
		t.Fatalf("image paste: %+v", imgs)
	}
	if text := v.composer.textSig.Peek(); text != "plain words" {
		t.Fatalf("an image paste changed the text: %q", text)
	}
}

// Paste of the Edit menu (⌘V in the app, as the menu takes the key) comes
// to the focused text area as the paste command, which the composer sees
// first to attach the clipboard's image.
func TestPasteOfTheEditMenuAttachesAnImage(t *testing.T) {
	var clip []byte
	h := newHarnessWith(t, sessionsScenario(), "", func(cfg *Config) {
		cfg.ReadImage = func() []byte { return clip }
	})
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Message")
	h.tt.Command("paste")
	h.frame()
	if len(h.a.newPage.imagesSig.Peek()) != 0 {
		t.Fatal("no image on the clipboard, yet the paste took one")
	}
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	clip = b.Bytes()
	h.tt.Command("paste")
	h.frame()
	if len(h.a.newPage.imagesSig.Peek()) != 1 {
		t.Fatalf("the New session page's composer has %d images", len(h.a.newPage.imagesSig.Peek()))
	}
	if _, ok := h.tt.Find("Pasted image.png"); !ok {
		t.Fatal("the pasted image is not shown")
	}

	h.openSession("Fix the login race")
	h.until("the composer", func() bool {
		if _, ok := h.tt.Find("Message composer"); !ok {
			return false
		}
		_ = h.tt.Click("Message")
		h.frame()
		h.tt.Command("paste")
		h.frame()
		v := h.a.views[h.a.Route().SessionID]
		return v != nil && len(v.composer.imagesSig.Peek()) > 0
	})
	v := h.a.views[h.a.Route().SessionID]
	if len(v.composer.imagesSig.Peek()) != 1 {
		t.Fatalf("the Session's composer has %d images", len(v.composer.imagesSig.Peek()))
	}
	_ = h.tt.Click("Search sessions and workspaces")
	h.frame()
	h.tt.Command("paste")
	h.frame()
	if len(v.composer.imagesSig.Peek()) != 1 || len(h.a.newPage.imagesSig.Peek()) != 1 {
		t.Fatal("the image went to a composer without the focus")
	}
}

func TestAnImagePastedOnTheNewSessionPageShows(t *testing.T) {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	h := newHarnessWith(t, sessionsScenario(), "", func(cfg *Config) {
		cfg.ReadImage = func() []byte { return b.Bytes() }
	})
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Message")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.frame()
	if len(h.a.newPage.imagesSig.Peek()) != 1 {
		t.Fatalf("the paste attached %d images", len(h.a.newPage.imagesSig.Peek()))
	}
	if _, ok := h.tt.Find("Pasted image.png"); !ok {
		t.Fatal("the pasted image is not shown")
	}
	h.click("Remove Pasted image.png")
	if len(h.a.newPage.imagesSig.Peek()) != 0 {
		t.Fatal("removing the image kept it")
	}
}

// A file copied in the Finder pastes as its path (or, for a picture, as the
// picture), not as the icon the clipboard also holds.
func TestPastingCopiedFilesAddsTheirPaths(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "clip one.mp4")
	_ = os.WriteFile(video, []byte("not a picture"), 0o644)
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	shot := filepath.Join(dir, "shot.png")
	_ = os.WriteFile(shot, b.Bytes(), 0o644)
	icon := b.Bytes()
	files := []string{video, shot}
	h := newHarnessWith(t, sessionsScenario(), "", func(cfg *Config) {
		cfg.ReadImage = func() []byte { return icon }
		cfg.ReadFiles = func() []string { return files }
	})
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Message")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.frame()
	if want := strconv.Quote(video) + " "; h.a.newPage.textSig.Peek() != want {
		t.Fatalf("the New session page's text is %q, want %q", h.a.newPage.textSig.Peek(), want)
	}
	if imgs := h.a.newPage.imagesSig.Peek(); len(imgs) != 1 || imgs[0].Name != "shot.png" {
		t.Fatalf("the New session page's images: %+v", imgs)
	}

	h.openSession("Fix the login race")
	h.until("the composer", func() bool {
		if _, ok := h.tt.Find("Message composer"); !ok {
			return false
		}
		_ = h.tt.Click("Message")
		h.frame()
		h.tt.Command("paste")
		h.frame()
		v := h.a.views[h.a.Route().SessionID]
		return v != nil && v.composer.textSig.Peek() != ""
	})
	v := h.a.views[h.a.Route().SessionID]
	if want := strconv.Quote(video) + " "; v.composer.textSig.Peek() != want {
		t.Fatalf("the Session's text is %q, want %q", v.composer.textSig.Peek(), want)
	}
	if imgs := v.composer.imagesSig.Peek(); len(imgs) != 1 || imgs[0].Name != "shot.png" {
		t.Fatalf("the Session's images: %+v", imgs)
	}
}

func TestPastingCopiedDirectoryAddsItsPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My Folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{dir}
	h := newHarnessWith(t, sessionsScenario(), "", func(cfg *Config) {
		cfg.ReadFiles = func() []string { return files }
	})
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Message")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.frame()
	want := strconv.Quote(dir) + " "
	if got := h.a.newPage.textSig.Peek(); got != want {
		t.Fatalf("the New session page's text is %q, want %q", got, want)
	}
	if imgs := h.a.newPage.imagesSig.Peek(); len(imgs) != 0 {
		t.Fatalf("the New session page attached %d images from a directory", len(imgs))
	}

	h.openSession("Fix the login race")
	h.until("the composer", func() bool {
		if _, ok := h.tt.Find("Message composer"); !ok {
			return false
		}
		_ = h.tt.Click("Message")
		h.frame()
		h.tt.Command("paste")
		h.frame()
		v := h.a.views[h.a.Route().SessionID]
		return v != nil && v.composer.textSig.Peek() != ""
	})
	v := h.a.views[h.a.Route().SessionID]
	if got := v.composer.textSig.Peek(); got != want {
		t.Fatalf("the Session's text is %q, want %q", got, want)
	}
	if imgs := v.composer.imagesSig.Peek(); len(imgs) != 0 {
		t.Fatalf("the Session attached %d images from a directory", len(imgs))
	}
}
