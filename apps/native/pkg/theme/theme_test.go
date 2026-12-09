package theme

import (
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
		mt := tok.MenuTheme(ut, 6)
		if got := mt.Resolve(s.Palette.Background); got != tok.Popover {
			t.Errorf("%s: MenuTheme Background=%v want %v", name, got, tok.Popover)
		}
		if got := mt.Resolve(s.Palette.Accent); got != tok.Accent {
			t.Errorf("%s: MenuTheme Accent=%v want %v", name, got, tok.Accent)
		}
	}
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
