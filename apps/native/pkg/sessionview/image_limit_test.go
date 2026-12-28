package sessionview

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

func oversizedPNGHeader(w, h int) []byte {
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

func TestImagePixelsWithinLimitHandlesOverflow(t *testing.T) {
	if !imagePixelsWithinLimit(8192, 8192) {
		t.Fatal("8192x8192 should be within the pixel limit")
	}
	if imagePixelsWithinLimit(8192, 8193) {
		t.Fatal("8192x8193 should exceed the pixel limit")
	}
	maxInt := int(^uint(0) >> 1)
	if imagePixelsWithinLimit(maxInt, 2) {
		t.Fatal("overflowing dimensions should be rejected")
	}
	if imagePixelsWithinLimit(0, 10) || imagePixelsWithinLimit(10, -1) {
		t.Fatal("non-positive dimensions should be rejected")
	}
}

func TestDecodeImageBitmapRejectsOversizedBeforeDecode(t *testing.T) {
	data := oversizedPNGHeader(20000, 20000)
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 20000 || cfg.Height != 20000 {
		t.Fatalf("test PNG header config = %+v, %v", cfg, err)
	}
	orig := fullBitmapDecoder
	defer func() { fullBitmapDecoder = orig }()
	var calls atomic.Int32
	fullBitmapDecoder = func([]byte) (*ui.Bitmap, error) {
		calls.Add(1)
		return nil, errors.New("full decode should not run")
	}
	if _, err := DecodeImageBitmap(data); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("DecodeImageBitmap error = %v, want errImageTooLarge", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("fullBitmapDecoder called %d times for an oversized header", calls.Load())
	}
}

// A reply image loaded from a local workspace file uses the same pixel
// guard before decoding.
func TestReplyLocalOversizedImageFailsWithoutFullDecode(t *testing.T) {
	prev := l10n.Code()
	l10n.Set(string(l10n.English), "")
	defer l10n.Set(string(prev), "")

	orig := fullBitmapDecoder
	defer func() { fullBitmapDecoder = orig }()
	var calls atomic.Int32
	fullBitmapDecoder = func([]byte) (*ui.Bitmap, error) {
		calls.Add(1)
		return nil, errors.New("full decode should not run")
	}

	const path = "/Users/dev/acme-web/huge.png"
	b64 := base64.StdEncoding.EncodeToString(oversizedPNGHeader(20000, 20000))
	sc := fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{
			Title: "Huge image", Cwd: "/Users/dev/acme-web",
			Messages: []fakedaemon.Message{
				{Role: "user", Text: "Show it"},
				{Role: "assistant", Text: "![Huge](" + path + ")"},
			},
		}},
		Input: map[string]any{
			"files": map[string]any{
				path: map[string]any{"mimeType": "image/png", "base64": b64},
			},
		},
	}
	h := newHarness(t, sc)
	h.until("the oversized local image failure", func() bool {
		return h.hasText("Couldn't load image: Huge")
	})
	if calls.Load() != 0 {
		t.Fatalf("fullBitmapDecoder called %d times for an oversized local image", calls.Load())
	}
}
