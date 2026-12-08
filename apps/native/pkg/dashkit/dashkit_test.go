package dashkit

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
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

func TestLookDrawsAStripAChartAndASegmentedControl(t *testing.T) {
	theme.RegisterFonts()
	k := kit.New(theme.Light, "", "", 1)
	selected := ui.NewSignal(0)
	changed := false
	dropOpen := ui.NewSignal(false)
	dropVal := ui.NewSignal("all")
	ringRatio := ui.NewSignal(0.65)
	pushed := false

	tt := ui.NewTester(func() {
		u := New(k)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12), s.Padding(16)).Children(func() {
			u.SectionHead("OVERVIEW", "Last 24h", func() {
				u.Info("About overview", "Summary metrics", 12)
				u.Badge(Badge{Label: "Healthy", Tone: ToneGreen}, false)
				u.ToolButton(IconRefresh, "Refresh icon", "Refresh", nil)
				u.TextButton("Details", nil)
			})
			u.MetricStrip([]MetricView{
				{Title: "Requests", Value: "42", Note: "All succeeded", Tone: TonePrimary},
				{Title: "Errors", Value: "3", Sub: "7%", Tone: ToneDanger},
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				u.Meter(62, ToneAccent, 6, 50).Label("Quota")
				u.MeterWith(func() float64 { return ringRatio.Get() * 100 }, func() Tone { return ToneGreen }, 6, nil)
			})
			u.Tables(func() {
				u.Hairline()
			})
			u.Chart(ChartView{
				Label: "Last 2 days", Limit: 10, Top: 12, Scale: 1, First: "5/1", Last: "Today",
				Bars: []ChartBar{{Value: 4, Help: "5/1: 4"}, {Value: 11, Today: true, Over: true, Help: "Today: 11"}},
			}, 120)
			ui.Row().Style(s.Gap(8)).Children(func() {
				u.Segmented(selected, []string{"Day", "Week"}, "Period", "", false, func(int) {
					changed = true
				})
				u.Dropdown(dropOpen, "Filter", dropVal, []Option{
					{Value: "all", Label: "All keys"},
					{Value: "active", Label: "Active only"},
				})
				u.PushButton("Refresh now", "", true, func() { pushed = true })
				u.Ring(24, 3, ringRatio, ToneAccent)
			})
		})
	}, 640, 520)
	tt.Frame()
	assertCleanGraph(t, tt)

	for _, want := range []string{"Requests", "42", "All succeeded", "Errors", "7%", "Last 2 days", "5/1: 4", "Today: 11", "Today"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Week"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !changed || selected.Peek() != 1 {
		t.Errorf("segmented: changed %v, selected %d", changed, selected.Peek())
	}

	if err := tt.Click("Filter"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Active only"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dropVal.Peek() != "active" || dropOpen.Peek() {
		t.Errorf("dropdown: val=%q open=%v", dropVal.Peek(), dropOpen.Peek())
	}

	if err := tt.Click("Refresh now"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !pushed {
		t.Error("push button click did not fire")
	}

	ringRatio.Set(0.9)
	tt.Frame()
	assertCleanGraph(t, tt)
}

func TestAdaptivePaletteFollowsDarkModeWithoutRebuilding(t *testing.T) {
	k := kit.New(theme.Light, "", "", 1)
	builds := 0
	tt := ui.NewTester(func() {
		builds++
		u := New(k)
		u.Card().Style(s.Width(80), s.Height(40), s.Padding(8)).Children(func() {
			u.Text("Usage", 12).Style(s.TextColor(u.P.Text))
		})
	}, 100, 100)
	tt.Frame()
	assertCleanGraph(t, tt)
	if ui.LightTheme().Resolve(Adaptive.Card) != Light.Card {
		t.Fatalf("light Card = %v want %v", ui.LightTheme().Resolve(Adaptive.Card), Light.Card)
	}
	if ui.DarkTheme().Resolve(Adaptive.Card) != Dark.Card {
		t.Fatalf("dark Card = %v want %v", ui.DarkTheme().Resolve(Adaptive.Card), Dark.Card)
	}
	lightPix := bytes.Clone(tt.Image().Pix)
	tt.SetDark(true)
	tt.Frame()
	if builds != 1 {
		t.Fatalf("view rebuilt %d times on dark mode switch, want 1", builds)
	}
	if bytes.Equal(lightPix, tt.Image().Pix) {
		t.Error("adaptive card pixels did not change when switching to dark mode")
	}
	assertCleanGraph(t, tt)
}

func TestTrendChartAndHeatMapRenderCleanly(t *testing.T) {
	k := kit.New(theme.Light, "", "", 1)
	var rows [2]HeatRow
	rows[0] = HeatRow{Label: "Mon"}
	rows[1] = HeatRow{Label: "Tue"}
	for h := range 24 {
		rows[0].Cells[h] = HeatCell{Level: h % 5, Title: "Mon", Value: "10", Help: "Mon hour"}
		rows[1].Cells[h] = HeatCell{Level: (h + 2) % 5, Title: "Tue", Value: "5", Help: "Tue hour"}
	}
	tt := ui.NewTester(func() {
		u := New(k)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(12)).Children(func() {
			u.TrendChart(TrendView{
				Label: "Daily spend", Stacked: true, Top: 10, Legend: []string{"claude", "Other"},
				Bars: []TrendBar{
					{Parts: []float64{4, 2}, Label: "5/1", Title: "May 1", Total: "6", Help: "May 1: 6"},
					{Parts: []float64{6, 1}, Label: "5/2", Title: "May 2", Total: "7", Help: "May 2: 7", Current: true},
				},
			}, 100)
			u.Legend([]string{"claude", "Other"})
			u.HeatMap(HeatView{Label: "Hourly activity", Note: "Last 2 days", Rows: rows[:]})
		})
	}, 500, 360)
	tt.Frame()
	assertCleanGraph(t, tt)
	if !tt.HasText("claude") || !tt.HasText("Mon") || !tt.HasText("Tue") {
		t.Fatalf("missing expected chart texts: %q", tt.Texts())
	}
	// Hovering over the TrendChart and HeatMap activates tooltips without graph issues.
	tt.MoveTo(ui.Point{X: 120, Y: 60})
	tt.Frame()
	tt.MoveTo(ui.Point{X: 120, Y: 200})
	tt.Frame()
	assertCleanGraph(t, tt)
}
