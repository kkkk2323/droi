package sessionview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func zoomAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func zoomTestPNG(t *testing.T, w, h int) ([]byte, *ui.Bitmap) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 72, G: 142, B: 198, A: 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	bm, err := ui.DecodeBitmap(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), bm
}

func zoomTestKit(t *testing.T) *kit.Kit {
	t.Helper()
	ui.TakeTurn(t)
	theme.RegisterFonts()
	return kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
}

func imageLocalAt(st ZoomState, p ui.Point) (float32, float32) {
	st = st.normalized()
	rx, ry, _, _ := st.ImageRect()
	return (p.X - rx) / st.Zoom, (p.Y - ry) / st.Zoom
}

func TestZoomStateAnchorClampingAndPresets(t *testing.T) {
	// A 3600x8902 long screenshot in a 1200x800 viewport.
	z := ZoomState{ViewW: 1200, ViewH: 800, ImgW: 3600, ImgH: 8902, Zoom: 1}
	fitScale := float32(800) / 8902
	if !z.IsTall() {
		t.Fatal("long screenshot is not reported tall")
	}
	if zoomAbs(z.FitW()-3600*fitScale) > 0.05 || zoomAbs(z.FitH()-800) > 0.05 {
		t.Fatalf("fit size = %vx%v", z.FitW(), z.FitH())
	}
	fw := z.FitWidthZoom()
	if zoomAbs(fw-1200/(3600*fitScale)) > 0.01 {
		t.Fatalf("FitWidthZoom = %v, want %v", fw, 1200/(3600*fitScale))
	}
	if m := z.MaxZoom(); m < 8 || m < fw*2 {
		t.Fatalf("MaxZoom = %v, want at least max(8, 2*fitWidth=%v)", m, fw*2)
	}
	if az := z.ActualSizeZoom(); az < 1 {
		t.Fatalf("ActualSizeZoom = %v, want >= 1", az)
	}

	// Fit width fills the width and aligns the long picture to the top.
	f := z.FitWidth()
	if zoomAbs(f.Zoom-fw) > 0.01 {
		t.Fatalf("FitWidth zoom = %v, want %v", f.Zoom, fw)
	}
	rx, ry, rw, _ := f.ImageRect()
	if zoomAbs(rw-1200) > 0.05 || zoomAbs(rx) > 0.05 || zoomAbs(ry) > 0.05 {
		t.Fatalf("FitWidth rect = (%v,%v) %v wide, want top-aligned full width", rx, ry, rw)
	}

	// Pan clamping keeps the image covering the viewport.
	p := f.PanBy(100000, 100000)
	rx, ry, rw, rh := p.ImageRect()
	if rx > 0.01 || ry > 0.01 {
		t.Fatalf("pan past top-left: rect (%v,%v) %vx%v", rx, ry, rw, rh)
	}
	p = f.PanBy(-100000, -100000)
	rx, ry, rw, rh = p.ImageRect()
	if rx+rw < 1199.99 || ry+rh < 799.99 {
		t.Fatalf("pan past bottom-right: rect (%v,%v) %vx%v", rx, ry, rw, rh)
	}
	// Fit forces pan to zero.
	if got := f.PanBy(50, 50).Fit(); got.Zoom != 1 || got.PanX != 0 || got.PanY != 0 {
		t.Fatalf("Fit = %+v, want zoom 1 pan 0", got)
	}

	// Anchor zoom keeps the same image point under the pointer.
	anchor := ui.Point{X: 600, Y: 300}
	ux, uy := imageLocalAt(z, anchor)
	zoomed := z.ZoomAt(anchor.X, anchor.Y, 3)
	sx, sy := zoomed.ImageLocalToViewport(ux, uy)
	if zoomAbs(sx-anchor.X) > 0.05 || zoomAbs(sy-anchor.Y) > 0.05 {
		t.Fatalf("anchor moved from %v to (%v,%v)", anchor, sx, sy)
	}

	// Actual size at 2x device pixels shows 3600px as 1800 DIPs.
	z2 := z
	z2.PixelScale = 2
	az := z2.ActualSize()
	wantActual := 1 / (fitScale * 2)
	if zoomAbs(az.Zoom-wantActual) > 0.01 {
		t.Fatalf("ActualSize zoom = %v, want %v", az.Zoom, wantActual)
	}
	_, _, aw, ah := az.ImageRect()
	if zoomAbs(aw-1800) > 0.5 || zoomAbs(ah-8902/2) > 0.5 {
		t.Fatalf("ActualSize rect = %vx%v, want 1800x4451", aw, ah)
	}

	// A wide image fits width at 2x; a tiny image's actual size is never below fit.
	wide := ZoomState{ViewW: 1000, ViewH: 800, ImgW: 2000, ImgH: 1000, Zoom: 1}
	if wide.IsTall() {
		t.Fatal("wide image reported tall")
	}
	wf := wide.FitWidth()
	if zoomAbs(wf.Zoom-2) > 0.01 || wf.PanX != 0 || wf.PanY != 0 {
		t.Fatalf("wide FitWidth = %+v, want 2x centered", wf)
	}
	tiny := ZoomState{ViewW: 1000, ViewH: 800, ImgW: 120, ImgH: 80, Zoom: 1, PixelScale: 2}
	if got := tiny.ActualSizeZoom(); got != 1 {
		t.Fatalf("tiny ActualSizeZoom = %v, want 1", got)
	}

	// Double click toggles fit and fit-width anchored at the click point.
	click := ui.Point{X: 600, Y: 600}
	lx, ly := imageLocalAt(z, click)
	on := z.ToggleZoomAt(click.X, click.Y)
	if zoomAbs(on.Zoom-fw) > 0.01 {
		t.Fatalf("toggle zoom = %v, want fit width %v", on.Zoom, fw)
	}
	tx, ty := on.ImageLocalToViewport(lx, ly)
	if zoomAbs(tx-click.X) > 0.05 || zoomAbs(ty-click.Y) > 0.05 {
		t.Fatalf("double-click anchor moved from %v to (%v,%v)", click, tx, ty)
	}
	if off := on.ToggleZoomAt(click.X, click.Y); off.Zoom != 1 || off.PanX != 0 || off.PanY != 0 {
		t.Fatalf("toggle back = %+v, want fit", off)
	}
}

func TestZoomStateWheel(t *testing.T) {
	base := ZoomState{ViewW: 900, ViewH: 640, ImgW: 1200, ImgH: 800, Zoom: 1}
	if WheelZoomFactor(-40, false) <= 1 || WheelZoomFactor(40, false) >= 1 {
		t.Fatal("wheel factor sign is wrong")
	}
	// Precise touchpad scroll at fit without a modifier passes through.
	if z, took := base.Wheel(450, 320, 0, -10, true, false); took || z.Zoom != 1 {
		t.Fatalf("precise scroll at fit: zoom=%v took=%v", z.Zoom, took)
	}
	// Cmd/Ctrl wheel zooms anchored at the pointer.
	anchor := ui.Point{X: 450, Y: 320}
	ux, uy := imageLocalAt(base, anchor)
	z, took := base.Wheel(anchor.X, anchor.Y, 0, -40, true, true)
	if !took || z.Zoom <= 1 {
		t.Fatalf("Cmd wheel: zoom=%v took=%v", z.Zoom, took)
	}
	sx, sy := z.ImageLocalToViewport(ux, uy)
	if zoomAbs(sx-anchor.X) > 0.05 || zoomAbs(sy-anchor.Y) > 0.05 {
		t.Fatalf("Cmd wheel anchor moved to (%v,%v)", sx, sy)
	}
	// A non-precise mouse wheel at fit zooms.
	if z, took := base.Wheel(anchor.X, anchor.Y, 0, -40, false, false); !took || z.Zoom <= 1 {
		t.Fatalf("mouse wheel at fit: zoom=%v took=%v", z.Zoom, took)
	}
	// When zoomed, touchpad and wheel scrolls pan in both axes and are consumed.
	zoomed := base.ZoomAt(450, 320, 2)
	panned, took := zoomed.Wheel(450, 320, 15, 25, true, false)
	if !took || zoomAbs(panned.PanX-zoomed.PanX+15) > 0.01 || zoomAbs(panned.PanY-zoomed.PanY+25) > 0.01 {
		t.Fatalf("zoomed precise pan = %+v (took %v), want pan by (-15,-25)", panned, took)
	}
	panned, took = zoomed.Wheel(450, 320, 0, 40, false, false)
	if !took || panned.PanY >= zoomed.PanY {
		t.Fatalf("zoomed wheel pan = %+v (took %v), want upward pan", panned, took)
	}
}

func TestZoomableImageGesturesKeyboardAndBackdrop(t *testing.T) {
	k := zoomTestKit(t)
	raw, bm := zoomTestPNG(t, 1200, 800)
	ctl := NewZoomController()
	ctl.SetContent(1200, 800)
	rec := &dragRecorder{}
	dc := &imageDragController{start: rec.start, ctx: context.Background()}
	backdrops := 0
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.T.ScrimDeep)).Children(func() {
			ZoomableImage(ZoomImageOptions{
				Kit: k, Controller: ctl, Bitmap: bm, Label: "Test picture",
				FitCursor:   s.CursorPointer,
				OnBackdrop:  func() { backdrops++ },
				DarkToolbar: true, ToolbarBottom: k.Px(14),
				drag: &imageDragFile{name: "pic.png", raw: raw}, dragKey: "zoom", dragCtl: dc,
			})
		})
	}, 900, 640)
	defer func() {
		tt.Close()
		assertCleanReactive(t, tt)
	}()
	tt.Frame()
	tt.Frame()
	img, ok := tt.AccessByRole(ui.RoleImage, "Test picture")
	if !ok || zoomAbs(img.Bounds.W-900) > 0.5 || zoomAbs(img.Bounds.H-600) > 0.5 {
		t.Fatalf("fit image = %+v (ok %v), want 900x600", img.Bounds, ok)
	}
	if zoomAbs(img.Bounds.Y-20) > 0.5 {
		t.Fatalf("fit image y = %v, want centered at 20", img.Bounds.Y)
	}

	// Clicking the picture does not dismiss; clicking the background does.
	tt.ClickAt(img.Bounds.Center())
	tt.Frame()
	if backdrops != 0 {
		t.Fatalf("clicking the picture dismissed the backdrop %d times", backdrops)
	}
	tt.ClickAt(ui.Point{X: 10, Y: 10})
	tt.Frame()
	if backdrops != 1 {
		t.Fatalf("clicking the backdrop count = %d, want 1", backdrops)
	}

	// Pinch zooms around the pointer without moving the anchored image point.
	p := ui.Point{X: 450, Y: 320}
	before := ctl.Peek()
	ux, uy := imageLocalAt(before, p)
	tt.Pinch(p, 2)
	tt.Frame()
	after := ctl.Peek()
	if zoomAbs(after.Zoom-2) > 0.01 {
		t.Fatalf("pinch zoom = %v, want 2", after.Zoom)
	}
	sx, sy := after.ImageLocalToViewport(ux, uy)
	if zoomAbs(sx-p.X) > 0.5 || zoomAbs(sy-p.Y) > 0.5 {
		t.Fatalf("pinch anchor moved from %v to (%v,%v)", p, sx, sy)
	}
	if tt.Cursor() != s.CursorGrab {
		t.Fatalf("cursor at zoom = %v, want grab", tt.Cursor())
	}

	// Left-button drag pans the zoomed picture and does not drag a file.
	tt.PressButton(p, 0, 1)
	tt.Frame()
	if tt.Cursor() != s.CursorGrabbing {
		t.Fatalf("cursor while dragging = %v, want grabbing", tt.Cursor())
	}
	tt.MoveTo(ui.Point{X: p.X + 30, Y: p.Y + 20})
	tt.Frame()
	tt.ReleaseButton(ui.Point{X: p.X + 30, Y: p.Y + 20}, 0)
	tt.Frame()
	pan := ctl.Peek()
	if zoomAbs(pan.PanX-(after.PanX+30)) > 0.5 || zoomAbs(pan.PanY-(after.PanY+20)) > 0.5 {
		t.Fatalf("drag pan = (%v,%v), want (%v,%v)", pan.PanX, pan.PanY, after.PanX+30, after.PanY+20)
	}
	if rec.count() != 0 {
		t.Fatalf("dragging a zoomed picture started %d file drags", rec.count())
	}
	if tt.Cursor() != s.CursorGrab {
		t.Fatalf("cursor after release = %v, want grab", tt.Cursor())
	}

	// Two-finger panning when zoomed moves both axes and is consumed.
	st := ctl.Peek()
	tt.Wheel(p, 12, 18, true, 0)
	tt.Frame()
	wst := ctl.Peek()
	if zoomAbs(wst.PanX-(st.PanX-12)) > 0.5 || zoomAbs(wst.PanY-(st.PanY-18)) > 0.5 {
		t.Fatalf("wheel pan = (%v,%v), want (%v,%v)", wst.PanX, wst.PanY, st.PanX-12, st.PanY-18)
	}

	// Cmd+wheel zooms anchored at the pointer.
	ux, uy = imageLocalAt(wst, p)
	tt.Wheel(p, 0, -40, true, ui.Cmd)
	tt.Frame()
	zst := ctl.Peek()
	if zst.Zoom <= wst.Zoom {
		t.Fatalf("Cmd+wheel zoom = %v, want > %v", zst.Zoom, wst.Zoom)
	}
	sx, sy = zst.ImageLocalToViewport(ux, uy)
	if zoomAbs(sx-p.X) > 0.5 || zoomAbs(sy-p.Y) > 0.5 {
		t.Fatalf("Cmd+wheel anchor moved to (%v,%v)", sx, sy)
	}

	// Double click toggles back to fit, then into 2x for a wide image.
	tt.ClickCount(p, 2)
	tt.Frame()
	if fit := ctl.Peek(); fit.Zoom != 1 || fit.PanX != 0 || fit.PanY != 0 {
		t.Fatalf("double click to fit = %+v", fit)
	}
	tt.ClickCount(p, 2)
	tt.Frame()
	if got := ctl.Peek(); zoomAbs(got.Zoom-2) > 0.01 {
		t.Fatalf("double click from fit zoom = %v, want 2", got.Zoom)
	}

	// Keyboard: 0 fit, 1 actual size, =/+ and − step, Fit width and reset buttons.
	tt.Key(0, ui.Key0)
	tt.Frame()
	if ctl.Peek().Zoom != 1 {
		t.Fatal("0 did not fit")
	}
	tt.Key(0, ui.Key1)
	tt.Frame()
	wantActual := float32(1 / 0.75)
	if zoomAbs(ctl.Peek().Zoom-wantActual) > 0.01 {
		t.Fatalf("1 actual zoom = %v, want %v", ctl.Peek().Zoom, wantActual)
	}
	z1 := ctl.Peek().Zoom
	tt.Key(0, ui.KeyEqual)
	tt.Frame()
	if zoomAbs(ctl.Peek().Zoom-z1*1.25) > 0.01 {
		t.Fatalf("= zoom = %v, want %v", ctl.Peek().Zoom, z1*1.25)
	}
	z2 := ctl.Peek().Zoom
	tt.Key(ui.Shift, ui.KeyEqual)
	tt.Frame()
	if ctl.Peek().Zoom <= z2 {
		t.Fatal("Shift+= did not zoom in")
	}
	z3 := ctl.Peek().Zoom
	tt.Key(0, ui.KeyMinus)
	tt.Frame()
	if zoomAbs(ctl.Peek().Zoom-z3/1.25) > 0.01 {
		t.Fatalf("- zoom = %v, want %v", ctl.Peek().Zoom, z3/1.25)
	}
	tt.Key(0, ui.Key0)
	tt.Frame()
	tt.Click("Fit width")
	tt.Frame()
	if got := ctl.Peek(); zoomAbs(got.Zoom-2) > 0.01 || got.PanX != 0 || got.PanY != 0 {
		t.Fatalf("Fit width button = %+v, want 2x centered", got)
	}
	tt.Click("Reset zoom to fit")
	tt.Frame()
	if ctl.Peek().Zoom != 1 {
		t.Fatal("Reset zoom to fit did not reset")
	}

	// A mouse wheel at fit zooms; a precise scroll at fit passes through.
	tt.Wheel(p, 0, -40, false, 0)
	tt.Frame()
	if ctl.Peek().Zoom <= 1 {
		t.Fatal("mouse wheel at fit did not zoom")
	}
	tt.Key(0, ui.Key0)
	tt.Frame()
	tt.Wheel(p, 0, -40, true, 0)
	tt.Frame()
	if ctl.Peek().Zoom != 1 {
		t.Fatalf("precise scroll at fit zoomed to %v", ctl.Peek().Zoom)
	}

	// At fit, dragging still exports the picture as a file.
	tt.PressButton(p, 0, 1)
	tt.MoveTo(ui.Point{X: p.X + 12, Y: p.Y})
	tt.ReleaseButton(ui.Point{X: p.X + 12, Y: p.Y}, 0)
	tt.Frame()
	if rec.count() != 1 {
		t.Fatalf("fit drag file drags = %d, want 1", rec.count())
	}
}

func TestZoomableImageDoubleClickLongImageAnchor(t *testing.T) {
	k := zoomTestKit(t)
	_, bm := zoomTestPNG(t, 600, 1800)
	ctl := NewZoomController()
	ctl.SetContent(600, 1800)
	tt := ui.NewTester(func() {
		k.BindTheme()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.T.ScrimDeep)).Children(func() {
			ZoomableImage(ZoomImageOptions{
				Kit: k, Controller: ctl, Bitmap: bm, Label: "Long picture",
				InsetTop: k.Px(52), InsetRight: k.Px(32), InsetBottom: k.Px(74), InsetLeft: k.Px(32),
				FitCursor: s.CursorPointer, DarkToolbar: true, ToolbarBottom: k.Px(14),
				OnBackdrop: func() {},
			})
		})
	}, 900, 640)
	defer func() {
		tt.Close()
		assertCleanReactive(t, tt)
	}()
	tt.Frame()
	tt.Frame()
	st0 := ctl.Peek()
	if st0.Zoom != 1 {
		t.Fatalf("initial zoom = %v", st0.Zoom)
	}
	// Click in the lower part of the long picture, clear of the toolbar.
	p := ui.Point{X: 450, Y: 430}
	vp := ui.Point{X: p.X - k.Px(32), Y: p.Y - k.Px(52)}
	lx, ly := imageLocalAt(st0, vp)
	tt.ClickCount(p, 2)
	tt.Frame()
	st1 := ctl.Peek()
	if want := st0.FitWidthZoom(); zoomAbs(st1.Zoom-want) > 0.01 {
		t.Fatalf("double click zoom = %v, want fit width %v", st1.Zoom, want)
	}
	sx, sy := st1.ImageLocalToViewport(lx, ly)
	if zoomAbs(sx-vp.X) > 0.5 || zoomAbs(sy-vp.Y) > 0.5 {
		t.Fatalf("double-click anchor moved from %v to (%v,%v)", vp, sx, sy)
	}
	// The clicked vertical region is still in the viewport.
	_, ry, _, rh := st1.ImageRect()
	if vp.Y < ry || vp.Y > ry+rh {
		t.Fatalf("clicked y %v outside image rect y=%v..%v", vp.Y, ry, ry+rh)
	}
	tt.ClickCount(p, 2)
	tt.Frame()
	if got := ctl.Peek(); got.Zoom != 1 || got.PanX != 0 || got.PanY != 0 {
		t.Fatalf("second double click = %+v, want fit", got)
	}
	// Fit width aligns the long picture at the top.
	tt.Click("Fit width")
	tt.Frame()
	st2 := ctl.Peek()
	if want := st0.FitWidthZoom(); zoomAbs(st2.Zoom-want) > 0.01 {
		t.Fatalf("Fit width zoom = %v, want %v", st2.Zoom, want)
	}
	if _, top, _, _ := st2.ImageRect(); zoomAbs(top) > 0.5 {
		t.Fatalf("Fit width top = %v, want aligned to viewport top", top)
	}
	tt.Click("Reset zoom to fit")
	tt.Frame()
	if ctl.Peek().Zoom != 1 {
		t.Fatal("reset did not fit")
	}
}

func TestLightboxPagingResetsZoomAndBackdropCloses(t *testing.T) {
	withLanguage(t, "en", "en-US")
	fx := artifactTestFixture("zoomreset2", 2)
	k := imgHeavyKit()
	ctl, v, tt := imgHeavyStartCheck(t, fx, k)
	defer func() {
		tt.Close()
		v.Release()
		ctl.Close()
	}()
	imgHeavyWaitUntil(t, tt, "two pictures", 5*time.Second, func() bool {
		return tt.HasText("Synthetic check reply") && imgHeavyCountPicButtons(tt) == 2
	})
	imgHeavyWaitUntil(t, tt, "thumbnails ready", 5*time.Second, func() bool {
		return asyncAllThumbsReady(v, 2) && asyncQueueEmpty()
	})
	buttons := imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 2 {
		t.Fatalf("visible pictures = %d, want 2", len(buttons))
	}
	b := buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "gallery", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("1 / 2")
	})
	for range 2 {
		tt.Frame()
	}
	c1 := v.zoomCtl
	if c1 == nil {
		t.Fatal("Lightbox has no zoom controller")
	}
	tt.Key(0, ui.KeyEqual)
	tt.Frame()
	if c1.Peek().Zoom <= 1 {
		t.Fatalf("keyboard zoom in Lightbox = %+v", c1.Peek())
	}
	// Clicking the picture does not close the Lightbox.
	img, ok := tt.AccessByRole(ui.RoleImage, "Picture from Script")
	if !ok || img.Bounds.W <= 0 {
		t.Fatalf("Lightbox image missing: %+v", img)
	}
	tt.ClickAt(img.Bounds.Center())
	tt.Frame()
	if !v.Zoomed() {
		t.Fatal("clicking the Lightbox picture closed it")
	}
	// Paging resets zoom and pan on a fresh controller.
	next := artifactTestButton(t, tt, "Next image")
	tt.ClickAt(next.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "page 2", 3*time.Second, func() bool {
		return v.zoomGallerySig.Peek().idx == 1 && tt.HasText("2 / 2")
	})
	for range 2 {
		tt.Frame()
	}
	c2 := v.zoomCtl
	if c2 == nil || c2 == c1 {
		t.Fatalf("paging did not reset the zoom controller: %p -> %p", c1, c2)
	}
	if st := c2.Peek(); st.Zoom != 1 || st.PanX != 0 || st.PanY != 0 {
		t.Fatalf("paging kept zoom state: %+v", st)
	}
	// Zoom page 2, then click the dark backdrop to close.
	tt.Key(0, ui.KeyEqual)
	tt.Frame()
	if c2.Peek().Zoom <= 1 {
		t.Fatal("page 2 did not zoom")
	}
	tt.ClickAt(ui.Point{X: 20, Y: 20})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "backdrop closes", 2*time.Second, func() bool { return !v.Zoomed() })
	// Reopen and close with the close button.
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 2 {
		t.Fatalf("visible pictures after close = %d, want 2", len(buttons))
	}
	b = buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "reopened", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("1 / 2")
	})
	closeBtn := artifactTestButton(t, tt, "Close")
	tt.ClickAt(closeBtn.Bounds.Center())
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Close button closes", 2*time.Second, func() bool { return !v.Zoomed() })
	// Reopen and close with Escape.
	buttons = imgHeavyVisiblePicButtons(tt)
	if len(buttons) != 2 {
		t.Fatalf("visible pictures after close button = %d, want 2", len(buttons))
	}
	b = buttons[0].Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "reopened for Escape", 3*time.Second, func() bool {
		return v.Zoomed() && tt.HasText("1 / 2")
	})
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	imgHeavyWaitUntil(t, tt, "Escape closes", 2*time.Second, func() bool { return !v.Zoomed() })
}
