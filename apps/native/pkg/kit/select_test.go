package kit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func assertCleanGraph(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("store writes: %v", sw)
	}
}

// The selects' lists are menus: the keys move among the options and choose
// one, as in the system's menus.
func TestSelectsChooseWithTheKeys(t *testing.T) {
	k := New(theme.Light, "", "", 1)
	opts := []Option{{Value: "low", Label: "Low"}, {Value: "medium", Label: "Medium"}, {Value: "high", Label: "High"}}
	for name, sel := range map[string]func(value *ui.Signal[string]){
		"quiet": func(value *ui.Signal[string]) {
			k.QuietSelect("Autonomy", "shield-check", value, opts)
		},
		"quiet-icon": func(value *ui.Signal[string]) {
			k.QuietIconSelect("Autonomy", "shield-check", value, opts)
		},
		"field": func(value *ui.Signal[string]) {
			k.FieldSelect("Autonomy", value, opts)
		},
	} {
		t.Run(name, func(t *testing.T) {
			value := ui.NewSignal("low")
			tt := ui.NewTester(func() {
				k.BindTheme()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
					sel(value)
				})
			}, 320, 240)
			tt.Frame()
			assertCleanGraph(t, tt)
			target := "Autonomy"
			if name == "quiet-icon" {
				target = "Autonomy: Low"
			}
			if err := tt.Click(target); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("Medium") {
				t.Fatalf("the list did not open: %q", tt.Texts())
			}
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if got := value.Peek(); got != "medium" {
				t.Fatalf("chose %q", got)
			}
			if tt.HasText("High") {
				t.Fatalf("the list stayed open: %q", tt.Texts())
			}
			assertCleanGraph(t, tt)
		})
	}
}

func TestControlsAndMenuPopupDialog(t *testing.T) {
	k := New(theme.Light, "", "", 1)
	segVal := ui.NewSignal("a")
	onVal := ui.NewSignal(false)
	fieldVal := ui.NewSignal("")
	areaVal := ui.NewSignal("")
	menuOpen := ui.NewSignal(false)
	dialogOpen := ui.NewSignal(false)
	clickedItem := false
	submitted := false
	statusOK := ui.NewSignal(false)
	statusText := ui.NewSignal("Offline")

	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			k.SettingGroup("General", "Saved locally.",
				func() {
					k.SettingRow("Mode", "Pick a mode.", func() {
						k.Segmented("Mode", segVal, []Option{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}})
					}, nil)
				},
				func() {
					k.SettingRow("Auto", "Toggle auto.", func() {
						k.Toggle("Auto toggle", onVal)
					}, nil)
				},
			)
			k.Field(fieldVal, "API Key", "sk-...", true, false).OnSubmit(func() { submitted = true })
			k.TextArea(areaVal, "Prompt", "Ask anything", AreaStyle{
				Pad: [4]float32{6, 8, 6, 8}, Size: 13, Line: 18, MinLines: 1, MaxLines: 4, Color: k.T.Foreground,
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				k.StatusPillWith(statusOK.Get, statusText.Get)
				k.Badge("Beta", k.T.Muted, k.T.MutedForeground)
				more := k.IconButton("ellipsis", "More actions", 24).OnClick(func() { menuOpen.Set(!menuOpen.Peek()) })
				k.MenuPopup(more, menuOpen, true, "Actions", func() {
					k.MenuItem(menuOpen, "check", "Run now", func() { clickedItem = true })
				})
				k.SmallButton(Primary, "Open dialog", "plus").OnClick(func() { dialogOpen.Set(true) })
			})
			k.Dialog(dialogOpen, "Confirm", func(panel ui.Element) {
				k.Text("Are you sure?", 14, 20)
				k.SmallButton(Outline, "Close dialog", "").OnClick(func() { dialogOpen.Set(false) })
			})
		})
	}, 480, 480)
	tt.Frame()
	assertCleanGraph(t, tt)

	if err := tt.Click("Beta"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if segVal.Peek() != "b" {
		t.Fatalf("segmented value = %q, want b", segVal.Peek())
	}

	if err := tt.Click("Auto toggle"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !onVal.Peek() {
		t.Fatal("toggle did not flip on")
	}

	if err := tt.Click("API Key"); err != nil {
		t.Fatal(err)
	}
	tt.Type("secret")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fieldVal.Peek() != "secret" || !submitted {
		t.Fatalf("field value=%q submitted=%v", fieldVal.Peek(), submitted)
	}

	if err := tt.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Run now"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !clickedItem || menuOpen.Peek() {
		t.Fatalf("menu item clicked=%v open=%v", clickedItem, menuOpen.Peek())
	}

	if err := tt.Click("Open dialog"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Are you sure?") {
		t.Fatalf("dialog did not open: %q", tt.Texts())
	}
	if err := tt.Click("Close dialog"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dialogOpen.Peek() {
		t.Fatal("dialog did not close")
	}

	statusOK.Set(true)
	statusText.Set("Online")
	k.Apply(Appearance{Theme: theme.Dark, Density: theme.DensityCompact, Zoom: 1})
	tt.Frame()
	if !tt.HasText("Online") {
		t.Fatalf("reactive status pill did not update: %q", tt.Texts())
	}
	assertCleanGraph(t, tt)
}
