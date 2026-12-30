package sessionview

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

const (
	zoomStepFactor    = 1.25
	zoomDoubleWide    = 2.0
	zoomMaxFloor      = 8.0
	zoomWheelRate     = 0.0025
	zoomWheelMinStep  = 0.5
	zoomWheelMaxStep  = 2.0
	zoomEpsilon       = 1e-4
	zoomPercentFormat = "%d%%"
)

// ZoomState is the pure geometry and zoom state of an image viewer.
// Zoom is relative to the fit-to-window size (1 is fit); PanX and PanY
// are DIPs from the centered position; ViewW and ViewH are the viewport's
// size; ImgW and ImgH are the image's logical size in DIPs (pixels);
// PixelScale is device pixels per DIP for Actual size.
type ZoomState struct {
	Zoom       float32
	PanX, PanY float32
	ViewW      float32
	ViewH      float32
	ImgW, ImgH float32
	PixelScale float32
}

func (z ZoomState) pixelScale() float32 {
	if z.PixelScale <= 0 || z.PixelScale != z.PixelScale {
		return 1
	}
	return z.PixelScale
}

func (z ZoomState) fitScale() float32 {
	if z.ImgW <= 0 || z.ImgH <= 0 {
		return 1
	}
	sc := float32(1)
	if z.ViewW > 0 {
		sc = min(sc, z.ViewW/z.ImgW)
	}
	if z.ViewH > 0 {
		sc = min(sc, z.ViewH/z.ImgH)
	}
	if sc <= 0 || sc != sc {
		return 1
	}
	return sc
}

// FitW is the image's width at fit (zoom 1) in DIPs.
func (z ZoomState) FitW() float32 { return z.ImgW * z.fitScale() }

// FitH is the image's height at fit (zoom 1) in DIPs.
func (z ZoomState) FitH() float32 { return z.ImgH * z.fitScale() }

// IsTall reports whether the image is taller than the viewport's shape,
// so fitting its width shows more vertical content than fits.
func (z ZoomState) IsTall() bool {
	if z.ImgW <= 0 || z.ImgH <= 0 || z.ViewW <= 0 || z.ViewH <= 0 {
		return false
	}
	return z.ImgH/z.ImgW > z.ViewH/z.ViewW
}

// FitWidthZoom is the zoom that makes the image fill the viewport's width.
func (z ZoomState) FitWidthZoom() float32 {
	fw := z.FitW()
	if fw <= 0 || z.ViewW <= 0 {
		return 1
	}
	return max(1, z.ViewW/fw)
}

// ActualSizeZoom is the zoom showing one image pixel per device pixel,
// never below fit.
func (z ZoomState) ActualSizeZoom() float32 {
	fs := z.fitScale()
	if fs <= 0 {
		return 1
	}
	return max(1, 1/(fs*z.pixelScale()))
}

// MaxZoom is the viewer's upper bound: at least 8x, twice fit width, and
// 1:1, so a very long screenshot can be read at full width or actual size.
func (z ZoomState) MaxZoom() float32 {
	m := float32(zoomMaxFloor)
	if fw := z.FitWidthZoom() * 2; fw > m {
		m = fw
	}
	if as := z.ActualSizeZoom(); as > m {
		m = as
	}
	return m
}

// Zoomed reports whether the image is zoomed in past fit.
func (z ZoomState) Zoomed() bool { return z.Zoom > 1+zoomEpsilon }

func (z ZoomState) clampPan() ZoomState {
	if z.Zoom <= 1 {
		z.Zoom = 1
		z.PanX, z.PanY = 0, 0
		return z
	}
	dispW, dispH := z.FitW()*z.Zoom, z.FitH()*z.Zoom
	maxX := max(0, (dispW-z.ViewW)/2)
	maxY := max(0, (dispH-z.ViewH)/2)
	if z.ViewW <= 0 || maxX == 0 {
		z.PanX = 0
	} else {
		z.PanX = clampFloat(z.PanX, -maxX, maxX)
	}
	if z.ViewH <= 0 || maxY == 0 {
		z.PanY = 0
	} else {
		z.PanY = clampFloat(z.PanY, -maxY, maxY)
	}
	return z
}

func (z ZoomState) normalized() ZoomState {
	if z.Zoom != z.Zoom || z.Zoom < 1 {
		z.Zoom = 1
	}
	if m := z.MaxZoom(); z.Zoom > m {
		z.Zoom = m
	}
	return z.clampPan()
}

// ImageRect is the shown image's rectangle in viewport coordinates.
func (z ZoomState) ImageRect() (x, y, w, h float32) {
	z = z.normalized()
	w, h = z.FitW()*z.Zoom, z.FitH()*z.Zoom
	x = (z.ViewW-w)/2 + z.PanX
	y = (z.ViewH-h)/2 + z.PanY
	return x, y, w, h
}

// ImageLocalToViewport maps a point in the image's fit-sized box to
// viewport coordinates under the current zoom and pan.
func (z ZoomState) ImageLocalToViewport(lx, ly float32) (float32, float32) {
	z = z.normalized()
	rx, ry, _, _ := z.ImageRect()
	return rx + lx*z.Zoom, ry + ly*z.Zoom
}

// ZoomAt scales to target keeping the viewport point (ax, ay) over the
// same image point.
func (z ZoomState) ZoomAt(ax, ay, target float32) ZoomState {
	z = z.normalized()
	if target != target || target <= 0 {
		return z
	}
	target = clampFloat(target, 1, z.MaxZoom())
	if target == z.Zoom {
		return z
	}
	if z.ViewW <= 0 || z.ViewH <= 0 || z.ImgW <= 0 || z.ImgH <= 0 {
		z.Zoom = target
		z.PanX, z.PanY = 0, 0
		return z.clampPan()
	}
	fitW, fitH := z.FitW(), z.FitH()
	oldLeft := (z.ViewW-fitW*z.Zoom)/2 + z.PanX
	oldTop := (z.ViewH-fitH*z.Zoom)/2 + z.PanY
	ux := (ax - oldLeft) / z.Zoom
	uy := (ay - oldTop) / z.Zoom
	newLeft := ax - ux*target
	newTop := ay - uy*target
	z.Zoom = target
	z.PanX = newLeft - (z.ViewW-fitW*target)/2
	z.PanY = newTop - (z.ViewH-fitH*target)/2
	return z.clampPan()
}

// ZoomBy scales by factor around (ax, ay).
func (z ZoomState) ZoomBy(ax, ay, factor float32) ZoomState {
	if factor <= 0 || factor != factor {
		return z.normalized()
	}
	z = z.normalized()
	return z.ZoomAt(ax, ay, z.Zoom*factor)
}

// PanBy moves the zoomed image by (dx, dy) DIPs, clamped to its bounds.
func (z ZoomState) PanBy(dx, dy float32) ZoomState {
	z = z.normalized()
	if z.Zoom <= 1 {
		z.PanX, z.PanY = 0, 0
		return z
	}
	z.PanX += dx
	z.PanY += dy
	return z.clampPan()
}

// Fit resets to fit-to-window.
func (z ZoomState) Fit() ZoomState {
	z.Zoom = 1
	z.PanX, z.PanY = 0, 0
	return z
}

// FitWidth fills the viewport's width: for a tall image it fills the width
// and aligns near the top so the long picture reads from the top down; for
// a wide image it uses a comfortable 2x reading zoom.
func (z ZoomState) FitWidth() ZoomState {
	z = z.normalized()
	target := float32(zoomDoubleWide)
	if z.IsTall() {
		target = z.FitWidthZoom()
	}
	target = clampFloat(target, 1, z.MaxZoom())
	if target <= 1 {
		return z.Fit()
	}
	z.Zoom = target
	z.PanX, z.PanY = 0, 0
	if z.IsTall() {
		dispH := z.FitH() * z.Zoom
		z.PanY = max(0, (dispH-z.ViewH)/2)
	}
	return z.clampPan()
}

// ActualSize shows the image at 1:1 device pixels, centered on the current
// viewport center.
func (z ZoomState) ActualSize() ZoomState {
	z = z.normalized()
	target := clampFloat(z.ActualSizeZoom(), 1, z.MaxZoom())
	return z.ZoomAt(z.ViewW/2, z.ViewH/2, target)
}

// ToggleZoomAt switches between fit and fit width / 2x anchored at the
// clicked point, keeping that point of the image under the pointer.
func (z ZoomState) ToggleZoomAt(ax, ay float32) ZoomState {
	z = z.normalized()
	if z.Zoomed() {
		return z.Fit()
	}
	target := float32(zoomDoubleWide)
	if z.IsTall() {
		target = z.FitWidthZoom()
	}
	target = clampFloat(target, 1, z.MaxZoom())
	if target <= 1 {
		return z.Fit()
	}
	return z.ZoomAt(ax, ay, target)
}

// WheelZoomFactor converts a scroll's vertical distance to a zoom factor.
func WheelZoomFactor(dy float32, precise bool) float32 {
	if dy == 0 || dy != dy {
		return 1
	}
	f := float32(math.Exp(float64(-dy * zoomWheelRate)))
	if f != f || math.IsInf(float64(f), 0) {
		return 1
	}
	return clampFloat(f, zoomWheelMinStep, zoomWheelMaxStep)
}

// Wheel applies a wheel or touchpad scroll at (ax, ay) in viewport
// coordinates and reports whether the viewer consumed it. Cmd/Ctrl scrolls
// zoom anchored at the pointer; a mouse wheel at fit zooms; when zoomed,
// scrolling pans the image in both axes.
func (z ZoomState) Wheel(ax, ay, dx, dy float32, precise, zoomModifier bool) (ZoomState, bool) {
	z = z.normalized()
	switch {
	case zoomModifier:
		return z.ZoomBy(ax, ay, WheelZoomFactor(dy, precise)), true
	case !precise && !z.Zoomed():
		return z.ZoomBy(ax, ay, WheelZoomFactor(dy, precise)), true
	case z.Zoomed():
		return z.PanBy(-dx, -dy), true
	default:
		return z, false
	}
}

func clampFloat(v, lo, hi float32) float32 {
	if v != v {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ZoomController holds a ZoomState in a signal for a ZoomableImage and
// exposes its gestures.
type ZoomController struct {
	sig      *ui.Signal[ZoomState]
	dragging *ui.Signal[bool]
}

// NewZoomController makes an empty controller at fit zoom.
func NewZoomController() *ZoomController {
	return &ZoomController{
		sig:      ui.NewSignal(ZoomState{}),
		dragging: ui.NewSignal(false),
	}
}

// Peek returns the current state without subscribing.
func (c *ZoomController) Peek() ZoomState {
	if c == nil || c.sig == nil {
		return ZoomState{}
	}
	return c.sig.Peek()
}

// Get returns the current state reactively.
func (c *ZoomController) Get() ZoomState {
	if c == nil || c.sig == nil {
		return ZoomState{}
	}
	return c.sig.Get()
}

func (c *ZoomController) set(st ZoomState) {
	if c == nil || c.sig == nil {
		return
	}
	c.sig.Set(st)
}

// SetContent sets the image's logical size; a new size resets the view.
func (c *ZoomController) SetContent(w, h float32) {
	if c == nil {
		return
	}
	if w < 0 || w != w {
		w = 0
	}
	if h < 0 || h != h {
		h = 0
	}
	st := c.Peek()
	if st.ImgW == w && st.ImgH == h {
		return
	}
	st.ImgW, st.ImgH = w, h
	st.Zoom = 1
	st.PanX, st.PanY = 0, 0
	c.set(st)
}

// SetViewport sets the viewport size and clamps the current pan.
func (c *ZoomController) SetViewport(w, h float32) {
	if c == nil {
		return
	}
	if w < 0 || w != w {
		w = 0
	}
	if h < 0 || h != h {
		h = 0
	}
	st := c.Peek()
	if st.ViewW == w && st.ViewH == h {
		return
	}
	st.ViewW, st.ViewH = w, h
	c.set(st.normalized())
}

// SetPixelScale sets the device pixels per DIP for Actual size.
func (c *ZoomController) SetPixelScale(s float32) {
	if c == nil || s <= 0 || s != s {
		return
	}
	st := c.Peek()
	if st.PixelScale == s || (s == 1 && st.PixelScale <= 0) {
		return
	}
	st.PixelScale = s
	c.set(st.normalized())
}

// Reset returns to fit zoom and centered pan, keeping size.
func (c *ZoomController) Reset() {
	st := c.Peek()
	st.Zoom, st.PanX, st.PanY = 1, 0, 0
	c.set(st)
}

// Fit resets to fit-to-window.
func (c *ZoomController) Fit() { c.set(c.Peek().Fit()) }

// FitWidth fills the width.
func (c *ZoomController) FitWidth() { c.set(c.Peek().FitWidth()) }

// ActualSize shows 1:1 pixels.
func (c *ZoomController) ActualSize() { c.set(c.Peek().ActualSize()) }

// ZoomAt scales to target keeping (ax, ay) anchored.
func (c *ZoomController) ZoomAt(ax, ay, target float32) {
	c.set(c.Peek().ZoomAt(ax, ay, target))
}

// ZoomBy scales by factor around (ax, ay).
func (c *ZoomController) ZoomBy(ax, ay, factor float32) {
	c.set(c.Peek().ZoomBy(ax, ay, factor))
}

// ZoomIn steps in around the viewport center.
func (c *ZoomController) ZoomIn() {
	st := c.Peek()
	c.set(st.ZoomBy(st.ViewW/2, st.ViewH/2, zoomStepFactor))
}

// ZoomOut steps out around the viewport center.
func (c *ZoomController) ZoomOut() {
	st := c.Peek()
	c.set(st.ZoomBy(st.ViewW/2, st.ViewH/2, 1/zoomStepFactor))
}

// ToggleAt switches between fit and fit width / 2x at (ax, ay).
func (c *ZoomController) ToggleAt(ax, ay float32) {
	c.set(c.Peek().ToggleZoomAt(ax, ay))
}

// PanBy moves the zoomed image.
func (c *ZoomController) PanBy(dx, dy float32) {
	c.set(c.Peek().PanBy(dx, dy))
}

// Pinch applies a pinch's relative scale at (ax, ay).
func (c *ZoomController) Pinch(ax, ay, scale float32) {
	if scale <= 0 || scale != scale {
		return
	}
	c.set(c.Peek().ZoomBy(ax, ay, scale))
}

// Wheel applies a scroll and reports whether it was consumed.
func (c *ZoomController) Wheel(ax, ay, dx, dy float32, precise, zoomModifier bool) bool {
	st, consumed := c.Peek().Wheel(ax, ay, dx, dy, precise, zoomModifier)
	if consumed {
		c.set(st)
	}
	return consumed
}

// Dragging reports whether the user is dragging to pan, without subscribing.
func (c *ZoomController) Dragging() bool {
	if c == nil || c.dragging == nil {
		return false
	}
	return c.dragging.Peek()
}

// DraggingGet reports whether the user is dragging to pan, reactively.
func (c *ZoomController) DraggingGet() bool {
	if c == nil || c.dragging == nil {
		return false
	}
	return c.dragging.Get()
}

// SetDragging records whether a pan drag is in progress.
func (c *ZoomController) SetDragging(on bool) {
	if c == nil || c.dragging == nil {
		return
	}
	c.dragging.Set(on)
}

// ZoomImageOptions configures ZoomableImage.
type ZoomImageOptions struct {
	Kit        *kit.Kit
	Controller *ZoomController
	// Bitmap is a fixed picture; BitmapOf, when set, is followed reactively.
	Bitmap   *ui.Bitmap
	BitmapOf func() *ui.Bitmap
	Label    string

	// Insets keep the fit picture clear of overlaid controls (DIPs).
	InsetTop, InsetRight, InsetBottom, InsetLeft float32
	// InitViewW and InitViewH are the viewport's first-frame size hint.
	// Zero uses the window minus insets.
	InitViewW, InitViewH float32

	// Surface paints the viewport's background; zero leaves it transparent.
	Surface s.Color
	// FitCursor is the pointer over the picture at fit; zero uses default.
	FitCursor s.CursorShape

	// OnBackdrop runs when the background around the picture is clicked.
	OnBackdrop func()
	// Placeholder fills the viewport while no bitmap is available.
	Placeholder func() ui.Element

	// DarkToolbar styles the toolbar for a dark scrim Lightbox.
	DarkToolbar bool
	// ToolbarBottom is the toolbar's distance from the bottom (DIPs).
	ToolbarBottom float32
	// HideToolbar hides the bottom toolbar.
	HideToolbar bool

	// Gallery, when set, adds paging controls to the toolbar and the
	// keyboard hint. OnPrev and OnNext page; disabled callbacks tell the
	// ends.
	Gallery func() (index, total int)
	OnPrev  func()
	OnNext  func()
	PrevOff func() bool
	NextOff func() bool

	// Drag-out at fit, set by sessionview's own Lightbox.
	drag    *imageDragFile
	dragKey string
	dragCtl *imageDragController
}

// ZoomableImage is the shared zoomable, pannable picture viewer used by
// the chat Lightbox and the Workstream file preview. It supports touchpad
// pinch, Cmd/Ctrl wheel, two-finger panning when zoomed, left-button drag
// panning when zoomed, drag-out at fit, double click to toggle fit and
// fit-width/2x, keyboard shortcuts, and a compact floating toolbar.
func ZoomableImage(o ZoomImageOptions) ui.Element {
	k := o.Kit
	ctl := o.Controller
	if ctl == nil {
		ctl = NewZoomController()
	}

	initW, initH := o.InitViewW, o.InitViewH
	if initW <= 0 || initH <= 0 {
		win := ui.Untrack(func() ui.Size { return ui.Current().Size().Get() })
		initW = max(win.Width-o.InsetLeft-o.InsetRight, 1)
		initH = max(win.Height-o.InsetTop-o.InsetBottom, 1)
	}

	currentBitmap := func() *ui.Bitmap {
		if o.BitmapOf != nil {
			return o.BitmapOf()
		}
		return o.Bitmap
	}
	fitDims := func() (float32, float32) {
		st := ctl.Get()
		if st.ImgW <= 0 || st.ImgH <= 0 {
			if bm := currentBitmap(); bm != nil {
				w, h := bm.Size()
				st.ImgW, st.ImgH = float32(w), float32(h)
			}
		}
		if st.ViewW <= 0 || st.ViewH <= 0 {
			st.ViewW, st.ViewH = initW, initH
		}
		return st.FitW(), st.FitH()
	}
	bitmapSrc := func() ui.ImageSource {
		if bm := currentBitmap(); bm != nil {
			return bm
		}
		return nil
	}

	var dragging, suppressDrag bool
	var lastX, lastY float32
	noop := func() {}
	gate := func() bool {
		return !dragging && !suppressDrag && ctl.Peek().Zoom <= 1+zoomEpsilon
	}

	root := ui.Box().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Position(s.Relative), s.Cursor(s.CursorDefault),
	)
	if o.OnBackdrop != nil {
		root.OnClick(o.OnBackdrop)
	}
	root.Children(func() {
		stage := ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Padding(o.InsetTop, o.InsetRight, o.InsetBottom, o.InsetLeft),
			s.Align(s.Center), s.Justify(s.Center),
		)
		if o.OnBackdrop != nil {
			stage.OnClick(o.OnBackdrop)
		}
		stage.Children(func() {
			viewport := ui.Box().Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Position(s.Relative),
				s.Background(o.Surface), s.Align(s.Center), s.Justify(s.Center),
			)
			if o.OnBackdrop != nil {
				viewport.OnClick(o.OnBackdrop)
			}
			vpSize := viewport.Size()
			ui.Watch(vpSize.Get, func(sz ui.Size, _ ui.Size) {
				if sz.Width > 0 && sz.Height > 0 {
					ctl.SetViewport(sz.Width, sz.Height)
				}
			})
			scaleReader := ui.Current().Scale()
			ui.Watch(scaleReader.Get, func(sc float32, _ float32) {
				if sc > 0 {
					ctl.SetPixelScale(sc)
				}
			})
			viewport.OnPinch(func(pn ui.Pinch) {
				ctl.Pinch(pn.X, pn.Y, pn.Scale)
			})
			viewport.OnScroll(func(ev ui.ScrollEvent) bool {
				zoomMod := ev.Mods&(ui.Cmd|ui.Ctrl) != 0
				return ctl.Wheel(ev.X, ev.Y, ev.DX, ev.DY, ev.Precise, zoomMod)
			})
			viewport.Children(func() {
				if o.Placeholder != nil {
					ui.Show(func() bool { return currentBitmap() == nil }, func() {
						ui.Box().Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
						).Children(func() {
							o.Placeholder()
						})
					})
				}
				img := ui.Image(bitmapSrc).Fit(ui.Contain).Label(o.Label)
				if o.dragCtl != nil && o.drag != nil && o.dragKey != "" {
					o.dragCtl.attachGated(img, o.dragKey, func() *imageDragFile { return o.drag }, noop, gate)
				} else {
					img.OnClick(noop)
				}
				img.OnPointer(func(ev ui.PointerEvent) {
					if ev.Pointer == ui.PointerTouch {
						return
					}
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						if ev.Clicks >= 2 {
							suppressDrag = true
							if dragging {
								dragging = false
								ctl.SetDragging(false)
							}
							ax, ay := ctl.Peek().ImageLocalToViewport(ev.X, ev.Y)
							ctl.ToggleAt(ax, ay)
							return
						}
						if ctl.Peek().Zoomed() {
							dragging = true
							lastX, lastY = ev.Window.X, ev.Window.Y
							ctl.SetDragging(true)
						}
					case ui.PointerMove:
						if !dragging || ev.Button != 0 {
							return
						}
						dx, dy := ev.Window.X-lastX, ev.Window.Y-lastY
						if dx != 0 || dy != 0 {
							ctl.PanBy(dx, dy)
							lastX, lastY = ev.Window.X, ev.Window.Y
						}
					case ui.PointerRelease, ui.PointerCancel:
						dragging = false
						suppressDrag = false
						ctl.SetDragging(false)
					}
				})
				img.Style(
					s.Width(func() s.Length { w, _ := fitDims(); return s.Px(w) }),
					s.Height(func() s.Length { _, h := fitDims(); return s.Px(h) }),
					s.Pose(func() s.Transform {
						st := ctl.Get()
						return s.Transform{Scale: st.Zoom, X: st.PanX, Y: st.PanY}
					}),
					s.Cursor(func() s.CursorShape {
						st := ctl.Get()
						if st.Zoomed() {
							if ctl.DraggingGet() {
								return s.CursorGrabbing
							}
							return s.CursorGrab
						}
						if o.FitCursor != 0 {
							return o.FitCursor
						}
						return s.CursorDefault
					}),
				)
			})
		})
	})

	ui.Shortcut(0, ui.KeyEqual, func() { ctl.ZoomIn() })
	ui.Shortcut(ui.Shift, ui.KeyEqual, func() { ctl.ZoomIn() })
	ui.Shortcut(0, ui.KeyMinus, func() { ctl.ZoomOut() })
	ui.Shortcut(0, ui.Key0, func() { ctl.Fit() })
	ui.Shortcut(0, ui.Key1, func() { ctl.ActualSize() })
	if o.OnPrev != nil {
		ui.Shortcut(0, ui.KeyLeft, o.OnPrev)
	}
	if o.OnNext != nil {
		ui.Shortcut(0, ui.KeyRight, o.OnNext)
	}

	if !o.HideToolbar {
		root.Children(func() {
			zoomToolbar(o, k, ctl)
		})
	}
	return root
}

func zoomToolbar(o ZoomImageOptions, k *kit.Kit, ctl *ZoomController) ui.Element {
	t := k.T
	fg := t.PopoverForeground
	muted := t.MutedForeground
	border := t.Border
	hoverBg := t.Muted
	bg := t.Popover
	shadow := t.ShadowSoft
	if o.DarkToolbar {
		fg = t.OnFill.Alpha(0.92)
		muted = t.OnFill.Alpha(0.64)
		border = t.OnFill.Alpha(0.16)
		hoverBg = t.OnFill.Alpha(0.12)
		bg = t.ScrimDeep
		shadow = t.Scrim
	}
	noop := func() {}
	btnSize := k.Px(26)
	iconBtn := func(label, tooltip, icon, glyph string, onClick func(), disabled func() bool) ui.Element {
		b := ui.ButtonBase().Label(label).Tooltip(tooltip).Style(
			s.Width(btnSize), s.Height(btnSize), s.Padding(0), s.Radius(k.Px(13)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Background(s.Transparent), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg)),
			s.Opacity(func() float32 {
				if disabled != nil && disabled() {
					return 0.35
				}
				return 1
			}),
		).OnClick(onClick)
		if disabled != nil {
			b.Disabled(disabled)
		}
		b.Children(func() {
			if icon != "" {
				k.Icon(icon, 16, fg)
				return
			}
			kit.TextOf(k, glyph, 15, 18).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(fg), s.TextAlign(s.Center),
			)
		})
		return b
	}
	textBtn := func(label, tooltip string, onClick func(), content func()) ui.Element {
		b := ui.ButtonBase().Label(label).Tooltip(tooltip).Style(
			s.Height(btnSize), s.PaddingX(k.Px(8)), s.Radius(k.Px(13)),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Background(s.Transparent), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg)),
		).OnClick(onClick)
		b.Children(content)
		return b
	}

	bottom := ui.Column().Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(k.Px(o.ToolbarBottom)),
		s.Align(s.Center), s.Gap(k.Px(6)), s.Cursor(s.CursorDefault),
	).OnClick(noop)
	bottom.Children(func() {
		pill := ui.Row().Style(
			s.Height(k.Px(32)), s.PaddingX(k.Px(4)), s.Gap(k.Px(1)),
			s.Radius(k.Px(16)), s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorDefault),
			s.Shadow(s.BoxShadow{Y: k.Px(4), Blur: k.Px(14), Color: shadow}),
		).OnClick(noop)
		pill.Children(func() {
			iconBtn(l10n.L("Zoom out"), l10n.L("Zoom out"), "", "−", func() { ctl.ZoomOut() }, nil)
			textBtn(l10n.L("Reset zoom to fit"), l10n.L("Reset zoom to fit"), func() { ctl.Fit() }, func() {
				kit.TextOf(k, func() string {
					st := ctl.Get()
					return fmt.Sprintf(zoomPercentFormat, int(math.Round(float64(st.Zoom*100))))
				}, 12, 18).Style(
					s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(fg),
					s.FontFeatures("tnum"), s.MinWidth(k.Px(40)), s.TextAlign(s.Center),
				)
			})
			iconBtn(l10n.L("Zoom in"), l10n.L("Zoom in"), "", "+", func() { ctl.ZoomIn() }, nil)
			ui.Box().Style(s.Width(k.Px(1)), s.Height(k.Px(16)), s.Background(border), s.Margin(0, k.Px(4), 0, k.Px(4)))
			textBtn(l10n.L("Fit width"), l10n.L("Fit width"), func() { ctl.FitWidth() }, func() {
				kit.TextOf(k, l10n.L("Fit width"), 12, 18).Style(
					s.FontWeight(s.Medium), s.TextColor(fg),
				)
			})
			if o.Gallery != nil {
				ui.Box().Style(s.Width(k.Px(1)), s.Height(k.Px(16)), s.Background(border), s.Margin(0, k.Px(4), 0, k.Px(4)))
				iconBtn(l10n.L("Previous image"), l10n.L("Previous image"), "chevron-left", "", o.OnPrev, o.PrevOff)
				kit.TextOf(k, func() string {
					i, n := o.Gallery()
					return fmt.Sprintf("%d / %d", i+1, n)
				}, 12, 18).Style(
					s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(fg),
					s.FontFeatures("tnum"), s.LetterSpacing(0.15),
					s.MinWidth(k.Px(40)), s.TextAlign(s.Center),
				)
				iconBtn(l10n.L("Next image"), l10n.L("Next image"), "chevron-right", "", o.OnNext, o.NextOff)
			}
		})
		if o.Gallery != nil {
			hint := kit.TextOf(k, l10n.L("← → to switch · Esc to close"), 12, 18).Style(
				s.TextColor(muted), s.Cursor(s.CursorDefault),
			)
			hint.OnClick(noop)
		}
	})
	return bottom
}
