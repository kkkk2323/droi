// Package icons holds the Lucide icons the native Client uses, as embedded SVG
// files written by scripts/gen-icons.mjs, along with retained MyGo 1.0 icon
// element helpers.
package icons

import (
	"bytes"
	"embed"
	"fmt"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed svg/*.svg
var files embed.FS

type key struct {
	name   string
	stroke float32
}

var (
	mu    sync.Mutex
	cache = map[key]*ui.SVG{}
	added = map[string][]byte{}
)

// Register adds an icon of another app's own under name, an SVG drawn as
// Lucide's are: a 24×24 viewBox, stroke="currentColor" and
// stroke-width="2". A name Droi has keeps Droi's icon.
func Register(name string, svg []byte) {
	mu.Lock()
	defer mu.Unlock()
	added[name] = svg
	for k := range cache {
		if k.name == name {
			delete(cache, k)
		}
	}
}

func source(name string) ([]byte, error) {
	b, err := files.ReadFile("svg/" + name + ".svg")
	if err != nil {
		if a, ok := added[name]; ok {
			return a, nil
		}
	}
	return b, err
}

// Get returns the icon of a Lucide file name, such as "panel-left". It
// panics on a name that has no file: icons are part of the program.
func Get(name string) *ui.SVG { return Stroked(name, 2) }

// Stroked returns the icon drawn with another stroke width, as lucide-react's
// strokeWidth prop does.
func Stroked(name string, width float32) *ui.SVG {
	mu.Lock()
	defer mu.Unlock()
	k := key{name, width}
	if svg, ok := cache[k]; ok {
		return svg
	}
	b, err := source(name)
	if err != nil {
		panic("icons: no " + name)
	}
	if width != 2 {
		b = bytes.Replace(b, []byte(`stroke-width="2"`), fmt.Appendf(nil, `stroke-width="%g"`, width), 1)
	}
	svg := ui.MustParseSVG(b)
	cache[k] = svg
	return svg
}

// View returns a retained MyGo icon element of size DIPs in color.
// When color is unset (zero style.Color), the icon inherits TextColor from its
// parent so declarative hover/focus styles recolor it without bindings.
func View(name string, size float32, color s.Color) ui.Element {
	return ViewStroked(name, 2, size, color)
}

// ViewStroked returns a retained MyGo icon element with a custom stroke width.
func ViewStroked(name string, stroke, size float32, color s.Color) ui.Element {
	return styleIcon(ui.Icon(Stroked(name, stroke)), size, color)
}

// Dynamic returns a retained MyGo icon element whose icon name follows name
// reactively without remounting.
func Dynamic(name func() string, size float32, color s.Color) ui.Element {
	return DynamicStroked(name, 2, size, color)
}

// DynamicStroked is Dynamic with a custom stroke width.
func DynamicStroked(name func() string, stroke, size float32, color s.Color) ui.Element {
	return styleIcon(ui.Icon(func() *ui.SVG {
		n := name()
		if n == "" {
			return nil
		}
		return Stroked(n, stroke)
	}), size, color)
}

func styleIcon(el ui.Element, size float32, color s.Color) ui.Element {
	if color.IsSet() {
		return el.BaseStyle(s.Width(size), s.Height(size), s.NoShrink(true), s.TextColor(color))
	}
	return el.BaseStyle(s.Width(size), s.Height(size), s.NoShrink(true))
}
