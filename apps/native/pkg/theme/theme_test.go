package theme

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestUIThemeResolvesPaletteForAllThreeThemes(t *testing.T) {
	for _, name := range Names {
		tok := Of(name)
		ut := tok.UITheme(nil)
		if ut.Dark != tok.Dark {
			t.Errorf("%s: Dark=%v want %v", name, ut.Dark, tok.Dark)
		}
		if got := ut.Resolve(s.Palette.Surface); got != tok.Background {
			t.Errorf("%s: Palette.Surface=%v want %v", name, got, tok.Background)
		}
		if got := ut.Resolve(s.Palette.Text); got != tok.Foreground {
			t.Errorf("%s: Palette.Text=%v want %v", name, got, tok.Foreground)
		}
		if got := ut.Resolve(s.Palette.Background); got != tok.Sidebar {
			t.Errorf("%s: Palette.Background=%v want %v", name, got, tok.Sidebar)
		}
		if got := ut.Resolve(s.Palette.Danger); got != tok.Destructive {
			t.Errorf("%s: Palette.Danger=%v want %v", name, got, tok.Destructive)
		}
		highlight := tok.Accent.Over(tok.Popover)
		if highlight.A != 255 {
			t.Errorf("%s: opaque MenuHighlight alpha = %d, want 255", name, highlight.A)
		}
		if got := ut.Resolve(s.Palette.MenuHighlight); got != highlight {
			t.Errorf("%s: Palette.MenuHighlight=%v want %v", name, got, highlight)
		}
		if got := ut.Resolve(s.Palette.MenuHighlightText); got != tok.AccentForeground {
			t.Errorf("%s: Palette.MenuHighlightText=%v want %v", name, got, tok.AccentForeground)
		}
		mt := tok.MenuTheme(ut, 6)
		if got := mt.Resolve(s.Palette.Background); got != tok.Popover {
			t.Errorf("%s: MenuTheme Background=%v want %v", name, got, tok.Popover)
		}
		if got := mt.Resolve(s.Palette.Accent); got != tok.Accent {
			t.Errorf("%s: MenuTheme Accent=%v want %v", name, got, tok.Accent)
		}
		if got := mt.Resolve(s.Palette.MenuHighlight); got != highlight {
			t.Errorf("%s: MenuTheme MenuHighlight=%v want %v", name, got, highlight)
		}
		if got := mt.Resolve(s.Palette.MenuHighlightText); got != tok.AccentForeground {
			t.Errorf("%s: MenuTheme MenuHighlightText=%v want %v", name, got, tok.AccentForeground)
		}
	}
}

func TestMenuHighlightKeepsTextAndDestructiveItemsLegible(t *testing.T) {
	for _, name := range Names {
		tok := Of(name)
		for label, th := range map[string]*ui.Theme{
			"window": tok.UITheme(nil),
			"menu":   tok.MenuTheme(tok.UITheme(nil), 6),
		} {
			highlight := th.Resolve(s.Palette.MenuHighlight)
			text := th.Resolve(s.Palette.MenuHighlightText)
			base := th.Resolve(s.Palette.Background)
			if label == "window" {
				base = tok.Popover
			}
			if highlight.A != 255 {
				t.Errorf("%s %s: MenuHighlight is translucent (alpha %d)", name, label, highlight.A)
			}
			// MyGo's legibleOn compares the resolved colors directly, without
			// compositing alpha (ui/menu.go). Mirror that exact choice.
			if got := contrastRatio(text, highlight); got < 4.5 {
				t.Errorf("%s %s: highlighted text contrast %.2f < 4.5", name, label, got)
			}
			danger := th.Resolve(s.Palette.Danger)
			chosen := danger
			if contrastRatio(danger, highlight) < math.Min(4.5, contrastRatio(text, highlight)) {
				chosen = text
			}
			if got := contrastRatio(chosen, highlight); got < 4.5 {
				t.Errorf("%s %s: destructive item contrast on highlight %.2f < 4.5", name, label, got)
			}
			if got := contrastRatio(danger, base); got < 3 {
				t.Errorf("%s %s: destructive item contrast on menu %.2f < 3", name, label, got)
			}
		}
	}
}

func contrastRatio(a, b s.Color) float64 {
	lum := func(c s.Color) float64 {
		lin := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	x, y := lum(a)+0.05, lum(b)+0.05
	if x < y {
		x, y = y, x
	}
	return x / y
}

func TestAdaptiveFollowsLightAndDarkThemes(t *testing.T) {
	lt := Of(Light).UITheme(nil)
	dt := Of(Dark).UITheme(nil)
	if got := lt.Resolve(Adaptive.Tint); got != Of(Light).Tint {
		t.Errorf("light Tint=%v want %v", got, Of(Light).Tint)
	}
	if got := dt.Resolve(Adaptive.Tint); got != Of(Dark).Tint {
		t.Errorf("dark Tint=%v want %v", got, Of(Dark).Tint)
	}
	if got := lt.Resolve(Adaptive.Popover); got != Of(Light).Popover {
		t.Errorf("light Popover=%v want %v", got, Of(Light).Popover)
	}
	if got := dt.Resolve(Adaptive.Popover); got != Of(Dark).Popover {
		t.Errorf("dark Popover=%v want %v", got, Of(Dark).Popover)
	}
	// Solarized Light+ maps through s.Palette slots.
	st := Of(SolarizedLight).UITheme(nil)
	if got := st.Resolve(Adaptive.Background); got != Of(SolarizedLight).Background {
		t.Errorf("solarized Background=%v want %v", got, Of(SolarizedLight).Background)
	}
	if got := lt.Resolve(Adaptive.ActivityRail); got != Of(Light).ActivityRail {
		t.Errorf("light ActivityRail=%v want %v", got, Of(Light).ActivityRail)
	}
	if got := dt.Resolve(Adaptive.ActivityRail); got != Of(Dark).ActivityRail {
		t.Errorf("dark ActivityRail=%v want %v", got, Of(Dark).ActivityRail)
	}
	if got := lt.Resolve(Adaptive.ActivityChipBg); got != Of(Light).ActivityChipBg {
		t.Errorf("light ActivityChipBg=%v want %v", got, Of(Light).ActivityChipBg)
	}
	if got := dt.Resolve(Adaptive.ActivityChipBg); got != Of(Dark).ActivityChipBg {
		t.Errorf("dark ActivityChipBg=%v want %v", got, Of(Dark).ActivityChipBg)
	}
	if got := lt.Resolve(Adaptive.ActivityChipBorder); got != Of(Light).ActivityChipBorder {
		t.Errorf("light ActivityChipBorder=%v want %v", got, Of(Light).ActivityChipBorder)
	}
	if got := dt.Resolve(Adaptive.ActivityChipBorder); got != Of(Dark).ActivityChipBorder {
		t.Errorf("dark ActivityChipBorder=%v want %v", got, Of(Dark).ActivityChipBorder)
	}
	for _, name := range Names {
		tok := Of(name)
		if tok.ActivityRail.A == 0 || tok.ActivityChipBg.A == 0 || tok.ActivityChipBorder.A == 0 {
			t.Errorf("%s: zero-alpha activity token (%v, %v, %v)", name, tok.ActivityRail, tok.ActivityChipBg, tok.ActivityChipBorder)
		}
	}
}

func TestParseFamiliesAndTextScale(t *testing.T) {
	if Parse("dark") != Dark || Parse("solarized-light") != SolarizedLight || Parse("unknown") != Light {
		t.Fatal("Parse returned unexpected theme name")
	}
	if sans, mono := Families(FontSystem); sans != SystemUI || mono != JetBrainsMono {
		t.Fatalf("FontSystem families = (%q, %q)", sans, mono)
	}
	if sans, mono := Families(FontGeist); sans != Geist || mono != GeistMono {
		t.Fatalf("FontGeist families = (%q, %q)", sans, mono)
	}
	if TextSize("small").Scale() >= 1 || TextSize("default").Scale() != 1 || TextSize("largest").Scale() <= 1 {
		t.Fatal("unexpected text size scale")
	}
	_ = ui.LightTheme()
}
