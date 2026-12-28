package sessionview

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// mdImageEntry is one image load shared by every view showing its URL.
// A failed load is removed from Markdown.images so a later render, such
// as reopening the Session, tries again; it is never polled.
type mdImageEntry struct {
	done chan struct{}
	bm   *ui.Bitmap
	err  error
}

var errNotBitmapImage = errors.New("image is not a bitmap")

// loadBitmap returns the bitmap of url, sharing an in-flight or finished
// load between the views showing the same URL. The caller runs off the
// UI thread. Failures are not cached, so a file written later can load
// when the view is made again.
func (m *Markdown) loadBitmap(url string) (*ui.Bitmap, error) {
	if v, ok := m.images.Load(url); ok {
		e := v.(*mdImageEntry)
		<-e.done
		return e.bm, e.err
	}
	e := &mdImageEntry{done: make(chan struct{})}
	if actual, loaded := m.images.LoadOrStore(url, e); loaded {
		e = actual.(*mdImageEntry)
		<-e.done
		return e.bm, e.err
	}
	bm, err := m.loadBitmapOnce(url)
	e.bm, e.err = bm, err
	if err != nil {
		m.images.CompareAndDelete(url, e)
	}
	close(e.done)
	return bm, err
}

func (m *Markdown) loadBitmapOnce(url string) (bm *ui.Bitmap, err error) {
	defer func() {
		if r := recover(); r != nil {
			bm = nil
			err = fmt.Errorf("image load panicked: %v", r)
		}
	}()
	src, err := m.Load(url)
	if err != nil {
		return nil, err
	}
	b, ok := src.(*ui.Bitmap)
	if !ok || b == nil {
		return nil, errNotBitmapImage
	}
	return b, nil
}

// imageURLSupported reports whether Droi tries to load url. Remote http,
// data and blob URLs are left as their description by design, as before.
func imageURLSupported(url string) bool {
	trimmed := strings.TrimSpace(url)
	if attachments.LocalImagePath(trimmed) != "" {
		return true
	}
	return strings.HasPrefix(trimmed, "document://")
}

// imageLoadFailureText is the muted line under a failed image.
func imageLoadFailureText(alt string) string {
	alt = strings.TrimSpace(alt)
	if alt == "" {
		return l10n.L("Couldn't load image")
	}
	return l10n.L("Couldn't load image: %s", alt)
}

type imageSourceLine struct {
	start, end int
}

// splitStandaloneImageLines turns a top-level paragraph line that holds
// only images into an image paragraph of its own, even when the text
// around it has no blank lines. MyGo then draws it as the same image
// paragraph as a reply that already put blank lines around it. Fenced
// code, inline code, tables, quotes and lists are left untouched.
func splitStandaloneImageLines(src string, ext parser.Extensions) string {
	if !strings.Contains(src, "![") {
		return src
	}
	if ext == 0 {
		ext = parser.Default
	}
	doc := parser.New(ext)
	doc.Set(src)
	var ranges []imageSourceLine
	for i := 1; i < doc.Len(); i = doc.Block(i).Next {
		b := doc.Block(i)
		if b.Kind != parser.Paragraph || b.Parent != 0 {
			continue
		}
		in := doc.Inlines(i)
		if imagesOnly(in) {
			continue
		}
		var line []parser.Inline
		flush := func() {
			if len(line) == 0 {
				return
			}
			if r, ok := standaloneImageLine(src, line); ok {
				ranges = append(ranges, r)
			}
			line = line[:0]
		}
		for k := 0; k < len(in); k = in[k].Next {
			n := in[k]
			if n.Kind == parser.SoftBreak || n.Kind == parser.LineBreak {
				flush()
				continue
			}
			line = append(line, n)
		}
		flush()
	}
	if len(ranges) == 0 {
		return src
	}
	standalone := make(map[int]bool, len(ranges))
	for _, r := range ranges {
		standalone[r.start] = true
	}
	var out strings.Builder
	out.Grow(len(src) + len(ranges)*2)
	pos := 0
	for pos < len(src) {
		lineStart := pos
		lineEnd := len(src)
		hasNL := false
		if nl := strings.IndexByte(src[pos:], '\n'); nl >= 0 {
			lineEnd = pos + nl
			hasNL = true
		}
		if standalone[lineStart] {
			if out.Len() > 0 {
				cur := out.String()
				if !strings.HasSuffix(cur, "\n\n") {
					if strings.HasSuffix(cur, "\n") {
						out.WriteByte('\n')
					} else {
						out.WriteString("\n\n")
					}
				}
			}
			out.WriteString(src[lineStart:lineEnd])
			out.WriteString("\n\n")
		} else {
			out.WriteString(src[lineStart:lineEnd])
			if hasNL {
				out.WriteByte('\n')
			}
		}
		if !hasNL {
			break
		}
		pos = lineEnd + 1
	}
	return out.String()
}

func standaloneImageLine(src string, nodes []parser.Inline) (imageSourceLine, bool) {
	images := make([]parser.Inline, 0, len(nodes))
	for _, n := range nodes {
		switch n.Kind {
		case parser.Image:
			if n.Start < 0 || n.End > len(src) || strings.ContainsAny(src[n.Start:n.End], "\r\n") {
				return imageSourceLine{}, false
			}
			images = append(images, n)
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return imageSourceLine{}, false
			}
		default:
			return imageSourceLine{}, false
		}
	}
	if len(images) == 0 {
		return imageSourceLine{}, false
	}
	first, last := images[0], images[len(images)-1]
	lineStart := strings.LastIndexByte(src[:first.Start], '\n') + 1
	lineEnd := len(src)
	if i := strings.IndexByte(src[last.End:], '\n'); i >= 0 {
		lineEnd = last.End + i
	}
	pos := lineStart
	for _, img := range images {
		if img.Start < pos || img.End > lineEnd || strings.TrimSpace(src[pos:img.Start]) != "" {
			return imageSourceLine{}, false
		}
		pos = img.End
	}
	if strings.TrimSpace(src[pos:lineEnd]) != "" {
		return imageSourceLine{}, false
	}
	return imageSourceLine{start: lineStart, end: lineEnd}, true
}
