// Package kit holds the Client's controls as retained MyGo 1.0 elements: the
// shadcn Button variants, Base UI menus, selects, dialogs and switches, the
// spinner and pulse animations, setting rows, and reactive subscription bridges
// for Store/Host state.
package kit

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/icons"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// Shared base layouts so BaseStyle preserves ButtonBase's row alignment.
var (
	btnRowCenter = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer))
	btnRowStart  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.NoShrink(true), s.Cursor(s.CursorPointer))
	btnRowSpace  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true), s.Cursor(s.CursorPointer))
)

// Appearance is the user-chosen visual configuration of a Kit.
type Appearance struct {
	Theme   theme.Name
	Font    theme.FontChoice
	Size    theme.TextSize
	Density theme.Density
	Zoom    float64
	Phone   bool
}

func normalizeAppearance(a Appearance) Appearance {
	if a.Zoom <= 0 {
		a.Zoom = 1
	}
	if a.Density == "" {
		a.Density = theme.DensityComfortable
	}
	return a
}

// Kit is what the controls draw with: the tokens of the theme shown, the font
// families chosen, text-size/density metrics, and an internal reactive
// Appearance signal updated by Apply.
type Kit struct {
	T    *theme.Tokens
	Sans string
	Mono string
	// Rem is the Client's rem in DIPs: 16 at the default text size.
	Rem float32
	// Compact is Settings → Density's Compact: smaller text and controls.
	Compact bool
	// Phone is the Phone App's screen: pickers open as sheets from the
	// bottom, not popovers a pointer aims at.
	Phone bool

	state *ui.Signal[Appearance]
}

// New makes the kit of a theme, font choice, text size and zoom.
func New(name theme.Name, font theme.FontChoice, size theme.TextSize, zoom float64) *Kit {
	return NewAppearance(Appearance{Theme: name, Font: font, Size: size, Zoom: zoom})
}

// NewAppearance makes a Kit from a full Appearance configuration.
func NewAppearance(a Appearance) *Kit {
	a = normalizeAppearance(a)
	sans, mono := theme.Families(a.Font)
	return &Kit{
		T:       theme.Of(a.Theme),
		Sans:    sans,
		Mono:    mono,
		Rem:     16 * a.Size.Scale() * float32(a.Zoom),
		Compact: a.Density == theme.DensityCompact,
		Phone:   a.Phone,
		state:   ui.NewSignal(a),
	}
}

// Apply updates k's fields and notifies any reactive bindings observing k.
func (k *Kit) Apply(a Appearance) {
	a = normalizeAppearance(a)
	sans, mono := theme.Families(a.Font)
	k.T, k.Sans, k.Mono = theme.Of(a.Theme), sans, mono
	k.Rem = 16 * a.Size.Scale() * float32(a.Zoom)
	k.Compact = a.Density == theme.DensityCompact
	k.Phone = a.Phone
	if k.state != nil {
		k.state.Set(a)
	}
}

// Appearance reads k's Appearance reactively (for bindings, Watch, or ui.DynamicOn).
func (k *Kit) Appearance() Appearance {
	if k.state != nil {
		return k.state.Get()
	}
	d := theme.DensityComfortable
	if k.Compact {
		d = theme.DensityCompact
	}
	var name theme.Name
	if k.T != nil {
		name = k.T.Name
	}
	return Appearance{Theme: name, Density: d, Zoom: float64(k.Rem) / 16, Phone: k.Phone}
}

// Track subscribes the active reactive scope to changes applied via k.Apply.
func (k *Kit) Track() {
	if k.state != nil {
		_ = k.state.Get()
	}
}

// Tokens reads k's current *theme.Tokens reactively.
func (k *Kit) Tokens() *theme.Tokens { k.Track(); return k.T }

// Px scales a CSS length of the default text size, in px, to this kit's text size.
func (k *Kit) Px(px float32) float32 { return px * k.Rem / 16 }

// Dense is compact when k.Compact is set, comfortable otherwise.
func (k *Kit) Dense(compact, comfortable float32) float32 {
	if k.Compact {
		return compact
	}
	return comfortable
}

// Scale returns a reactive getter scaling px by k's current Rem.
func (k *Kit) Scale(px float32) func() float32 { return func() float32 { k.Track(); return k.Px(px) } }

// DensePx returns a reactive getter scaling k.Dense(compact, comfortable) by k's Rem.
func (k *Kit) DensePx(compact, comfortable float32) func() float32 {
	return func() float32 { k.Track(); return k.Px(k.Dense(compact, comfortable)) }
}

// Color returns a reactive color getter picking from k's current Tokens.
func (k *Kit) Color(pick func(*theme.Tokens) s.Color) func() s.Color {
	return func() s.Color { return pick(k.Tokens()) }
}

// Style returns a s.Dynamic attribute that recomputes whenever k.Apply runs.
func (k *Kit) Style(fn func(*Kit) s.Attr) s.Attr {
	return s.Dynamic(func() s.Attr { k.Track(); return fn(k) })
}

// UITheme is the MyGo theme the window starts from so built-in widgets fit in.
func (k *Kit) UITheme(base *ui.Theme) *ui.Theme {
	t := k.T.UITheme(base)
	t.Radius = k.Px(8)
	t.FontSize = k.Px(k.Dense(13, 14))
	t.Font = k.Sans
	return t
}

// MenuTheme returns the ui.Theme for popover menus drawn in the window.
func (k *Kit) MenuTheme(base *ui.Theme) *ui.Theme {
	t := k.T.MenuTheme(base, k.Px(6))
	t.FontSize = k.Px(k.Dense(13, 14))
	t.Font = k.Sans
	return t
}

// BindTheme keeps the current window's ui.Theme synchronized with k's
// Appearance on mount and on every subsequent k.Apply call.
func (k *Kit) BindTheme() {
	c := ui.Current()
	if k.state == nil {
		c.SetTheme(k.UITheme(ui.Untrack(func() *ui.Theme { return c.Theme() })))
		return
	}
	ui.Watch(k.Appearance, func(_, _ Appearance) { c.SetTheme(k.UITheme(c.Theme())) })
}

// Icon is a Lucide icon of size DIPs in a color (zero color inherits TextColor).
func (k *Kit) Icon(name string, size float32, color s.Color) ui.Element {
	return icons.ViewStroked(name, 2, k.Px(size), color)
}

// IconStroke is Icon with another stroke width (lucide's strokeWidth).
func (k *Kit) IconStroke(name string, stroke, size float32, color s.Color) ui.Element {
	return icons.ViewStroked(name, stroke, k.Px(size), color)
}

// DynamicIcon is Icon whose icon name updates reactively without remounting.
func (k *Kit) DynamicIcon(name func() string, size float32, color s.Color) ui.Element {
	return icons.Dynamic(name, k.Px(size), color)
}

// TextStyle returns FontSize and FixedLineHeight attributes (lh 0 => size*1.5).
func (k *Kit) TextStyle(size, lh float32) s.Attr {
	if lh == 0 {
		lh = size * 1.5
	}
	return s.Of(s.FontSize(k.Px(size)), s.FixedLineHeight(k.Px(lh)))
}

// Text is text at a CSS size and line height (both px).
func (k *Kit) Text(text string, size, lh float32) ui.Element {
	return ui.Text(text).BaseStyle(k.TextStyle(size, lh))
}

// TextOf is a generic reactive Text accepting any ui.StringValue.
func TextOf[V ui.StringValue](k *Kit, text V, size, lh float32) ui.Element {
	return ui.Text(text).BaseStyle(k.TextStyle(size, lh))
}

// Variant is a shadcn Button variant.
type Variant uint8

const (
	Primary Variant = iota
	Outline
	Secondary
	Ghost
	Destructive
)

func (k *Kit) buttonStyle(v Variant, size float32, square bool, radius, fontSize float32) s.Attr {
	t := k.T
	dim := s.PaddingX(k.Px(11))
	if square {
		dim = s.Width(k.Px(size))
	}
	var look s.Attr
	switch v {
	case Primary:
		look = s.Of(s.Background(t.Primary), s.TextColor(t.PrimaryForeground), s.Hover(s.Background(t.Primary.Alpha(0.9))))
	case Outline:
		look = s.Of(s.Background(s.Transparent), theme.Border(t.Border), s.TextColor(t.Foreground), s.Hover(s.Background(t.Muted)))
	case Secondary:
		look = s.Of(s.Background(t.Secondary), s.TextColor(t.SecondaryForeground), s.Hover(s.Background(t.Secondary.Alpha(0.8))))
	case Ghost:
		hoverBg := t.Muted
		if t.Dark {
			hoverBg = hoverBg.Alpha(0.5)
		}
		look = s.Of(s.Background(s.Transparent), s.Hover(s.Background(hoverBg), s.TextColor(t.Foreground)))
	case Destructive:
		a := float32(0.1)
		if t.Dark {
			a = 0.2
		}
		look = s.Of(s.Background(t.Destructive.Alpha(a)), s.TextColor(t.Destructive), s.Hover(s.Background(t.Destructive.Alpha(a+0.1))))
	}
	return s.Of(btnRowCenter, s.Height(k.Px(size)), dim, s.Radius(radius), s.Gap(k.Px(6)), s.FontSize(fontSize), s.FontWeight(s.Medium), look)
}

// Button is a shadcn Button: rounded-lg (8px), medium weight, row layout.
func (k *Kit) Button(v Variant, size float32, square bool, label string) ui.Element {
	return ui.ButtonBase().Label(label).BaseStyle(k.buttonStyle(v, size, square, k.Px(8), k.Px(k.Dense(13, 14))))
}

// IconButton is a ghost icon button, muted until hovered.
func (k *Kit) IconButton(icon, label string, size float32) ui.Element {
	iconSize := float32(16)
	if size <= 24 {
		iconSize = 12
	}
	b := ui.ButtonBase().Label(label).BaseStyle(
		k.buttonStyle(Ghost, size, true, k.Px(8), k.Px(k.Dense(13, 14))),
		s.TextColor(k.T.MutedForeground),
	)
	b.Children(func() { k.Icon(icon, iconSize, s.Color{}) })
	return b
}

// Badge is a compact rounded pill label in bg and fg.
func (k *Kit) Badge(label string, bg, fg s.Color) ui.Element {
	return ui.Text(label).BaseStyle(
		k.TextStyle(11, 16), s.FontWeight(s.Medium), s.Padding(k.Px(1), k.Px(6)),
		s.Radius(k.Px(6)), s.Background(bg), s.TextColor(fg), s.NoWrap(true), s.NoShrink(true),
	)
}

const (
	pulseRate = 30
	arcCycle  = 800 * time.Millisecond
	arcRate   = 30
)

// Spinner is loading.dev's Arc, one open stroke turning, for work under way.
func (k *Kit) Spinner(size float32, color s.Color) ui.Element { return Arc(k.Px(size), color) }

// paceGrid snaps an animation onto the shared fps clock grid so animations
// mounted at different times coalesce into the same frame and phase.
func paceGrid(p *ui.Painter, fps float32) {
	step := int64(float32(time.Second) / fps)
	rem := p.Now().UnixNano() % step
	if rem > int64(time.Millisecond) && rem < step-int64(time.Millisecond) {
		p.RepaintAfter(time.Duration(step - rem))
		return
	}
	p.AnimationFrameRate(fps)
}

// Arc is loading.dev's Arc, size DIPs high, synchronized to the clock.
func Arc(size float32, color s.Color) ui.Element {
	e := ui.Box().BaseStyle(s.Width(size), s.Height(size), s.NoShrink(true)).Role(ui.RoleProgress).Range(0, 1, -1.0)
	var path ui.Path
	return e.Draw(func(p *ui.Painter, r ui.Rect) {
		dim := min(r.W, r.H)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		angle := float32(0)
		if !p.ReduceMotion() {
			at := p.Now().UnixNano() % int64(arcCycle)
			angle = 360 * float32(at) / float32(arcCycle)
			paceGrid(p, arcRate)
		}
		path.Reset().Circle(cx, cy, 2*dim*10/24).Trim(0, 1.8/(2*math.Pi))
		p.Transform(ui.Scaling(0.5, 0.5).Then(ui.Rotation(angle)).Around(cx, cy), func() {
			p.StrokePath(&path, 2*dim*2.5/24, color)
		})
	})
}

// Pulse paints e's box, rounded by radius, in a 2 s wave (1 at rest, 0 mid-cycle).
func Pulse(e ui.Element, radius float32, color func(wave float32) s.Color) ui.Element {
	return e.Draw(func(p *ui.Painter, r ui.Rect) {
		if p.ReduceMotion() {
			p.Fill(r, color(1), radius)
			return
		}
		paceGrid(p, pulseRate)
		x := float32(p.Now().UnixMilli()%2000) / 1000
		if x > 1 {
			x = 2 - x
		}
		p.Fill(r, color(1-x), radius)
	})
}

// PulseDot is a Dot whose color pulses as Pulse's does.
func PulseDot(size float32, color func(wave float32) s.Color) ui.Element {
	return Pulse(ui.Box().BaseStyle(s.Width(size), s.Height(size), s.NoShrink(true)), size/2, color)
}

// Dot is a filled circle, as a status or unread mark.
func Dot(size float32, color s.Color) ui.Element {
	return ui.Box().BaseStyle(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(color), s.NoShrink(true))
}
