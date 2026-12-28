package app

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
)

func writeTestPNG(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAttachFilesAddsDirectoryPathToText(t *testing.T) {
	dir := t.TempDir()
	text := ""
	var images []attachments.Image
	if err := attachFiles(&text, &images, []string{dir}, false); err != nil {
		t.Fatalf("attachFiles(dir): %v", err)
	}
	if want := dir + " "; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if len(images) != 0 {
		t.Errorf("images = %d, want 0", len(images))
	}
}

func TestAttachFilesQuotesDirectoryPathWithSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My Folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "check "
	var images []attachments.Image
	if err := attachFiles(&text, &images, []string{dir}, false); err != nil {
		t.Fatalf("attachFiles(dir with spaces): %v", err)
	}
	want := "check " + strconv.Quote(dir) + " "
	if text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if len(images) != 0 {
		t.Errorf("images = %d, want 0", len(images))
	}
}

func TestAttachFilesKeepsImagesAndDirectoryPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "资料 Folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pngPath := writeTestPNG(t)
	text := ""
	var images []attachments.Image
	if err := attachFiles(&text, &images, []string{dir, pngPath}, false); err != nil {
		t.Fatalf("attachFiles(dir + image): %v", err)
	}
	if len(images) != 1 || images[0].Name != "shot.png" {
		t.Fatalf("images = %+v, want the PNG", images)
	}
	if want := strconv.Quote(dir) + " "; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
}

func TestAttachFilesRefusesDirectoryOnRemoteComputer(t *testing.T) {
	dir := t.TempDir()
	text := "keep"
	var images []attachments.Image
	err := attachFiles(&text, &images, []string{dir}, true)
	if err == nil {
		t.Fatal("attachFiles(dir, picturesOnly=true) succeeded, want remote picture refusal")
	}
	if text != "keep" {
		t.Errorf("text = %q, want unchanged %q", text, "keep")
	}
	if len(images) != 0 {
		t.Errorf("images = %d, want 0", len(images))
	}
}

func TestDroppingDirectoryAddsItsPathToBothComposers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My Folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := transfer.FileData(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarnessWith(t, sessionsScenario(), "", nil)
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	r, ok := h.tt.Find("Message")
	if !ok {
		t.Fatal("no composer on the New session page")
	}
	if op := h.tt.DropData(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, data, transfer.Copy); op == transfer.None {
		t.Fatal("the New session composer did not take the dropped directory")
	}
	h.frame()
	if want := strconv.Quote(dir) + " "; h.a.newPage.textSig.Peek() != want {
		t.Fatalf("the New session page text = %q, want %q", h.a.newPage.textSig.Peek(), want)
	}

	h.openSession("Fix the login race")
	// MyGo beta.17 refuses drops on a disabled element, and the composer
	// stays disabled until the Session has loaded.
	h.until("the Session", func() bool { return h.hasText("regression test") })
	r, _ = h.tt.Find("Message")
	if op := h.tt.DropData(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, data, transfer.Copy); op == transfer.None {
		t.Fatal("the Session composer did not take the dropped directory")
	}
	h.frame()
	v := h.a.views[h.a.Route().SessionID]
	if want := strconv.Quote(dir) + " "; v.composer.textSig.Peek() != want {
		t.Fatalf("the Session text = %q, want %q", v.composer.textSig.Peek(), want)
	}
	if len(v.composer.imagesSig.Peek()) != 0 {
		t.Fatalf("a dropped directory attached %d images", len(v.composer.imagesSig.Peek()))
	}
}

func TestDroppingAnImageFileAddsItOnceToBothComposers(t *testing.T) {
	pngPath := writeTestPNG(t)
	raw, err := os.ReadFile(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	files, err := transfer.FileData(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	// A drop can offer both the file and an image representation; the file
	// list wins so the picture is attached once.
	data := transfer.New(append(files.Items(), transfer.NewItem(transfer.Bytes(transfer.PNG, raw)))...)
	h := newHarnessWith(t, sessionsScenario(), "", nil)
	h.until("the Session list", func() bool { return h.hasText("Fix the login race") })
	h.click("New session")
	h.until("the start button", func() bool { _, ok := h.tt.Find("Start session"); return ok })
	r, ok := h.tt.Find("Message")
	if !ok {
		t.Fatal("no composer on the New session page")
	}
	if op := h.tt.DropData(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, data, transfer.Copy); op == transfer.None {
		t.Fatal("the New session composer did not take the dropped image")
	}
	h.frame()
	if imgs := h.a.newPage.imagesSig.Peek(); len(imgs) != 1 || imgs[0].Name != "shot.png" {
		t.Fatalf("New session page images = %+v, want one shot.png", imgs)
	}
	if h.a.newPage.errSig.Peek() != "" {
		t.Fatalf("New session page error = %q", h.a.newPage.errSig.Peek())
	}

	h.openSession("Fix the login race")
	h.until("the Session", func() bool { return h.hasText("regression test") })
	r, _ = h.tt.Find("Message")
	if op := h.tt.DropData(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, data, transfer.Copy); op == transfer.None {
		t.Fatal("the Session composer did not take the dropped image")
	}
	h.frame()
	v := h.a.views[h.a.Route().SessionID]
	if imgs := v.composer.imagesSig.Peek(); len(imgs) != 1 || imgs[0].Name != "shot.png" {
		t.Fatalf("Session composer images = %+v, want one shot.png", imgs)
	}
	if v.Err() != "" {
		t.Fatalf("Session composer error = %q", v.Err())
	}
}
