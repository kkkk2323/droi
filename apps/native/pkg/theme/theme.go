// Package theme holds the design tokens the native views paint with: the
// colours of the three themes (after ADR 0025), adaptive style.Palette /
// style.LightDark tokens, reusable style.Attr helpers, and the vendored faces
// (JetBrains Mono for code and Geist for the Font setting's own choice).
package theme

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/assets"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// Name is a theme the user picks in Settings, as lib/theme.ts names them.
type Name string

const (
	Light          Name = "light"
	Dark           Name = "dark"
	SolarizedLight Name = "solarized-light"
)

var Names = []Name{Light, Dark, SolarizedLight}

var Labels = map[Name]string{Light: l10n.N("Light"), Dark: l10n.N("Dark"), SolarizedLight: "Solarized Light+"}

// Tokens are the design tokens of one theme, as MyGo style.Color values.
type Tokens struct {
	Name Name
	Dark bool

	Background, Foreground             s.Color
	Card, CardForeground               s.Color
	Popover, PopoverForeground         s.Color
	Primary, PrimaryForeground         s.Color
	Secondary, SecondaryForeground     s.Color
	Muted, MutedForeground             s.Color
	Accent, AccentForeground           s.Color
	Destructive, DestructiveForeground s.Color
	Border, Input, Ring                s.Color
	Sidebar, SidebarForeground         s.Color
	SidebarPrimary, SidebarPrimaryFg   s.Color
	SidebarAccent, SidebarAccentFg     s.Color
	SidebarBorder, SidebarRing         s.Color
	Code, CodeBg                       s.Color
	Success                            s.Color
	Attention, AttentionForeground     s.Color
	Info, InfoForeground               s.Color
	Added, AddedForeground             s.Color
	Removed, RemovedForeground         s.Color
	Highlight                          s.Color
	Selection                          s.Color
	// Tint is the one accent hue the controls that show state paint with: a
	// switch that is on, a field with the focus. Everything else stays
	// neutral, as the reference does.
	Tint s.Color
	// SegmentTrack is a segmented control's groove, a step deeper than the
	// panel so that SegmentThumb, the raised face of the choice in force,
	// stands off it; SegmentShadow lifts that face.
	SegmentTrack, SegmentThumb, SegmentShadow s.Color
	// SidebarMutedForeground is muted text inside the sidebar, which
	// Solarized Light+ sets apart from the conversation's.
	SidebarMutedForeground s.Color
	// Shadow lifts a popover, menu or dialog; ShadowSoft a floating bar;
	// ShadowFaint a small badge. Scrim dims the window behind a dialog,
	// ScrimDeep behind an enlarged image.
	Shadow, ShadowSoft, ShadowFaint s.Color
	Scrim, ScrimDeep                s.Color
	// OnFill is text and marks on a filled Tint or Destructive control, and
	// a switch's knob. ScanBackground stays white under a QR code so that a
	// phone's camera reads it in every theme.
	OnFill, ScanBackground s.Color
	// ActivityRail is the calm connecting wire and settled dot color for a
	// Script's nested activity rail; ActivityChipBg and ActivityChipBorder
	// frame inline resource chips on those rows.
	ActivityRail, ActivityChipBg, ActivityChipBorder s.Color
}

// The same in every theme.
const (
	shadowAlpha, shadowSoftAlpha, shadowFaintAlpha = 0.1, 0.08, 0.05
	scrimAlpha, scrimDeepAlpha                     = 0.3, 0.7
)

// The workbench separates a neutral navigation rail from the reading surface.
// Controls use low-alpha ink and a single blue tint for focus and state.
var light = Tokens{
	Name:                   Light,
	Background:             s.Hex("#ffffff"),
	Foreground:             s.Hex("#171717"),
	Card:                   s.Hex("#ffffff"),
	CardForeground:         s.Hex("#171717"),
	Popover:                s.Hex("#ffffff"),
	PopoverForeground:      s.Hex("#171717"),
	Primary:                s.Hex("#171717"),
	PrimaryForeground:      s.Hex("#ffffff"),
	Secondary:              s.RGBA(0, 0, 0, 0.03),
	SecondaryForeground:    s.Hex("#171717"),
	Muted:                  s.RGBA(0, 0, 0, 0.04),
	MutedForeground:        s.Hex("#636363"),
	Accent:                 s.RGBA(0, 0, 0, 0.04),
	AccentForeground:       s.Hex("#171717"),
	Destructive:            s.Hex("#ef4444"),
	DestructiveForeground:  s.Hex("#c81e1e"),
	Border:                 s.RGBA(0, 0, 0, 0.12),
	Input:                  s.RGBA(0, 0, 0, 0.15),
	Ring:                   s.Hex("#a3a3a3"),
	Sidebar:                s.Hex("#f3f3f3"),
	SidebarForeground:      s.Hex("#171717"),
	SidebarPrimary:         s.Hex("#171717"),
	SidebarPrimaryFg:       s.Hex("#ffffff"),
	SidebarAccent:          s.RGBA(0, 0, 0, 0.07),
	SidebarAccentFg:        s.Hex("#171717"),
	SidebarBorder:          s.RGBA(0, 0, 0, 0.10),
	SidebarRing:            s.Hex("#a3a3a3"),
	Code:                   s.Hex("#af2938"),
	CodeBg:                 s.RGBA(0, 0, 0, 0.055),
	Success:                s.Hex("#10b981"),
	Attention:              s.Hex("#f59e0b"),
	AttentionForeground:    s.Hex("#b45309"),
	Info:                   s.Hex("#3b82f6"),
	InfoForeground:         s.Hex("#1d4ed8"),
	Added:                  s.Hex("#00a240"),
	AddedForeground:        s.Hex("#0a7a34"),
	Removed:                s.Hex("#e02e2a"),
	RemovedForeground:      s.Hex("#b3211e"),
	Highlight:              s.RGBA(250, 204, 21, 0.35),
	Selection:              s.RGBA(0, 105, 204, 0.18),
	SidebarMutedForeground: s.Hex("#5c5c5c"),
	Tint:                   s.Hex("#0169cc"),
	SegmentTrack:           s.RGBA(0, 0, 0, 0.08),
	SegmentThumb:           s.Hex("#ffffff"),
	SegmentShadow:          s.RGBA(0, 0, 0, 0.14),
	Shadow:                 s.RGBA(0, 0, 0, shadowAlpha),
	ShadowSoft:             s.RGBA(0, 0, 0, shadowSoftAlpha),
	ShadowFaint:            s.RGBA(0, 0, 0, shadowFaintAlpha),
	Scrim:                  s.RGBA(0, 0, 0, scrimAlpha),
	ScrimDeep:              s.RGBA(0, 0, 0, scrimDeepAlpha),
	OnFill:                 s.RGBA(255, 255, 255, 1),
	ScanBackground:         s.RGBA(255, 255, 255, 1),
	ActivityRail:           s.Hex("#83c7fe"),
	ActivityChipBg:         s.RGBA(0, 0, 0, 0.048),
	ActivityChipBorder:     s.RGBA(0, 0, 0, 0.075),
}

var dark = Tokens{
	Name:                   Dark,
	Dark:                   true,
	Background:             s.Hex("#18191b"),
	Foreground:             s.Hex("#f5f5f5"),
	Card:                   s.Hex("#202124"),
	CardForeground:         s.Hex("#f5f5f5"),
	Popover:                s.Hex("#252629"),
	PopoverForeground:      s.Hex("#f5f5f5"),
	Primary:                s.Hex("#f5f5f5"),
	PrimaryForeground:      s.Hex("#171717"),
	Secondary:              s.RGBA(255, 255, 255, 0.05),
	SecondaryForeground:    s.Hex("#f5f5f5"),
	Muted:                  s.RGBA(255, 255, 255, 0.05),
	MutedForeground:        s.Hex("#9a9a9a"),
	Accent:                 s.RGBA(255, 255, 255, 0.05),
	AccentForeground:       s.Hex("#f5f5f5"),
	Destructive:            s.Hex("#f05454"),
	DestructiveForeground:  s.Hex("#f87575"),
	Border:                 s.RGBA(255, 255, 255, 0.12),
	Input:                  s.RGBA(255, 255, 255, 0.15),
	Ring:                   s.Hex("#6b6b6b"),
	Sidebar:                s.Hex("#202124"),
	SidebarForeground:      s.Hex("#f5f5f5"),
	SidebarPrimary:         s.Hex("#f5f5f5"),
	SidebarPrimaryFg:       s.Hex("#171717"),
	SidebarAccent:          s.RGBA(255, 255, 255, 0.06),
	SidebarAccentFg:        s.Hex("#ffffff"),
	SidebarBorder:          s.RGBA(255, 255, 255, 0.10),
	SidebarRing:            s.Hex("#6b6b6b"),
	Code:                   s.Hex("#fb9797"),
	CodeBg:                 s.RGBA(255, 255, 255, 0.06),
	Success:                s.Hex("#34d399"),
	Attention:              s.Hex("#fbbf24"),
	AttentionForeground:    s.Hex("#fcd34d"),
	Info:                   s.Hex("#60a5fa"),
	InfoForeground:         s.Hex("#93c5fd"),
	Added:                  s.Hex("#40c977"),
	AddedForeground:        s.Hex("#5ef0a4"),
	Removed:                s.Hex("#fa423e"),
	RemovedForeground:      s.Hex("#ff8a86"),
	Highlight:              s.RGBA(251, 191, 36, 0.22),
	Selection:              s.RGBA(51, 156, 255, 0.28),
	SidebarMutedForeground: s.Hex("#8f8f8f"),
	Tint:                   s.Hex("#339cff"),
	SegmentTrack:           s.RGBA(255, 255, 255, 0.06),
	SegmentThumb:           s.RGBA(255, 255, 255, 0.14),
	SegmentShadow:          s.RGBA(0, 0, 0, 0.35),
	Shadow:                 s.RGBA(0, 0, 0, shadowAlpha),
	ShadowSoft:             s.RGBA(0, 0, 0, shadowSoftAlpha),
	ShadowFaint:            s.RGBA(0, 0, 0, shadowFaintAlpha),
	Scrim:                  s.RGBA(0, 0, 0, scrimAlpha),
	ScrimDeep:              s.RGBA(0, 0, 0, scrimDeepAlpha),
	OnFill:                 s.RGBA(255, 255, 255, 1),
	ScanBackground:         s.RGBA(255, 255, 255, 1),
	ActivityRail:           s.RGBA(96, 165, 250, 0.50),
	ActivityChipBg:         s.RGBA(255, 255, 255, 0.07),
	ActivityChipBorder:     s.RGBA(255, 255, 255, 0.11),
}

// Solarized Light+ in the same material: the page a step brighter than its
// panels, hairlines as low-alpha ink, and the tint the palette's blue.
var solarized = Tokens{
	Name:                   SolarizedLight,
	Background:             s.Hex("#fbf7ea"),
	Foreground:             s.Hex("#4b5c62"),
	Card:                   s.Hex("#f4efe2"),
	CardForeground:         s.Hex("#4b5c62"),
	Popover:                s.Hex("#fdfaf1"),
	PopoverForeground:      s.Hex("#4b5c62"),
	Primary:                s.Hex("#5c6f76"),
	PrimaryForeground:      s.Hex("#fdfaf1"),
	Secondary:              s.RGBA(88, 110, 117, 0.06),
	SecondaryForeground:    s.Hex("#4b5c62"),
	Muted:                  s.RGBA(88, 110, 117, 0.07),
	MutedForeground:        s.Hex("#5b6e76"),
	Accent:                 s.RGBA(88, 110, 117, 0.08),
	AccentForeground:       s.Hex("#40505a"),
	Destructive:            s.Hex("#dc322f"),
	DestructiveForeground:  s.Hex("#b32d2a"),
	Border:                 s.RGBA(88, 110, 117, 0.14),
	Input:                  s.RGBA(88, 110, 117, 0.18),
	Ring:                   s.Hex("#b3a99b"),
	Sidebar:                s.Hex("#eee8d8"),
	SidebarForeground:      s.Hex("#44555c"),
	SidebarPrimary:         s.Hex("#5c6f76"),
	SidebarPrimaryFg:       s.Hex("#fdfaf1"),
	SidebarAccent:          s.RGBA(88, 110, 117, 0.09),
	SidebarAccentFg:        s.Hex("#3c4c54"),
	SidebarBorder:          s.RGBA(88, 110, 117, 0.14),
	SidebarRing:            s.Hex("#b3a99b"),
	Code:                   s.Hex("#1f7f78"),
	CodeBg:                 s.RGBA(88, 110, 117, 0.08),
	Success:                s.Hex("#859900"),
	Attention:              s.Hex("#b58900"),
	AttentionForeground:    s.Hex("#8f6a00"),
	Info:                   s.Hex("#268bd2"),
	InfoForeground:         s.Hex("#1f6fa8"),
	Added:                  s.Hex("#859900"),
	AddedForeground:        s.Hex("#6a7a00"),
	Removed:                s.Hex("#dc322f"),
	RemovedForeground:      s.Hex("#b32d2a"),
	Highlight:              s.RGBA(181, 137, 0, 0.22),
	Selection:              s.RGBA(38, 139, 210, 0.18),
	SidebarMutedForeground: s.Hex("#5b6e76"),
	Tint:                   s.Hex("#268bd2"),
	SegmentTrack:           s.RGBA(88, 110, 117, 0.12),
	SegmentThumb:           s.Hex("#fdfaf1"),
	SegmentShadow:          s.RGBA(88, 110, 117, 0.24),
	Shadow:                 s.RGBA(0, 0, 0, shadowAlpha),
	ShadowSoft:             s.RGBA(0, 0, 0, shadowSoftAlpha),
	ShadowFaint:            s.RGBA(0, 0, 0, shadowFaintAlpha),
	Scrim:                  s.RGBA(0, 0, 0, scrimAlpha),
	ScrimDeep:              s.RGBA(0, 0, 0, scrimDeepAlpha),
	OnFill:                 s.RGBA(255, 255, 255, 1),
	ScanBackground:         s.RGBA(255, 255, 255, 1),
	ActivityRail:           s.RGBA(38, 139, 210, 0.45),
	ActivityChipBg:         s.RGBA(88, 110, 117, 0.085),
	ActivityChipBorder:     s.RGBA(88, 110, 117, 0.14),
}

// Adaptive holds theme-following tokens built once from style.Palette (for
// slots mapped into ui.Theme, which follow Light, Dark, and Solarized Light+)
// and style.LightDark (for semantic slots beyond style.Palette). Package-level
// s.Of(...) styles can reference Adaptive without reactive bindings.
var Adaptive = Tokens{
	Background:             s.Palette.Surface,
	Foreground:             s.Palette.Text,
	Card:                   s.LightDark(light.Card, dark.Card),
	CardForeground:         s.Palette.Text,
	Popover:                s.LightDark(light.Popover, dark.Popover),
	PopoverForeground:      s.Palette.Text,
	Primary:                s.Palette.Accent,
	PrimaryForeground:      s.Palette.AccentText,
	Secondary:              s.LightDark(light.Secondary, dark.Secondary),
	SecondaryForeground:    s.Palette.Text,
	Muted:                  s.Palette.SurfaceHover,
	MutedForeground:        s.Palette.TextMuted,
	Accent:                 s.Palette.SurfacePressed,
	AccentForeground:       s.Palette.Text,
	Destructive:            s.Palette.Danger,
	DestructiveForeground:  s.LightDark(light.DestructiveForeground, dark.DestructiveForeground),
	Border:                 s.Palette.Border,
	Input:                  s.Palette.BorderStrong,
	Ring:                   s.LightDark(light.Ring, dark.Ring),
	Sidebar:                s.Palette.Background,
	SidebarForeground:      s.Palette.Text,
	SidebarPrimary:         s.Palette.Accent,
	SidebarPrimaryFg:       s.Palette.AccentText,
	SidebarAccent:          s.LightDark(light.SidebarAccent, dark.SidebarAccent),
	SidebarAccentFg:        s.LightDark(light.SidebarAccentFg, dark.SidebarAccentFg),
	SidebarBorder:          s.LightDark(light.SidebarBorder, dark.SidebarBorder),
	SidebarRing:            s.LightDark(light.SidebarRing, dark.SidebarRing),
	Code:                   s.LightDark(light.Code, dark.Code),
	CodeBg:                 s.LightDark(light.CodeBg, dark.CodeBg),
	Success:                s.Palette.Success,
	Attention:              s.Palette.Warning,
	AttentionForeground:    s.LightDark(light.AttentionForeground, dark.AttentionForeground),
	Info:                   s.LightDark(light.Info, dark.Info),
	InfoForeground:         s.LightDark(light.InfoForeground, dark.InfoForeground),
	Added:                  s.LightDark(light.Added, dark.Added),
	AddedForeground:        s.LightDark(light.AddedForeground, dark.AddedForeground),
	Removed:                s.LightDark(light.Removed, dark.Removed),
	RemovedForeground:      s.LightDark(light.RemovedForeground, dark.RemovedForeground),
	Highlight:              s.LightDark(light.Highlight, dark.Highlight),
	Selection:              s.Palette.Selection,
	SidebarMutedForeground: s.LightDark(light.SidebarMutedForeground, dark.SidebarMutedForeground),
	Tint:                   s.LightDark(light.Tint, dark.Tint),
	SegmentTrack:           s.LightDark(light.SegmentTrack, dark.SegmentTrack),
	SegmentThumb:           s.LightDark(light.SegmentThumb, dark.SegmentThumb),
	SegmentShadow:          s.LightDark(light.SegmentShadow, dark.SegmentShadow),
	ActivityRail:           s.LightDark(light.ActivityRail, dark.ActivityRail),
	ActivityChipBg:         s.LightDark(light.ActivityChipBg, dark.ActivityChipBg),
	ActivityChipBorder:     s.LightDark(light.ActivityChipBorder, dark.ActivityChipBorder),
	Shadow:                 light.Shadow,
	ShadowSoft:             light.ShadowSoft,
	ShadowFaint:            light.ShadowFaint,
	Scrim:                  light.Scrim,
	ScrimDeep:              light.ScrimDeep,
	OnFill:                 light.OnFill,
	ScanBackground:         light.ScanBackground,
}

// Of returns the concrete tokens of a theme; an unknown name is Light.
func Of(n Name) *Tokens {
	switch n {
	case Dark:
		return &dark
	case SolarizedLight:
		return &solarized
	}
	return &light
}

// Parse reads a stored theme name, Light for anything else.
func Parse(str string) Name {
	for _, n := range Names {
		if string(n) == str {
			return n
		}
	}
	return Light
}

// UITheme maps t onto a MyGo ui.Theme so built-in widgets and style.Palette
// resolve to Droi's colors. When base is nil it starts from ui.DarkTheme or
// ui.LightTheme.
func (t *Tokens) UITheme(base *ui.Theme) *ui.Theme {
	var out ui.Theme
	switch {
	case base != nil:
		out = *base
	case t.Dark:
		out = *ui.DarkTheme()
	default:
		out = *ui.LightTheme()
	}
	out.Dark = t.Dark
	out.Background = t.Sidebar
	out.Text = t.Foreground
	out.TextMuted = t.MutedForeground
	out.Border = t.Border
	out.BorderStrong = t.Input
	out.Surface = t.Background
	out.SurfaceHover = t.Muted
	out.SurfacePressed = t.Accent
	out.Accent = t.Primary
	out.AccentHover = t.Primary.Alpha(0.8)
	out.AccentPressed = t.Primary
	out.AccentText = t.PrimaryForeground
	// Drawn menus, selects and comboboxes highlight with the subtle Accent
	// token, as popover menus already do, not with Primary's solid fill.
	// MyGo compares contrast against the highlight without compositing its
	// alpha, so the highlight is flattened over the popover it is drawn on.
	out.MenuHighlight = t.Accent.Over(t.Popover)
	out.MenuHighlightText = t.AccentForeground
	out.Danger = t.Destructive
	out.Success = t.Success
	out.Warning = t.Attention
	out.Selection = t.Selection
	out.Focus = t.Ring.Alpha(0.5)
	out.Inverse = t.Foreground
	out.InverseText = t.Background
	out.Scrollbar = t.Foreground.Alpha(0.2)
	out.ScrollbarWidth = 6
	return &out
}

// MenuTheme returns a ui.Theme for popover menus drawn in the window: Popover
// surface and subtle Accent highlight instead of Primary's high-contrast fill.
func (t *Tokens) MenuTheme(base *ui.Theme, radius float32) *ui.Theme {
	out := t.UITheme(base)
	out.Background = t.Popover
	out.Surface = t.Popover
	out.Text = t.PopoverForeground
	out.TextMuted = t.MutedForeground
	out.Accent = t.Accent
	out.AccentHover = t.Accent
	out.AccentPressed = t.Accent
	out.AccentText = t.AccentForeground
	out.MenuHighlight = t.Accent.Over(t.Popover)
	out.MenuHighlightText = t.AccentForeground
	if radius > 0 {
		out.Radius = radius
	}
	return out
}

// PlotPalette returns the series colors of a reply chart, harmonious with
// the theme: its tint, success, attention and destructive colors, then two
// hues chosen for the theme's background.
func PlotPalette(t *Tokens) []s.Color {
	if t == nil {
		t = Of(Light)
	}
	switch t.Name {
	case SolarizedLight:
		return []s.Color{t.Tint, t.Success, t.Attention, t.Destructive, s.Hex("#6c71c4"), s.Hex("#2aa198")}
	case Dark:
		return []s.Color{t.Tint, t.Success, t.Attention, t.Destructive, s.Hex("#a78bfa"), s.Hex("#22d3ee")}
	default:
		return []s.Color{t.Tint, t.Success, t.Attention, t.Destructive, s.Hex("#7c3aed"), s.Hex("#0891b2")}
	}
}

// Border returns a 1-DIP solid border attribute in color c.
func Border(c s.Color) s.Attr {
	return s.Of(s.BorderWidth(1), s.BorderColor(c))
}

// Surface returns a rounded bordered surface attribute.
func Surface(bg, border s.Color, radius float32) s.Attr {
	return s.Of(s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Radius(radius))
}

// Hairline returns a 1-DIP horizontal divider attribute.
func Hairline(c s.Color) s.Attr {
	return s.Of(s.Height(1), s.NoShrink(true), s.Background(c))
}

// VHairline returns a 1-DIP vertical divider attribute that stretches across a row.
func VHairline(c s.Color) s.Attr {
	return s.Of(s.Width(1), s.NoShrink(true), s.AlignSelf(s.Stretch), s.Background(c))
}

// Font families. The interface face is the system's own (SF Pro on macOS,
// Segoe UI on Windows), as the reference app uses; the code face is the
// vendored JetBrains Mono.
const (
	// SystemUI is the system's interface font, as CSS's system-ui: the
	// text stack resolves it to SF Pro on macOS and Segoe UI on Windows.
	SystemUI = "system-ui"
	// JetBrainsMono is the vendored code face, also for a field that is mono.
	JetBrainsMono = "JetBrains Mono"
	// Geist and GeistMono are still vendored, for the Font setting's choice.
	Geist     = "Geist"
	GeistMono = "Geist Mono"
)

var fontsOnce sync.Once

// RegisterFonts registers the vendored faces, once: JetBrains Mono, and the
// Geist pair the Font setting can still pick.
func RegisterFonts() {
	fontsOnce.Do(func() {
		if err := ui.RegisterFont(assets.JetBrainsMonoVariable, JetBrainsMono); err != nil {
			panic(err)
		}
		if err := ui.RegisterFont(assets.GeistVariable, Geist); err != nil {
			panic(err)
		}
		if err := ui.RegisterFont(assets.GeistMonoVariable, GeistMono); err != nil {
			panic(err)
		}
	})
}

// FontChoice is Settings → Font: the system's interface font, the default,
// or the vendored Geist pair.
type FontChoice string

const (
	// FontSystem is the reference's own: the system's interface font with
	// JetBrains Mono for code.
	FontSystem FontChoice = "system"
	FontGeist  FontChoice = "geist"
)

// Families returns the sans and mono families of a font choice. SystemUI is
// the text stack's own system font, as CSS's system-ui is.
func Families(f FontChoice) (sans, mono string) {
	if f == FontGeist {
		return Geist, GeistMono
	}
	return SystemUI, JetBrainsMono
}

// Density is Settings → Density. Comfortable, the default, keeps the text
// and control sizes Droi had before ADR 0025; Compact keeps the smaller
// ones that ADR brought in, to fit more on the screen.
type Density string

const (
	DensityComfortable Density = "comfortable"
	DensityCompact     Density = "compact"
)

// TextSize is Settings → Text size, which scales every rem.
type TextSize string

var TextSizes = []TextSize{"small", "default", "large", "largest"}

var TextSizeLabels = map[TextSize]string{"small": l10n.N("Small"), "default": l10n.N("Default"), "large": l10n.N("Large"), "largest": l10n.N("Largest")}

// Scale is how much a text size scales the Client's rem, relative to 16px.
func (ts TextSize) Scale() float32 {
	switch ts {
	case "small":
		return 0.90625
	case "large":
		return 1.09375
	case "largest":
		return 1.1875
	}
	return 1
}
