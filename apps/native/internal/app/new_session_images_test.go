package app

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func TestAttachingSeveralPicturesOnTheNewSessionPageKeepsEach(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, name := range []string{"a.png", "b.png"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	want := []string{"a.png", "b.png", "a.png"}
	pick := []string{paths[0], paths[1], paths[0]}
	h := newHarnessWith(t, fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{Title: "One", Cwd: "/Users/dev/acme-web"}}}, "", func(cfg *Config) {
		cfg.PickImages = func() ([]string, error) { return pick, nil }
	})
	h.until("the Session list", func() bool { return h.hasText("One") && h.a.listDoneSig.Peek() })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	h.click("Add image")
	h.until("the chosen pictures", func() bool { return len(h.a.newPage.imagesSig.Peek()) == len(want) })
	imgs := h.a.newPage.imagesSig.Peek()
	ids := map[string]bool{}
	var names, gotIDs []string
	for i, img := range imgs {
		names, gotIDs = append(names, img.Name), append(gotIDs, img.ID)
		if img.Name != want[i] {
			t.Fatalf("picture %d is %q, want %q (names %v)", i, img.Name, want[i], names)
		}
		if img.ID == "" || ids[img.ID] {
			t.Fatalf("picture %d has a duplicate or empty id (names %v, ids %v)", i, names, gotIDs)
		}
		ids[img.ID] = true
	}
}
