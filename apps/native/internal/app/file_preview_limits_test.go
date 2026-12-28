package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
)

func oversizedPreviewPNGHeader(w, h int) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	writeU32 := func(v uint32) {
		var x [4]byte
		binary.BigEndian.PutUint32(x[:], v)
		b.Write(x[:])
	}
	chunk := func(typ string, data []byte) {
		writeU32(uint32(len(data)))
		b.WriteString(typ)
		b.Write(data)
		crc := crc32.NewIEEE()
		crc.Write([]byte(typ))
		crc.Write(data)
		writeU32(crc.Sum32())
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8
	ihdr[9] = 6
	chunk("IHDR", ihdr)
	chunk("IEND", nil)
	return b.Bytes()
}

func TestOpeningOversizedImageDocumentLinkShowsErrorWithoutFullDecode(t *testing.T) {
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")
	b64 := base64.StdEncoding.EncodeToString(oversizedPreviewPNGHeader(20000, 20000))
	for _, c := range []struct {
		lang, msg string
	}{
		{"en", "Failed to load image"},
		{"zh-Hans", "图片加载失败"},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Cleanup(func() { l10n.Set("", "") })
			orig := decodeWorkstreamImage
			var calls atomic.Int32
			decodeWorkstreamImage = func(data []byte) (*ui.Bitmap, error) {
				calls.Add(1)
				return orig(data)
			}
			defer func() { decodeWorkstreamImage = orig }()
			fake := &fakeWorkstreams{
				list: []gateway.Workstream{paymentWorkstream()},
				sharedData: map[string]gateway.SharedFileContent{
					"evidence/huge.png": {Path: "evidence/huge.png", Content: b64, Encoding: "base64"},
				},
			}
			h := workstreamsHarnessOf(t, filePreviewScenario("See [Huge](document://evidence/huge.png)."), fake, func(cfg *Config) {
				prefs.Language.Set(cfg.Prefs, c.lang)
			})
			openFilePreviewLink(t, h, "Huge")
			h.until("the oversized image error", func() bool { return h.hasText(c.msg) })
			if calls.Load() != 1 {
				t.Fatalf("decodeWorkstreamImage called %d times, want 1", calls.Load())
			}
			texts := strings.Join(h.tt.Texts(), "\n")
			if strings.Contains(texts, b64[:24]) || strings.Contains(texts, "iVBORw0KGgo") {
				t.Fatalf("base64 leaked into the preview: %q", texts)
			}
			if _, ok := h.tt.AccessByRole(ui.RoleImage, "huge.png"); ok {
				t.Fatal("an oversized image showed an image element")
			}
		})
	}
}

func TestWorkstreamDocumentImageOversizedShowsFailureWithoutFullDecode(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	b64 := base64.StdEncoding.EncodeToString(oversizedPreviewPNGHeader(20000, 20000))
	orig := decodeWorkstreamImage
	var calls atomic.Int32
	decodeWorkstreamImage = func(data []byte) (*ui.Bitmap, error) {
		calls.Add(1)
		return orig(data)
	}
	defer func() { decodeWorkstreamImage = orig }()
	sc := filePreviewScenario("**Huge image**\n![Huge](document://evidence/huge.png)")
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/huge.png": {Path: "evidence/huge.png", Content: b64, Encoding: "base64"},
		},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.until("the oversized document image failure", func() bool {
		return h.hasText("Couldn't load image: Huge")
	})
	if calls.Load() != 1 {
		t.Fatalf("decodeWorkstreamImage called %d times, want 1", calls.Load())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Huge"); ok {
		t.Fatal("an oversized document image became enlargeable")
	}
}

func TestWorkstreamDocumentImageReadsSharedFileOnce(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	sc := filePreviewScenario("**Checkout**\n![Checkout screen](document://evidence/checkout.png)")
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/checkout.png": {Path: "evidence/checkout.png", Content: pngB64, Encoding: "base64"},
		},
	}
	h := workstreamsHarnessOf(t, sc, fake, nil)
	h.openOrchestrator()
	h.until("the document image", func() bool {
		_, ok := h.tt.AccessByRole(ui.RoleButton, "Checkout screen")
		return ok
	})
	if n := fake.readCount("evidence/checkout.png"); n != 1 {
		t.Fatalf("document image read %d times, want 1", n)
	}
}

func TestLoadWorkstreamImageWithBytesRejectsBeforeReading(t *testing.T) {
	raw := []byte("not an image")
	b64 := base64.StdEncoding.EncodeToString(raw)
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/shot.png": {Path: "evidence/shot.png", Content: b64, Encoding: "base64"},
			"plan.md":           {Path: "plan.md", Content: "# Plan", Encoding: "utf8"},
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("x"), fake, nil)
	h.until("the Workstream loaded", func() bool { return h.a.workstreamIDForSession("orch-1") != "" })
	// A corrupt image returns the decode error after one read.
	if _, _, _, err := h.a.loadWorkstreamImageWithBytes("orch-1", "document://evidence/shot.png"); err == nil {
		t.Fatal("corrupt document image decoded")
	}
	if n := fake.readCount("evidence/shot.png"); n != 1 {
		t.Fatalf("corrupt document image read %d times, want 1", n)
	}
	// Non-images and traversal never read the Shared Folder.
	if _, _, _, err := h.a.loadWorkstreamImageWithBytes("orch-1", "document://plan.md"); err == nil {
		t.Fatal("non-image document accepted")
	}
	if _, _, _, err := h.a.loadWorkstreamImageWithBytes("orch-1", "document://../secret.png"); err == nil {
		t.Fatal("traversal document image accepted")
	}
	if n := fake.readCount("plan.md"); n != 0 {
		t.Fatalf("non-image document read %d times, want 0", n)
	}
	if n := fake.readCount("../secret.png"); n != 0 {
		t.Fatalf("traversal document image read %d times, want 0", n)
	}
}

func TestLoadWorkstreamImageWithBytesReturnsImageBytesAndName(t *testing.T) {
	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	raw, err := base64.StdEncoding.DecodeString(pngB64)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"evidence/checkout.png": {Path: "evidence/checkout.png", Content: pngB64, Encoding: "base64"},
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("x"), fake, nil)
	h.until("the Workstream loaded", func() bool { return h.a.workstreamIDForSession("orch-1") != "" })
	src, data, name, err := h.a.loadWorkstreamImageWithBytes("orch-1", "document://evidence/checkout.png")
	if err != nil || src == nil {
		t.Fatalf("loadWorkstreamImageWithBytes: src=%v err=%v", src, err)
	}
	if name != "checkout.png" {
		t.Fatalf("name = %q, want checkout.png", name)
	}
	if !bytes.Equal(data, raw) {
		t.Fatalf("data = %d bytes, want original %d bytes", len(data), len(raw))
	}
	if n := fake.readCount("evidence/checkout.png"); n != 1 {
		t.Fatalf("document image read %d times, want 1", n)
	}
}

func TestOpeningHostSizeLimitedFileShowsUnpreviewableWithLocalOpen(t *testing.T) {
	prev := l10n.Code()
	defer l10n.Set(string(prev), "")
	for _, c := range []struct {
		name, lang, rel, label, msg, button string
	}{
		{"video en", "en", "evidence/big.mp4", "Big video", "This file can't be previewed", "Open with default app"},
		{"pdf zh", "zh-Hans", "evidence/big.pdf", "Big PDF", "无法预览此文件", "用默认应用打开"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Cleanup(func() { l10n.Set("", "") })
			dir := t.TempDir()
			w := paymentWorkstream()
			w.SharedFolder = dir
			path := filepath.Join(dir, filepath.FromSlash(c.rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("placeholder"), 0o600); err != nil {
				t.Fatal(err)
			}
			fake := &fakeWorkstreams{
				list: []gateway.Workstream{w},
				readErrs: map[string]error{
					c.rel: &gateway.RefusedRequest{Reason: c.rel + " exceeds 15728640 bytes."},
				},
			}
			opened := make(chan string, 1)
			h := workstreamsHarnessOf(t, filePreviewScenario("See ["+c.label+"]("+documentLink(c.rel)+")."), fake, func(cfg *Config) {
				cfg.OpenPath = func(p string) error { opened <- p; return nil }
				prefs.Language.Set(cfg.Prefs, c.lang)
			})
			openFilePreviewLink(t, h, c.label)
			h.until("the unpreviewable message", func() bool { return h.hasText(c.msg) })
			texts := strings.Join(h.tt.Texts(), "\n")
			if strings.Contains(texts, "Could not read file") || strings.Contains(texts, "exceeds") || strings.Contains(texts, "15728640") {
				t.Fatalf("large file showed a read error: %q", texts)
			}
			h.click(c.button)
			select {
			case got := <-opened:
				if got != path {
					t.Fatalf("OpenPath(%q), want %q", got, path)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for OpenPath(%q)", path)
			}
		})
	}
}

func documentLink(rel string) string {
	return "document://" + rel
}

func TestPDFMagicTextIsNotPreviewedAsText(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")
	raw := "%PDF-1.7\n1 0 obj\n"
	for _, file := range []gateway.SharedFileContent{
		{Path: "notes/raw.txt", Content: raw, Encoding: "utf8"},
		{Path: "notes/raw-b64.txt", Content: base64.StdEncoding.EncodeToString([]byte(raw)), Encoding: "base64"},
	} {
		if text, ok := sharedFileText(file); ok || text != "" {
			t.Fatalf("sharedFileText(%+v) = %q, %v; want binary", file, text, ok)
		}
	}
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		sharedData: map[string]gateway.SharedFileContent{
			"notes/raw.txt": {Path: "notes/raw.txt", Content: raw, Encoding: "utf8"},
		},
	}
	h := workstreamsHarnessOf(t, filePreviewScenario("See [Raw](document://notes/raw.txt)."), fake, nil)
	openFilePreviewLink(t, h, "Raw")
	h.until("the PDF magic unpreviewable state", func() bool {
		return h.hasText("This file can't be previewed")
	})
	texts := strings.Join(h.tt.Texts(), "\n")
	if strings.Contains(texts, "%PDF-1.7") || strings.Contains(texts, "1 0 obj") {
		t.Fatalf("PDF source showed as text: %q", texts)
	}
}
