package sessionview

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// FileDragStart starts a native drag of promised files from the host
// window, as mygo.StartFileDrag does. Nil leaves pictures click-only.
type FileDragStart func(ctx context.Context, files []transfer.FilePromise, options mygo.FileDragOptions) error

const imageDragThreshold = 4

var (
	errImageUnavailable = errors.New("image unavailable")
	errImageTooLarge    = errors.New("image exceeds the pixel limit")
)

// imageDragFile is one picture offered as a promised file. Its bytes are
// written only when the destination asks for them.
type imageDragFile struct {
	name string
	img  transcript.Image
	raw  []byte
}

func (f *imageDragFile) format() (format string, err error) {
	defer func() {
		if recover() != nil {
			format, err = "", errImageUnavailable
		}
	}()
	var r io.Reader
	if len(f.raw) > 0 {
		r = bytes.NewReader(f.raw)
	} else {
		if f.img.Data == "" {
			return "", errImageUnavailable
		}
		r = base64.NewDecoder(base64.StdEncoding, strings.NewReader(f.img.Data))
	}
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > imageDecodeMaxPixels {
		return "", errImageTooLarge
	}
	return format, nil
}

func (f *imageDragFile) prepare() (transfer.FilePromise, error) {
	if f == nil {
		return transfer.FilePromise{}, errImageUnavailable
	}
	format, err := f.format()
	if err != nil {
		return transfer.FilePromise{}, err
	}
	name := exportImageName(f.name, imageFormatExtension(format))
	var size int64
	var open func() io.Reader
	if len(f.raw) > 0 {
		data := f.raw
		size = int64(len(data))
		open = func() io.Reader { return bytes.NewReader(data) }
	} else {
		data := f.img.Data
		open = func() io.Reader {
			return base64.NewDecoder(base64.StdEncoding, strings.NewReader(data))
		}
	}
	return transfer.FilePromise{
		Name: name,
		Size: size,
		Write: func(ctx context.Context, w io.Writer) error {
			return writeImageStream(ctx, w, open())
		},
	}, nil
}

func writeImageStream(ctx context.Context, w io.Writer, r io.Reader) error {
	if ctx == nil {
		ctx = context.Background()
	}
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// decodeImageWithinPixelLimit decodes an image for display after checking
// its declared dimensions against the shared pixel limit.
func decodeImageWithinPixelLimit(data []byte) (bm *ui.Bitmap, err error) {
	defer func() {
		if recover() != nil {
			bm, err = nil, errImageUnavailable
		}
	}()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > imageDecodeMaxPixels {
		return nil, errImageTooLarge
	}
	return ui.DecodeBitmap(data)
}

func imageFormatExtension(format string) string {
	f := strings.ToLower(strings.TrimSpace(format))
	switch f {
	case "jpeg", "jpg":
		return "jpg"
	case "png", "gif", "bmp", "webp":
		return f
	}
	var b strings.Builder
	for _, r := range f {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "img"
	}
	return b.String()
}

func imageNameFromPath(p string) string {
	s := strings.TrimSpace(p)
	s = strings.ReplaceAll(s, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if decoded, err := url.PathUnescape(s); err == nil {
		s = decoded
	}
	return s
}

func imageNameFromURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if u, err := url.Parse(s); err == nil && u.Path != "" {
		base := u.Path
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		if base != "" {
			return base
		}
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if decoded, err := url.PathUnescape(s); err == nil {
		s = decoded
	}
	return s
}

func exportImageName(original, ext string) string {
	s := strings.ToValidUTF8(original, "")
	s = strings.ReplaceAll(s, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, "."); i > 0 {
		s = s[:i]
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			continue
		}
		b.WriteRune(r)
	}
	stem := strings.Trim(b.String(), " .")
	if stem == "" {
		stem = "droi-image"
	}
	if windowsReservedName(stem) {
		stem = "_" + stem
	}
	if rs := []rune(stem); len(rs) > 120 {
		stem = strings.TrimRight(string(rs[:120]), " .")
		if stem == "" {
			stem = "droi-image"
		}
	}
	if ext == "" {
		ext = "img"
	}
	return stem + "." + ext
}

func windowsReservedName(stem string) bool {
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

func callImageName(call *transcript.ToolCall) string {
	if call == nil {
		return ""
	}
	for _, key := range []string{"file_path", "path", "filePath"} {
		if s, ok := call.Input[key].(string); ok && strings.TrimSpace(s) != "" {
			return imageNameFromPath(s)
		}
	}
	return ""
}

type imageDragGesture struct {
	key           string
	pressed       bool
	started       bool
	failed        bool
	suppressClick bool
	start         ui.Point
}

type imageDragController struct {
	start   FileDragStart
	ctx     context.Context
	gesture imageDragGesture
}

func (c *imageDragController) attach(el ui.Element, key string, source func() *imageDragFile, click func()) ui.Element {
	if c == nil || c.start == nil || source == nil {
		if click != nil {
			el.OnClick(click)
		}
		return el
	}
	el.OnClick(func() {
		if c.gesture.suppressClick && c.gesture.key == key {
			c.gesture.suppressClick = false
			return
		}
		if click != nil {
			click()
		}
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		c.pointer(key, source, ev)
	})
	return el
}

func (c *imageDragController) pointer(key string, source func() *imageDragFile, ev ui.PointerEvent) {
	if c == nil || c.start == nil || source == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 || ev.Pointer == ui.PointerTouch {
			return
		}
		c.gesture = imageDragGesture{key: key, pressed: true, start: ev.Window}
	case ui.PointerMove:
		g := &c.gesture
		if g.key != key || !g.pressed || g.started || g.failed || ev.Button != 0 {
			return
		}
		dx, dy := ev.Window.X-g.start.X, ev.Window.Y-g.start.Y
		if dx*dx+dy*dy < imageDragThreshold*imageDragThreshold {
			return
		}
		g.suppressClick = true
		file, err := source().prepare()
		if err != nil {
			g.failed = true
			return
		}
		ctx := c.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		dragCtx, cancel := context.WithCancel(ctx)
		err = c.start(dragCtx, []transfer.FilePromise{file}, mygo.FileDragOptions{
			OnRelease: cancel,
		})
		if err != nil {
			cancel()
			g.failed = true
			return
		}
		g.started = true
	case ui.PointerRelease:
		if c.gesture.key == key {
			c.gesture.pressed = false
		}
	case ui.PointerCancel:
		if c.gesture.key == key {
			c.gesture.pressed = false
			// A real drag cancels the pointer and never sends a click, so the
			// next click on this picture must not be swallowed.
			c.gesture.suppressClick = false
		}
	}
}

func (m *Markdown) rememberImageDrag(url, name string, data []byte) {
	if m == nil || url == "" || len(data) == 0 {
		return
	}
	m.rawImages.Store(url, &imageDragFile{name: name, raw: data})
}

func (m *Markdown) imageDragFor(url string) *imageDragFile {
	if m == nil {
		return nil
	}
	if v, ok := m.rawImages.Load(url); ok {
		if f, _ := v.(*imageDragFile); f != nil {
			return f
		}
	}
	return nil
}
