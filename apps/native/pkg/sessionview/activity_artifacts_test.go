package sessionview

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func artifactTestFixture(prefix string, n int) *imgHeavyCheckFixture {
	palette := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 40, G: 180, B: 70, A: 255},
		{R: 50, G: 80, B: 220, A: 255},
		{R: 230, G: 185, B: 40, A: 255},
		{R: 160, G: 70, B: 200, A: 255},
	}
	colors := make([]color.RGBA, n)
	dims := make([][2]int, n)
	for i := range n {
		colors[i] = palette[i%len(palette)]
		dims[i] = [2]int{110 + i*3, 70 + i*2}
	}
	return imgHeavyBuildCheck(prefix, colors, dims)
}

func artifactTestGroup(t *testing.T, v *View, n int) *activityGroup {
	t.Helper()
	for i := range v.rowCache.rows {
		r := &v.rowCache.rows[i]
		if r.kind == rowActivitySummary && r.activity != nil && len(r.activity.artifacts) == n {
			return r.activity
		}
	}
	t.Fatalf("activity group with %d artifacts not found", n)
	return nil
}

func artifactTestButton(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("button %q not found: %q", name, tt.Texts())
	}
	return a
}

func artifactTestPicButtons(tt *ui.Tester) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, "Picture from") {
			out = append(out, a)
		}
	}
	return out
}

func artifactTestHasButton(tt *ui.Tester, name string) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, name)
	return ok
}

func artifactTestChinesePics(tt *ui.Tester) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == "来自 Script 的图片" {
			out = append(out, a)
		}
	}
	return out
}

func TestArtifactStripAtMostFiveStaysSingleRow(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("cap5", 5)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "five pictures", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 5
	})
	imgHeavyWaitUntil(t, tt, "five thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	if len(v.thumbCache) != 5 {
		t.Fatalf("thumbnail cache = %d entries, want 5", len(v.thumbCache))
	}
	buttons := artifactTestPicButtons(tt)
	if len(buttons) != 5 {
		t.Fatalf("picture buttons = %d, want 5", len(buttons))
	}
	y := buttons[0].Bounds.Y
	for i, b := range buttons {
		if b.Bounds.W != k.Px(96) || b.Bounds.H != k.Px(64) {
			t.Fatalf("picture %d bounds = %v, want 96x64", i, b.Bounds)
		}
		if b.Bounds.Y != y {
			t.Fatalf("picture %d wrapped to y=%v, want %v", i, b.Bounds.Y, y)
		}
	}
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, "more pictures") {
			t.Fatalf("five pictures unexpectedly folded: %q", a.Name)
		}
	}
}

func TestArtifactStripCapsAndDecodesLazily(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("cap12", 12)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 4 &&
			artifactTestHasButton(tt, "Show 8 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "five visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	for range 3 {
		tt.Frame()
	}
	g := artifactTestGroup(t, v, 12)
	if len(v.thumbCache) != 5 {
		t.Fatalf("thumbnail cache = %d entries, want only the 5 shown cells", len(v.thumbCache))
	}
	for i, a := range g.artifacts {
		_, cached := v.thumbCache[a.id]
		if i < len(g.artifacts)-5 && cached {
			t.Fatalf("folded picture %d (%s) was decoded", i, a.id)
		}
		if i >= len(g.artifacts)-5 && !cached {
			t.Fatalf("shown picture %d (%s) has no thumbnail entry", i, a.id)
		}
	}
	rows := imgHeavyObserveRows(tt, tt.Image())
	if len(rows) != 1 {
		t.Fatalf("observed %d rows, want 1", len(rows))
	}
	row := rows[0]
	if row.total != 12 || row.shown != 4 || row.hidden != 8 {
		t.Fatalf("row total/shown/hidden = %d/%d/%d, want 12/4/8", row.total, row.shown, row.hidden)
	}
	if row.hiddenEntryName != "Show 8 more pictures" || row.hiddenEntryRole != ui.RoleButton || !row.hiddenEntryFocus {
		t.Fatalf("hidden entry = name %q role %v focus %v", row.hiddenEntryName, row.hiddenEntryRole, row.hiddenEntryFocus)
	}
	if row.hiddenEntryBounds.W != k.Px(96) || row.hiddenEntryBounds.H != k.Px(64) {
		t.Fatalf("rest cell bounds = %v, want 96x64", row.hiddenEntryBounds)
	}
	buttons := artifactTestPicButtons(tt)
	if len(buttons) != 4 {
		t.Fatalf("clear picture buttons = %d, want 4", len(buttons))
	}
	if buttons[0].Bounds.Y != row.hiddenEntryBounds.Y {
		t.Fatalf("rest cell y=%v and pictures y=%v are not one row", row.hiddenEntryBounds.Y, buttons[0].Bounds.Y)
	}
}

func TestArtifactGalleryExpandScrollCollapse(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("gal20", 20)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 4 &&
			artifactTestHasButton(tt, "Show 16 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "five visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	g := artifactTestGroup(t, v, 20)
	expanded := v.Flag("artifacts:"+g.key, false)

	rest := artifactTestButton(t, tt, "Show 16 more pictures")
	tt.ClickAt(rest.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "expanded gallery", 5*time.Second, func() bool {
		return len(artifactTestPicButtons(tt)) == 20 && tt.HasText("Show less") && tt.HasText("20 pictures total")
	})
	if !expanded.Peek() {
		t.Fatal("expanding did not set the artifacts flag")
	}
	imgHeavyWaitUntil(t, tt, "all gallery thumbnails", 8*time.Second, func() bool {
		return asyncAllThumbsReady(v, 20) && len(v.thumbCache) == 20 && asyncQueueEmpty()
	})

	buttons := artifactTestPicButtons(tt)
	if len(buttons) != 20 {
		t.Fatalf("expanded picture buttons = %d, want 20", len(buttons))
	}
	for i, b := range buttons {
		if i < 12 && (b.Bounds.W != k.Px(96) || b.Bounds.H != k.Px(64)) {
			t.Fatalf("gallery picture %d bounds = %v, want 96x64", i, b.Bounds)
		}
		if i >= 12 && b.Bounds.W != 0 && b.Bounds.W != k.Px(96) {
			t.Fatalf("clipped gallery picture %d width = %v, want 96 or 0", i, b.Bounds.W)
		}
	}
	if buttons[0].Bounds.Y != buttons[5].Bounds.Y || buttons[6].Bounds.Y <= buttons[5].Bounds.Y {
		t.Fatalf("gallery is not six columns: row y=%v..%v next=%v",
			buttons[0].Bounds.Y, buttons[5].Bounds.Y, buttons[6].Bounds.Y)
	}
	firstCenter := ui.Point{X: buttons[0].Bounds.X + buttons[0].Bounds.W/2, Y: buttons[0].Bounds.Y + buttons[0].Bounds.H/2}
	var scroll ui.Rect
	foundScroll := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleScroll && a.Bounds.W > 0 && a.Bounds.Contains(firstCenter) {
			scroll = a.Bounds
			foundScroll = true
			break
		}
	}
	if !foundScroll {
		t.Fatal("gallery scroll container not found")
	}
	if scroll.H != k.Px(216) {
		t.Fatalf("gallery scroll height = %v DIP, want max height %v", scroll.H, k.Px(216))
	}
	if scroll.W > k.Px(640)+0.1 {
		t.Fatalf("gallery scroll width = %v, want <= %v", scroll.W, k.Px(640))
	}
	if d := buttons[0].Bounds.X - scroll.X; d < k.Px(8.9) || d > k.Px(9.1) {
		t.Fatalf("first gallery picture sits %v from scroll edge, want 8 DIP padding plus 1px border", d)
	}

	// The Show less chevron points up: the chevron-down icon is rotated 180°.
	less := artifactTestButton(t, tt, "Show less")
	frame := tt.Image()
	bg := frame.RGBAAt(0, 0)
	mid := less.Bounds.Y + less.Bounds.H/2
	top, bottom := 0, 0
	for y := less.Bounds.Y; y < less.Bounds.Y+less.Bounds.H; y++ {
		for x := less.Bounds.X + 3; x < less.Bounds.X+18; x++ {
			if frame.RGBAAt(int(x), int(y)) == bg {
				continue
			}
			if float32(y) < mid {
				top++
			} else {
				bottom++
			}
		}
	}
	if bottom <= top {
		t.Fatalf("Show less chevron pixels top=%d bottom=%d, want pointing up", top, bottom)
	}

	// The gallery scrolls internally.
	beforeY := buttons[0].Bounds.Y
	tt.Scroll(ui.Point{X: scroll.X + scroll.W - 16, Y: scroll.Y + scroll.H/2}, 0, 90)
	tt.Frame()
	afterButtons := artifactTestPicButtons(tt)
	if len(afterButtons) == 0 || afterButtons[0].Bounds.Y >= beforeY {
		t.Fatalf("gallery did not scroll: first picture y %v -> %v", beforeY, afterButtons[0].Bounds.Y)
	}

	tt.ClickAt(less.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "collapsed again", 3*time.Second, func() bool {
		return !expanded.Peek() && len(artifactTestPicButtons(tt)) == 4 &&
			artifactTestHasButton(tt, "Show 16 more pictures") && !tt.HasText("Show less")
	})
}

func TestArtifactGalleryStateSurvivesStreamingAppend(t *testing.T) {
	withLanguage(t, "en", "en-US")
	ui.TakeTurn(t)
	theme.RegisterFonts()
	k := imgHeavyKit()

	palette := []color.RGBA{{R: 220, G: 50, B: 50, A: 255}, {R: 40, G: 180, B: 70, A: 255}, {R: 50, G: 80, B: 220, A: 255}}
	arts := make([]thinkingArtifact, 9)
	for i := range arts {
		_, b64 := imgHeavyPatternJPEG(int64(300+i), 40+i, 30+i, palette[i%len(palette)])
		arts[i] = thinkingArtifact{id: fmt.Sprintf("stream-%d", i), img: transcript.Image{MediaType: "image/jpeg", Data: b64}, source: "Read"}
	}
	group := func(n int) *activityGroup {
		return &activityGroup{
			key: "think:stream", activeKnown: true, activeMs: 2000,
			artifacts: append([]thinkingArtifact(nil), arts[:n]...),
		}
	}
	rowSig := ui.NewSignalFunc(transcriptRow{kind: rowActivitySummary, key: "think:stream", activity: group(6)}, sameTranscriptRow)
	v := New("stream-artifacts", Env{Ctx: context.Background(), Kit: func() *kit.Kit { return k }})
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Background(k.T.Background), s.Font(k.Sans),
		).Children(func() {
			ui.DynamicOn(func() *activityGroup { return rowSig.Get().activity }, func(g *activityGroup) {
				if g != nil {
					v.thinkingArtifacts(k, g)
				}
			})
		})
	}, 768, 420, ui.TesterOptions{Now: imgHeavyNowFixed(), ReduceMotion: true})
	defer func() {
		tt.Close()
		v.Release()
	}()
	tt.Frame()
	if got := len(artifactTestPicButtons(tt)); got != 4 {
		t.Fatalf("collapsed picture buttons = %d, want 4", got)
	}
	if !artifactTestHasButton(tt, "Show 2 more pictures") {
		t.Fatalf("missing folded entry: %q", tt.Texts())
	}
	rest := artifactTestButton(t, tt, "Show 2 more pictures")
	tt.ClickAt(rest.Bounds.Center())
	tt.Frame()
	if got := len(artifactTestPicButtons(tt)); got != 6 {
		t.Fatalf("expanded picture buttons = %d, want 6", got)
	}
	if !artifactTestHasButton(tt, "Show less") {
		t.Fatalf("expanded gallery has no Show less: %q", tt.Texts())
	}
	flag := v.Flag("artifacts:think:stream", false)
	if !flag.Peek() {
		t.Fatal("expanding did not set the artifacts flag")
	}

	// Appending artifacts to the same streaming group keeps the gallery open.
	rowSig.Set(transcriptRow{kind: rowActivitySummary, key: "think:stream", activity: group(8)})
	tt.Frame()
	if got := len(artifactTestPicButtons(tt)); got != 8 {
		t.Fatalf("after append picture buttons = %d, want 8", got)
	}
	if !flag.Peek() || !artifactTestHasButton(tt, "Show less") || !tt.HasText("8 pictures total") {
		t.Fatalf("append reset the expanded state: flag=%v texts=%q", flag.Peek(), tt.Texts())
	}

	// Collapsing, then appending again, keeps the collapsed state.
	less := artifactTestButton(t, tt, "Show less")
	tt.ClickAt(less.Bounds.Center())
	tt.Frame()
	if flag.Peek() || !artifactTestHasButton(tt, "Show 4 more pictures") || artifactTestHasButton(tt, "Show less") {
		t.Fatalf("collapse failed: flag=%v texts=%q", flag.Peek(), tt.Texts())
	}
	if got := len(artifactTestPicButtons(tt)); got != 4 {
		t.Fatalf("collapsed picture buttons = %d, want 4", got)
	}
	rowSig.Set(transcriptRow{kind: rowActivitySummary, key: "think:stream", activity: group(9)})
	tt.Frame()
	if flag.Peek() || !artifactTestHasButton(tt, "Show 5 more pictures") || artifactTestHasButton(tt, "Show less") {
		t.Fatalf("append changed the collapsed state: flag=%v texts=%q", flag.Peek(), tt.Texts())
	}
}

func TestArtifactGalleryFlagsPrunedAndReleased(t *testing.T) {
	v := New("artifact-flags", Env{Ctx: context.Background()})
	live := &activityGroup{key: "think:live"}
	v.rowCache.rows = []transcriptRow{{kind: rowActivitySummary, key: live.key, activity: live}}
	v.Flag("artifacts:think:live", false).Set(true)
	v.Flag("artifacts:think:gone", false).Set(true)
	v.Flag("unrelated", false).Set(false)
	v.syncThinkingOpen()
	if sig := v.flags["artifacts:think:live"]; sig == nil || !sig.Peek() {
		t.Fatal("syncThinkingOpen dropped or reset a live gallery flag")
	}
	if _, ok := v.flags["artifacts:think:gone"]; ok {
		t.Fatal("syncThinkingOpen kept a pruned group's gallery flag")
	}
	v.zoomOpenSig.Set(true)
	v.zoomGallerySig.Set(zoomGallery{items: []zoomItem{{id: "a", label: "A"}, {id: "b", label: "B"}}, idx: 1})
	v.Release()
	if g := v.zoomGallerySig.Peek(); len(g.items) != 0 || g.idx != 0 || v.zoomOpenSig.Peek() {
		t.Fatalf("Release kept the Lightbox gallery: %d items idx %d open=%v", len(g.items), g.idx, v.zoomOpenSig.Peek())
	}
	for key := range v.flags {
		if strings.HasPrefix(key, "artifacts:") {
			t.Fatalf("Release kept gallery flag %q", key)
		}
	}
}

func TestArtifactLightboxSinglePictureHasNoPaging(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("single1", 1)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "single picture", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 1
	})
	imgHeavyWaitUntil(t, tt, "single thumbnail", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 1) && asyncQueueEmpty()
	})
	b := artifactTestPicButtons(tt)[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "single dialog", 3*time.Second, func() bool {
		_, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image")
		return v.Zoomed() && ok
	})
	for _, name := range []string{"Previous image", "Next image"} {
		if artifactTestHasButton(tt, name) {
			t.Fatalf("single-picture dialog shows %q", name)
		}
	}
	if tt.HasText("1 / 1") || tt.HasText("← →") {
		t.Fatalf("single-picture dialog shows paging chrome: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "single dialog closes", 2*time.Second, func() bool { return !v.Zoomed() })
}

func TestArtifactLightboxPagingAndLazyFullDecode(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("multi6", 6)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 4 &&
			artifactTestHasButton(tt, "Show 2 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	g := artifactTestGroup(t, v, 6)
	arts := g.artifacts
	if _, ok := v.thumbCache[arts[0].id]; ok {
		t.Fatal("oldest folded picture was thumbnailed before opening the gallery")
	}
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 4 {
		t.Fatalf("visible picture buttons = %d, want 4", len(buttons))
	}
	// The first visible thumbnail is artifact index 2; open it.
	release := asyncBlockDecodeWorkers(t)
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "gallery opens", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("3 / 6")
	})
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("gallery dialog not found")
	}
	prev := artifactTestButton(t, tt, "Previous image")
	next := artifactTestButton(t, tt, "Next image")
	if prev.Disabled || next.Disabled {
		t.Fatalf("middle picture paging disabled: prev=%v next=%v", prev.Disabled, next.Disabled)
	}
	job2 := v.zoomJob
	if v.zoomSrc == nil || v.zoomSrc.id != arts[2].id || job2 == nil {
		t.Fatalf("opening full decode state: src=%+v job=%v", v.zoomSrc, job2)
	}

	// Next button advances and cancels the previous full decode.
	tt.ClickAt(next.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "next picture", 3*time.Second, func() bool {
		return v.zoomGallerySig.Peek().idx == 3 && tt.HasText("4 / 6")
	})
	if !v.Zoomed() {
		t.Fatal("clicking Next closed the dialog")
	}
	if !job2.canceled.Load() || job2.gen.Load() != 0 || len(v.fullJobs) != 1 {
		t.Fatalf("switching picture left the old full decode: canceled=%v gen=%d jobs=%d",
			job2.canceled.Load(), job2.gen.Load(), len(v.fullJobs))
	}

	// ArrowLeft walks back to the oldest picture, which was never thumbnailed.
	for range 3 {
		tt.Key(0, ui.KeyLeft)
		tt.Frame()
	}
	imgHeavyWaitUntil(t, tt, "oldest picture", 3*time.Second, func() bool {
		return v.zoomGallerySig.Peek().idx == 0 && tt.HasText("1 / 6")
	})
	if !v.Zoomed() {
		t.Fatal("arrow paging closed the dialog")
	}
	if v.zoomSrc == nil || v.zoomSrc.id != arts[0].id {
		t.Fatalf("oldest picture decode source = %+v, want %s", v.zoomSrc, arts[0].id)
	}
	if st := v.zoomImgSig.Peek(); st.bm != nil {
		w, h := st.bm.Size()
		t.Fatalf("unthumbnailed picture should show a placeholder while decoding, got %vx%v", w, h)
	}
	if _, ok := v.thumbCache[arts[0].id]; ok {
		t.Fatal("opening an old picture created a thumbnail entry")
	}
	frame := tt.Image()
	pr, pg, pb, _ := frame.RGBAAt(200, 150).RGBA()
	br, bg, bb, _ := frame.RGBAAt(10, 10).RGBA()
	if (pr>>8)+(pg>>8)+(pb>>8) < 550 || (br>>8)+(bg>>8)+(bb>>8) > 450 {
		t.Fatalf("placeholder is blank or invisible: inside=%d,%d,%d scrim=%d,%d,%d",
			pr>>8, pg>>8, pb>>8, br>>8, bg>>8, bb>>8)
	}

	// First-picture boundary: Previous is disabled and does nothing.
	prev = artifactTestButton(t, tt, "Previous image")
	if !prev.Disabled {
		t.Fatal("Previous image is enabled on the first picture")
	}
	tt.ClickAt(prev.Bounds.Center())
	tt.Frame()
	if v.zoomGallerySig.Peek().idx != 0 || !v.Zoomed() {
		t.Fatalf("disabled Previous changed state: idx=%d zoomed=%v", v.zoomGallerySig.Peek().idx, v.Zoomed())
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if v.zoomGallerySig.Peek().idx != 0 {
		t.Fatalf("ArrowLeft left the first picture: idx=%d", v.zoomGallerySig.Peek().idx)
	}

	// Releasing the workers lets the old picture decode its full resolution.
	release()
	imgHeavyWaitUntil(t, tt, "oldest full decode", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if !v.zoomSettled || st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == fx.dims[0][0] && h == fx.dims[0][1]
	})
	if _, ok := v.thumbCache[arts[0].id]; ok {
		t.Fatal("full decode of an old picture created a thumbnail entry")
	}
	orig, _, err := image.Decode(bytes.NewReader(fx.raw[0]))
	if err != nil {
		t.Fatal(err)
	}
	matchedFull := false
	for _, bm := range imgHeavyCollectBitmaps(v, tt) {
		if bm.w != fx.dims[0][0] || bm.h != fx.dims[0][1] || len(bm.pix) < 4 {
			continue
		}
		ok := true
		for iy := 0; iy < 5 && ok; iy++ {
			y := (iy * (fx.dims[0][1] - 1)) / 4
			for ix := 0; ix < 5; ix++ {
				x := (ix * (fx.dims[0][0] - 1)) / 4
				off := (y*fx.dims[0][0] + x) * 4
				if off+3 >= len(bm.pix) {
					ok = false
					break
				}
				r, g, bl, _ := orig.At(x, y).RGBA()
				if d := imgHeavyColorDist(int(bm.pix[off]), int(bm.pix[off+1]), int(bm.pix[off+2]), int(r>>8), int(g>>8), int(bl>>8)); d > 16 {
					ok = false
					break
				}
			}
		}
		if ok {
			matchedFull = true
			break
		}
	}
	if !matchedFull {
		t.Fatal("oldest picture full-resolution bitmap not found or pixels differ")
	}

	// Paging right updates the picture to full resolution and reaches the end.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "second picture full decode", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if v.zoomGallerySig.Peek().idx != 1 || !v.zoomSettled || st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == fx.dims[1][0] && h == fx.dims[1][1]
	})
	for range 4 {
		tt.Key(0, ui.KeyRight)
		tt.Frame()
	}
	imgHeavyWaitUntil(t, tt, "last picture", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if v.zoomGallerySig.Peek().idx != 5 || !tt.HasText("6 / 6") || !v.zoomSettled || st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == fx.dims[5][0] && h == fx.dims[5][1]
	})
	if !v.Zoomed() {
		t.Fatal("paging closed the dialog")
	}
	next = artifactTestButton(t, tt, "Next image")
	if !next.Disabled {
		t.Fatal("Next image is enabled on the last picture")
	}
	tt.ClickAt(next.Bounds.Center())
	tt.Frame()
	if v.zoomGallerySig.Peek().idx != 5 || !v.Zoomed() {
		t.Fatalf("disabled Next changed state: idx=%d zoomed=%v", v.zoomGallerySig.Peek().idx, v.Zoomed())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if v.zoomGallerySig.Peek().idx != 5 {
		t.Fatalf("ArrowRight left the last picture: idx=%d", v.zoomGallerySig.Peek().idx)
	}
	// Enabled Previous button pages back, and ArrowRight returns to the end.
	prev = artifactTestButton(t, tt, "Previous image")
	if prev.Disabled {
		t.Fatal("Previous image is disabled on the last picture")
	}
	tt.ClickAt(prev.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Previous button pages back", 2*time.Second, func() bool {
		return v.zoomGallerySig.Peek().idx == 4 && tt.HasText("5 / 6") && v.Zoomed()
	})
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "ArrowRight returns to end", 2*time.Second, func() bool {
		return v.zoomGallerySig.Peek().idx == 5 && tt.HasText("6 / 6") && v.Zoomed()
	})

	// Clicking the counter pill or hint must not dismiss the modal.
	counter, ok := tt.Find("6 / 6")
	if !ok {
		t.Fatal("counter pill text not found")
	}
	tt.ClickAt(counter.Center())
	tt.Frame()
	if !v.Zoomed() {
		t.Fatal("clicking the counter pill closed the dialog")
	}
	hint, ok := tt.Find("← → to switch · Esc to close")
	if !ok {
		t.Fatal("keyboard hint not found")
	}
	tt.ClickAt(hint.Center())
	tt.Frame()
	if !v.Zoomed() {
		t.Fatal("clicking the keyboard hint closed the dialog")
	}

	// Clicking the backdrop closes and clears the gallery.
	tt.ClickAt(ui.Point{X: 20, Y: 20})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "backdrop closes", 2*time.Second, func() bool { return !v.Zoomed() })
	if g := v.zoomGallerySig.Peek(); len(g.items) != 0 || g.idx != 0 {
		t.Fatalf("backdrop close kept gallery state: %d items idx %d", len(g.items), g.idx)
	}

	// Reopen and close with Escape.
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 4 {
		t.Fatalf("visible pictures after close = %d, want 4", len(buttons))
	}
	b = buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "reopened gallery", 3*time.Second, func() bool { return v.Zoomed() })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Escape closes gallery", 2*time.Second, func() bool { return !v.Zoomed() })
	if g := v.zoomGallerySig.Peek(); len(g.items) != 0 || g.idx != 0 {
		t.Fatalf("Escape close kept gallery state: %d items idx %d", len(g.items), g.idx)
	}
}

func TestArtifactStripChineseControls(t *testing.T) {
	withLanguage(t, "zh-Hans", "zh-CN")
	fx := artifactTestFixture("zh6", 6)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row in Chinese", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && len(artifactTestChinesePics(tt)) == 4 &&
			artifactTestHasButton(tt, "显示另外 2 张图片")
	})
	imgHeavyWaitUntil(t, tt, "visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	rest := artifactTestButton(t, tt, "显示另外 2 张图片")
	tt.ClickAt(rest.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "expanded row in Chinese", 3*time.Second, func() bool {
		return len(artifactTestChinesePics(tt)) == 6 && artifactTestHasButton(tt, "收起") && tt.HasText("共 6 张图片")
	})
	b := artifactTestChinesePics(tt)[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Chinese Lightbox", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("1 / 6")
	})
	if !artifactTestHasButton(tt, "上一张") || !artifactTestHasButton(tt, "下一张") {
		t.Fatalf("Chinese paging buttons missing: %q", tt.Texts())
	}
	if !tt.HasText("← → 切换 · Esc 关闭") {
		t.Fatalf("Chinese keyboard hint missing: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Chinese Lightbox closes", 2*time.Second, func() bool { return !v.Zoomed() })
	less := artifactTestButton(t, tt, "收起")
	tt.ClickAt(less.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Chinese collapse", 3*time.Second, func() bool {
		return len(artifactTestChinesePics(tt)) == 4 && artifactTestHasButton(tt, "显示另外 2 张图片")
	})
}

func artifactTestStartAt(tb testing.TB, fx *imgHeavyCheckFixture, k *kit.Kit, w, h float32) (*controller.Controller, *View, *ui.Tester) {
	tb.Helper()
	ctl := controller.New(controller.Config{})
	store := ctl.Store()
	store.LoadSession(fx.id, fx.msgs, session.LoadOptions{WorkingState: protocol.DroidWorkingStateIdle})
	v := New(fx.id, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, w, h, ui.TesterOptions{Now: imgHeavyNowFixed()})
	return ctl, v, tt
}

// artifactTestContentRight is the reading column's inner right edge in a
// window w DIPs wide showing the transcript.
func artifactTestContentRight(w float32, k *kit.Kit) float32 {
	inner := w - 2*scrollGutter
	col := min(inner, k.Px(ColumnWidth))
	left := scrollGutter + (inner-col)/2
	return left + col - k.Px(24)
}

func TestArtifactStripSlotsFitFormula(t *testing.T) {
	cases := []struct {
		name             string
		avail, tile, gap float32
		want             int
	}{
		{"unmeasured", 0, 96, 8, artifactStripDefault},
		{"negative", -10, 96, 8, artifactStripDefault},
		{"zero tile", 300, 0, 8, artifactStripDefault},
		{"too narrow clamps", 40, 96, 8, 2},
		{"two exact", 200, 96, 8, 2},
		{"three below", 303, 96, 8, 2},
		{"three exact", 304, 96, 8, 3},
		{"four below", 407, 96, 8, 3},
		{"four exact", 408, 96, 8, 4},
		{"five below", 511, 96, 8, 4},
		{"five exact", 512, 96, 8, 5},
		{"wide clamps", 1400, 96, 8, artifactStripDefault},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := artifactStripSlots(c.avail, c.tile, c.gap); got != c.want {
				t.Fatalf("artifactStripSlots(%v, %v, %v) = %d, want %d", c.avail, c.tile, c.gap, got, c.want)
			}
		})
	}
}

func TestArtifactStripFitsNarrowViewports(t *testing.T) {
	withLanguage(t, "en", "en-US")
	k := imgHeavyKit()
	widths := []struct {
		w     float32
		slots int
	}{{360, 2}, {480, 3}, {720, 5}}
	for _, n := range []int{4, 5, 58} {
		for _, wc := range widths {
			t.Run(fmt.Sprintf("%d_images_%d_dip", n, int(wc.w)), func(t *testing.T) {
				fx := artifactTestFixture(fmt.Sprintf("fit%d-%d", n, int(wc.w)), n)
				ctl, v, tt := artifactTestStartAt(t, fx, k, wc.w, imgHeavyWindowH)
				defer func() {
					tt.Close()
					v.Release()
					ctl.Close()
				}()
				slots := wc.slots
				folded := n > slots
				wantPics := n
				restName := ""
				if folded {
					wantPics = slots - 1
					restName = fmt.Sprintf("Show %d more pictures", n-(slots-1))
				}
				imgHeavyWaitUntil(t, tt, "strip laid out", 5*time.Second, func() bool {
					if !tt.HasText("Synthetic check reply") || len(artifactTestPicButtons(tt)) != wantPics {
						return false
					}
					if folded {
						return artifactTestHasButton(tt, restName)
					}
					return true
				})
				for range 3 {
					tt.Frame()
				}
				right := artifactTestContentRight(wc.w, k)
				buttons := artifactTestPicButtons(tt)
				if len(buttons) != wantPics {
					t.Fatalf("picture buttons = %d, want %d", len(buttons), wantPics)
				}
				y := buttons[0].Bounds.Y
				if folded {
					rest := artifactTestButton(t, tt, restName)
					if rest.Bounds.W != k.Px(96) || rest.Bounds.H != k.Px(64) {
						t.Fatalf("+N cell bounds = %v, want 96x64", rest.Bounds)
					}
					if rest.Bounds.X+rest.Bounds.W > right+0.25 {
						t.Fatalf("+N cell right = %v, container right = %v", rest.Bounds.X+rest.Bounds.W, right)
					}
					if rest.Bounds.Y != y {
						t.Fatalf("+N cell y = %v, pictures y = %v", rest.Bounds.Y, y)
					}
					if len(buttons)+1 != slots {
						t.Fatalf("folded cells = %d, want slots %d", len(buttons)+1, slots)
					}
				} else {
					for _, a := range tt.AccessAll() {
						if strings.Contains(a.Name, "more pictures") {
							t.Fatalf("unfolded strip showed a rest cell: %q", a.Name)
						}
					}
				}
				for i, b := range buttons {
					if b.Bounds.W != k.Px(96) || b.Bounds.H != k.Px(64) {
						t.Fatalf("picture %d bounds = %v, want 96x64", i, b.Bounds)
					}
					if b.Bounds.Y != y {
						t.Fatalf("picture %d wrapped: y=%v, want %v", i, b.Bounds.Y, y)
					}
					if b.Bounds.X+b.Bounds.W > right+0.25 {
						t.Fatalf("picture %d right = %v, container right = %v", i, b.Bounds.X+b.Bounds.W, right)
					}
				}
				last := buttons[len(buttons)-1]
				if last.Bounds.W != k.Px(96) || last.Bounds.X+last.Bounds.W > right+0.25 {
					t.Fatalf("newest picture clipped: %v, container right %v", last.Bounds, right)
				}
				visible := min(n, slots)
				imgHeavyWaitUntil(t, tt, "visible thumbnails only", 10*time.Second, func() bool {
					return asyncAllThumbsReady(v, visible) && len(v.thumbCache) == visible && asyncQueueEmpty()
				})
				g := artifactTestGroup(t, v, n)
				for i, a := range g.artifacts {
					_, cached := v.thumbCache[a.id]
					if i < n-visible && cached {
						t.Fatalf("folded picture %d (%s) was decoded", i, a.id)
					}
					if i >= n-visible && !cached {
						t.Fatalf("visible picture %d (%s) has no thumbnail entry", i, a.id)
					}
				}
			})
		}
	}
}

func TestArtifactStripReflowsOnResize(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("reflow58", 58)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "wide collapsed row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && len(artifactTestPicButtons(tt)) == 4 &&
			artifactTestHasButton(tt, "Show 54 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "wide visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && len(v.thumbCache) == 5 && asyncQueueEmpty()
	})
	tt.Resize(360, imgHeavyWindowH)
	imgHeavyWaitUntil(t, tt, "narrow collapsed row", 5*time.Second, func() bool {
		return len(artifactTestPicButtons(tt)) == 1 && artifactTestHasButton(tt, "Show 57 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "narrow cache pruned to visible", 5*time.Second, func() bool {
		return len(v.thumbCache) == 2 && asyncAllThumbsReady(v, 2) && asyncQueueEmpty()
	})
	for range 2 {
		tt.Frame()
	}
	right := artifactTestContentRight(360, k)
	buttons := artifactTestPicButtons(tt)
	if len(buttons) != 1 || buttons[0].Bounds.W != k.Px(96) || buttons[0].Bounds.X+buttons[0].Bounds.W > right+0.25 {
		t.Fatalf("narrow newest picture = %v, container right %v", buttons, right)
	}
	rest := artifactTestButton(t, tt, "Show 57 more pictures")
	if rest.Bounds.X+rest.Bounds.W > right+0.25 {
		t.Fatalf("narrow +N cell right = %v, container right %v", rest.Bounds.X+rest.Bounds.W, right)
	}
	g := artifactTestGroup(t, v, 58)
	for i, a := range g.artifacts {
		_, cached := v.thumbCache[a.id]
		if i < 56 && cached {
			t.Fatalf("hidden picture %d (%s) stayed cached after narrowing", i, a.id)
		}
		if i >= 56 && !cached {
			t.Fatalf("visible picture %d (%s) missing after narrowing", i, a.id)
		}
	}
	tt.Resize(imgHeavyWindowW, imgHeavyWindowH)
	imgHeavyWaitUntil(t, tt, "wide row restored", 5*time.Second, func() bool {
		return len(artifactTestPicButtons(tt)) == 4 &&
			artifactTestHasButton(tt, "Show 54 more pictures") &&
			len(v.thumbCache) == 5 && asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
}

func TestArtifactLightboxCorruptOldPictureShowsError(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("bad6", 6)
	// Artifact 0 is folded out of the collapsed strip; corrupt its tool result
	// so its full decode fails when the Lightbox reaches it.
	fx.msgs[2] = imgHeavyCheckReplaceImage(fx, 2, "%%not-a-valid-image%%")
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && len(artifactTestPicButtons(tt)) == 4 &&
			artifactTestHasButton(tt, "Show 2 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	g := artifactTestGroup(t, v, 6)
	arts := g.artifacts
	if _, ok := v.thumbCache[arts[0].id]; ok {
		t.Fatal("corrupt folded picture was thumbnailed")
	}
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 4 {
		t.Fatalf("visible picture buttons = %d, want 4", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "gallery opens", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("3 / 6")
	})
	for range 2 {
		tt.Key(0, ui.KeyLeft)
		tt.Frame()
	}
	imgHeavyWaitUntil(t, tt, "corrupt picture shows error", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		return v.zoomGallerySig.Peek().idx == 0 && tt.HasText("1 / 6") &&
			v.zoomSettled && st.failed && st.bm == nil && v.zoomJob == nil &&
			tt.HasText("Failed to load image")
	})
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("error placeholder closed the Lightbox")
	}
	if !tt.HasText("Failed to load image") {
		t.Fatalf("error placeholder text missing: %q", tt.Texts())
	}
	prev := artifactTestButton(t, tt, "Previous image")
	next := artifactTestButton(t, tt, "Next image")
	if !prev.Disabled || next.Disabled {
		t.Fatalf("error placeholder paging buttons: prev=%v next=%v", prev.Disabled, next.Disabled)
	}
	// Paging right to a good picture clears the error and decodes it.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "good picture after error", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		return v.zoomGallerySig.Peek().idx == 1 && tt.HasText("2 / 6") &&
			!st.failed && v.zoomSettled && st.bm != nil
	})
	if tt.HasText("Failed to load image") {
		t.Fatal("error placeholder stayed after paging to a good picture")
	}
	if !v.Zoomed() {
		t.Fatal("paging cleared the Lightbox")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "error Lightbox closes", 2*time.Second, func() bool { return !v.Zoomed() })
}

func TestArtifactGalleryPendingThumbnailOpensImmediately(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("pending6", 6)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "capped row", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && len(artifactTestPicButtons(tt)) == 4 &&
			artifactTestHasButton(tt, "Show 2 more pictures")
	})
	imgHeavyWaitUntil(t, tt, "visible thumbnails", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 5) && asyncQueueEmpty()
	})
	g := artifactTestGroup(t, v, 6)
	arts := g.artifacts
	release := asyncBlockDecodeWorkers(t)
	rest := artifactTestButton(t, tt, "Show 2 more pictures")
	tt.ClickAt(rest.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "expanded gallery pending thumbnail", 3*time.Second, func() bool {
		e := v.thumbCache[arts[0].id]
		return len(artifactTestPicButtons(tt)) == 6 && tt.HasText("Show less") &&
			e != nil && e.bm == nil && e.job != nil
	})
	buttons := artifactTestPicButtons(tt)
	if len(buttons) != 6 {
		t.Fatalf("expanded picture buttons = %d, want 6", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "pending thumbnail opens gallery at once", 2*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		return v.Zoomed() && v.zoomPending == nil && tt.HasText("1 / 6") &&
			v.zoomSrc != nil && v.zoomSrc.id == arts[0].id &&
			v.zoomJob != nil && st.bm == nil && !st.failed
	})
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Enlarged image"); !ok {
		t.Fatal("Lightbox dialog did not open for a pending thumbnail")
	}
	frame := tt.Image()
	pr, pg, pb, _ := frame.RGBAAt(200, 150).RGBA()
	br, bg, bb, _ := frame.RGBAAt(10, 10).RGBA()
	if (pr>>8)+(pg>>8)+(pb>>8) < 550 || (br>>8)+(bg>>8)+(bb>>8) > 450 {
		t.Fatalf("pending thumbnail placeholder is blank or invisible: inside=%d,%d,%d scrim=%d,%d,%d",
			pr>>8, pg>>8, pb>>8, br>>8, bg>>8, bb>>8)
	}
	release()
	imgHeavyWaitUntil(t, tt, "pending picture full decode", 5*time.Second, func() bool {
		st := v.zoomImgSig.Peek()
		if !v.Zoomed() || !v.zoomSettled || st.bm == nil {
			return false
		}
		w, h := st.bm.Size()
		return w == fx.dims[0][0] && h == fx.dims[0][1]
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "pending Lightbox closes", 2*time.Second, func() bool { return !v.Zoomed() })
}
