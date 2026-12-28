package sessionview

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/subagents"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

const resultPreviewLines = 40

// transcriptView is the MessageList: the entries in a keyed virtual list that
// follows its end, the lead above them (previous messages), the activity row
// below them, and the button back to the latest.
func (v *View) transcriptView() {
	k, t := v.look()
	empty := ui.NewMemo(func() bool {
		return !v.hasEntriesSig.Get() && !v.hasOlderSig.Get()
	})
	ui.Show(empty, func() {
		if v.env.Empty != nil && v.env.Empty() {
			return
		}
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			k.Text(l10n.L("What should Droid work on?"), 14, 20).Style(s.TextColor(t.MutedForeground))
		})
	}, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			list := ui.List(v.listItems, func(sl *rowSlot) string { return sl.key }, func(sl *rowSlot, _ ui.ListRow) {
				switch sl.kind {
				case rowLead:
					v.lead()
				case rowActivity:
					v.activityRow()
				default:
					v.row(sl)
				}
			}).FollowEnd().Label(l10n.L("Transcript")).OnWidth(func(inner float32) {
				v.listWidthSig.Set(inner + 2*scrollGutter)
				v.setRoom(inner)
			}).Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingX(scrollGutter))
			list.TrackScroll(v.listScroll)

			v.listEl = list
			ui.OnCleanup(func() {
				if v.listEl == list {
					v.listEl = nil
				}
			})

			ui.Watch(func() string {
				id := v.pendingJumpSig.Get()
				if id == "" {
					return ""
				}
				_ = v.entriesSig.Get()
				return id
			}, func(id, _ string) {
				if id == "" {
					return
				}
				for i, e := range v.entries {
					if e.ID == id {
						if row := rowOf(v.rowCache.rows, v.entries[i]); row >= 0 {
							v.hold()
							list.ScrollTo(row, s.Start)
						}
					}
				}
				v.pendingJumpSig.Set("")
			})

			ui.Watch(func() bool {
				return list.AtEnd() && v.msgCountSig.Get() > keepLoadedAtEnd && !v.compactingSig.Get()
			}, func(trim, _ bool) {
				if trim {
					v.trimAtEnd()
				}
			})

			if v.env.Overlay != nil {
				v.env.Overlay(v.sessionSig, v.listWidthSig)
			}

			ui.Show(func() bool { return !list.AtEnd() }, func() {
				tip := l10n.L("Scroll to latest")
				if v.env.ScrollShortcut != "" {
					tip += " (" + v.env.ScrollShortcut + ")"
				}
				b := k.Button(kit.Outline, 32, true, l10n.L("Scroll to latest")).Tooltip(tip).Style(
					s.Radius(k.Px(16)), s.Position(s.Absolute), s.Bottom(k.Px(12)),
					s.Left(0), s.Right(0), s.Margin(0, s.AutoMargin, 0, s.AutoMargin),
					s.Shadow(s.BoxShadow{Y: k.Px(4), Blur: k.Px(12), Color: t.ShadowSoft}),
				).OnClick(func() { v.ScrollToLatest() })
				b.Children(func() { k.Icon("arrow-down", 16, t.Foreground) })
			})
		})
	})
}

// setRoom tells the Markdown of the replies how wide the reading column's
// text is in the transcript list, and how wide a table may grow past it:
// as the list, but for wideTableMargin on each side, up to wideTableMax.
func (v *View) setRoom(inner float32) {
	k := v.kit()
	if inner <= 0 {
		v.md.SetRoom(0, 0)
		return
	}
	v.md.SetRoom(min(k.Px(ColumnWidth), inner)-2*k.Px(24), min(inner-2*k.Px(wideTableMargin), k.Px(wideTableMax)))
}

// scrollGutter is the room the web Client's transcript keeps for its
// scrollbar on both sides (scrollbar-gutter: stable both-edges), which
// centers the column in the rest.
const scrollGutter = 11

// Column is the reading column: max-w-3xl centered, px-6. The transcript's
// rows, the Prompts and the composer share it.
func Column(k *kit.Kit) ui.Element {
	return ui.Column().BaseStyle(
		s.Width(s.Fill), s.MaxWidth(k.Px(ColumnWidth)), s.AlignSelf(s.Center), s.PaddingX(k.Px(24)),
	)
}

func (v *View) column() ui.Element { return Column(v.kit()) }

// lead is the ListHeader: 12px of room, then the button for previous
// messages while there are some.
func (v *View) lead() {
	k, t := v.look()
	el := ui.Column().Style(s.Width(s.Fill))
	inView := el.InView(ui.InViewOptions{})
	ui.Watch(func() bool {
		if !inView.Get() || !v.hasOlderSig.Get() {
			return false
		}
		// A transcript shorter than its viewport keeps the lead on screen at
		// its end; the button loads older messages there, not coming into view.
		return v.listEl != nil && !v.listEl.AtEnd()
	}, func(want, _ bool) {
		if want {
			v.loadOlder()
		}
	})
	el.Children(func() {
		ui.Box().Style(s.Height(k.Px(12)))
		ui.Show(v.hasOlderSig, func() {
			v.column().Style(s.Padding(0, k.Px(24), k.Px(8), k.Px(24))).Children(func() {
				ui.Show(func() bool { return v.loadSig.Get().olderErr != "" }, func() {
					kit.TextOf(k, func() string {
						return l10n.L("Previous messages did not load: %s", v.loadSig.Get().olderErr)
					}, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				}, func() {
					label := func() string {
						if v.loadSig.Get().olderLoading {
							return l10n.L("Loading previous messages…")
						}
						return l10n.L("Load previous messages")
					}
					b := ui.ButtonBase().Label(label).Disabled(func() bool { return v.loadSig.Get().olderLoading }).Style(
						s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
						s.Gap(k.Px(6)), s.Padding(k.Px(4), k.Px(6)), s.Radius(k.Px(6)),
						s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
						s.Hover(s.TextColor(t.Foreground)),
					).OnClick(func() { v.loadOlder() })
					b.Children(func() {
						ui.Show(func() bool { return v.loadSig.Get().olderLoading }, func() {
							k.Spinner(14, t.MutedForeground)
						}, func() {
							k.Icon("chevron-up", 14, s.Color{})
						})
						kit.TextOf(k, label, 12, 16)
					})
				})
			})
		})
	})
}

type activityState struct {
	ws    string
	label string
}

// activityRow is the live turn's closing row: an indicator of the working
// state and what the Droid is doing, empty while idle.
func (v *View) activityRow() {
	k, t := v.look()
	act := ui.NewMemo(func() activityState {
		ws := v.workingSig.Get()
		compacting := v.compactingSig.Get()
		runningActivity := v.runningActivitySig.Get()
		if compacting {
			ws = string(protocol.DroidWorkingStateCompactingConversation)
		}
		running := ws != string(protocol.DroidWorkingStateIdle)
		label := transcript.WorkingLabel(ws)
		// The status can outlive a turn that ended without progress, so it only
		// shows while one runs.
		if attempt := v.retryAttemptSig.Get(); attempt > 0 && running && !compacting {
			label = transcript.RetryLabel(attempt)
		} else if runningActivity && (ws == string(protocol.DroidWorkingStateThinking) || ws == string(protocol.DroidWorkingStateExecutingTool)) {
			// A running Activity Summary already says what is happening.
			label = ""
		}
		return activityState{ws: ws, label: label}
	})
	v.column().Role(ui.RoleStatus).Label(l10n.L("Session activity")).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(8)),
		s.Padding(0, k.Px(24), k.Px(16), k.Px(24)),
	).Children(func() {
		ui.Show(func() bool { return act.Get().label != "" }, func() {
			ui.DynamicOn(func() string { return act.Get().ws }, func(ws string) {
				activityIndicator(ws, k.Px(16), t.MutedForeground)
			})
			kit.TextOf(k, func() string { return act.Get().label }, 13, 19.5).Style(s.TextColor(t.MutedForeground))
		})
	})
}

// activityIndicator draws each working state its own way, so that a glance
// tells thinking from answering, running a tool or waiting for the user.
func activityIndicator(state string, size float32, color s.Color) ui.Element {
	o := loading.Options{Size: size, Color: color}
	switch protocol.DroidWorkingState(state) {
	case protocol.DroidWorkingStateThinking:
		return loading.Wave(o)
	case protocol.DroidWorkingStateStreamingAssistantMessage:
		return loading.LinearDots(o)
	case protocol.DroidWorkingStateExecutingTool:
		// The tool rows above turn kit's spinner; this one turns with them.
		return kit.Arc(size, color)
	case protocol.DroidWorkingStateWaitingForToolConfirmation:
		return loading.Pulse(o)
	case protocol.DroidWorkingStateCompactingConversation:
		return loading.Cascade(o)
	}
	return loading.BouncingDots(o)
}

func (v *View) picture(id string, img transcript.Image, maxH float32, label, name string) {
	k := v.kit()
	bm := v.image(id, img)
	if bm == nil {
		return
	}
	w, h := bm.Size()
	scale := float32(1)
	if float32(h) > k.Px(maxH) {
		scale = k.Px(maxH) / float32(h)
	}
	drag := &imageDragFile{name: name, img: img}
	// Width and aspect ratio, not a fixed size, so a wide image narrows
	// to its column as the web Client's max-w-full object-contain does.
	el := ui.Image(bm).Label(label).Role(ui.RoleButton).Focusable().Tooltip(l10n.L("Click to enlarge")).Style(
		s.Width(float32(w)*scale), s.Height(s.Auto), s.MaxWidth(s.Percent(100)), s.AspectRatio(float32(w)/float32(h)),
		s.Shrink(1), s.MinWidth(0), theme.Border(k.T.Border), s.Radius(k.Px(12)), s.Cursor(s.CursorPointer),
	)
	v.imageDrag.attach(el, "pic:"+id, func() *imageDragFile { return drag }, func() {
		v.showZoom(zoomState{bm: bm, label: label, drag: drag})
	})
}

// zoomView shows the picture clicked in the transcript at the size the
// window holds; a click or Escape closes it. A Thinking State strip opens a
// multi-picture gallery with paging controls instead.
func (v *View) zoomView() {
	v.resumeZoomDecode()
	ui.Watch(v.zoomOpenSig.Get, func(open, _ bool) {
		if !open {
			v.closeZoom()
		}
	})
	ui.DialogBase(v.zoomOpenSig, func(backdrop, panel ui.Element) {
		k := v.kit()
		backdrop.Style(s.Background(k.T.ScrimDeep))
		if len(v.zoomGallerySig.Peek().items) > 1 {
			v.zoomGalleryDialog(k, panel)
			return
		}
		sz := ui.Current().Size()
		dim := ui.NewMemo(func() [2]float32 {
			st := v.zoomImgSig.Get()
			w, h := st.origW, st.origH
			if w <= 0 || h <= 0 {
				if st.bm == nil {
					return [2]float32{1, 1}
				}
				w, h = st.bm.Size()
			}
			win := sz.Get()
			maxW, maxH := max(win.Width-k.Px(64), 1), max(win.Height-k.Px(64), 1)
			scale := min(float32(1), maxW/float32(w), maxH/float32(h))
			return [2]float32{float32(w) * scale, float32(h) * scale}
		})
		panel.Label(l10n.L("Enlarged image")).Style(
			s.Width(func() s.Length { return s.Px(dim.Get()[0]) }),
			s.Height(func() s.Length { return s.Px(dim.Get()[1]) }),
			s.Radius(k.Px(8)), s.Overflow(s.Clip), s.Cursor(s.CursorPointer),
		).OnClick(func() { v.zoomOpenSig.Set(false) })
		ui.DynamicOn(func() zoomState { return v.zoomImgSig.Get() }, func(st zoomState) {
			if st.failed {
				v.zoomErrorPlaceholder(k)
				return
			}
			if st.bm == nil {
				return
			}
			close := func() { v.zoomOpenSig.Set(false) }
			img := ui.Image(st.bm).Fit(ui.Contain).Label(st.label).Style(s.Width(s.Fill), s.Height(s.Fill))
			v.imageDrag.attach(img, "zoom", func() *imageDragFile { return st.drag }, close)
		})
	})
}

// zoomErrorPlaceholder is the restrained failed-to-load state of the
// single-picture and multi-picture Lightbox.
func (v *View) zoomErrorPlaceholder(k *kit.Kit) ui.Element {
	t := k.T
	return ui.Box().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(t.Card),
		s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Center), s.Gap(k.Px(8)),
	).Children(func() {
		k.Icon("circle-alert", 22, t.MutedForeground.Alpha(0.75))
		k.Text(l10n.L("Failed to load image"), 12.5, 18).Style(
			s.TextColor(t.MutedForeground), s.TextAlign(s.Center),
		)
	})
}

func (v *View) zoomGalleryDialog(k *kit.Kit, panel ui.Element) {
	t := k.T
	sz := ui.Current().Size()
	type galleryLayout struct {
		iw, ih       float32
		left, top    float32
		prevX, nextX float32
		btnTop       float32
	}
	lay := ui.NewMemo(func() galleryLayout {
		st := v.zoomImgSig.Get()
		w, h := st.origW, st.origH
		if w <= 0 || h <= 0 {
			w, h = 960, 600
		}
		win := sz.Get()
		sideReserve := k.Px(136)
		if capped := max((win.Width-k.Px(160))/2, k.Px(24)); sideReserve > capped {
			sideReserve = capped
		}
		availW := max(win.Width-2*sideReserve, k.Px(1))
		topGap := k.Px(52)
		bottomPad := k.Px(30)
		controlsH := k.Px(56)
		aboveGap := k.Px(52)
		availH := max(win.Height-topGap-bottomPad-controlsH-aboveGap, k.Px(1))
		scale := min(float32(1), availW/float32(w), availH/float32(h))
		iw, ih := float32(w)*scale, float32(h)*scale
		areaTop := topGap
		areaBottom := win.Height - bottomPad - controlsH - aboveGap
		if areaBottom < areaTop {
			areaBottom = areaTop
		}
		top := areaTop + max(areaBottom-areaTop-ih, 0)/2
		left := (win.Width - iw) / 2
		btnSize := k.Px(40)
		gap := k.Px(24)
		prevX := max(left-gap-btnSize, k.Px(8))
		nextX := min(left+iw+gap, win.Width-k.Px(8)-btnSize)
		if nextX < k.Px(8) {
			nextX = k.Px(8)
		}
		return galleryLayout{iw: iw, ih: ih, left: left, top: top, prevX: prevX, nextX: nextX, btnTop: top + ih/2 - btnSize/2}
	})
	panel.Label(l10n.L("Enlarged image")).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Padding(0), s.Radius(0),
		s.Background(s.Transparent), s.Position(s.Relative), s.Cursor(s.CursorDefault),
	).OnClick(func() { v.zoomOpenSig.Set(false) })
	ui.Shortcut(0, ui.KeyLeft, func() { v.zoomStep(-1) })
	ui.Shortcut(0, ui.KeyRight, func() { v.zoomStep(1) })

	frame := ui.Box().Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length { return s.Px(lay.Get().left) }),
		s.Top(func() s.Length { return s.Px(lay.Get().top) }),
		s.Width(func() s.Length { return s.Px(lay.Get().iw) }),
		s.Height(func() s.Length { return s.Px(lay.Get().ih) }),
		s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.Shadow(s.BoxShadow{Y: k.Px(12), Blur: k.Px(32), Color: t.Scrim}),
	).OnClick(func() { v.zoomOpenSig.Set(false) })
	frame.Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(k.Px(8)), s.Overflow(s.Clip)).Children(func() {
			ui.DynamicOn(func() zoomState { return v.zoomImgSig.Get() }, func(st zoomState) {
				if st.failed {
					v.zoomErrorPlaceholder(k)
					return
				}
				if st.bm == nil {
					ui.Box().Style(
						s.Width(s.Fill), s.Height(s.Fill), s.Background(t.Card),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						k.Icon("loader-circle", 22, t.MutedForeground.Alpha(0.75))
					})
					return
				}
				close := func() { v.zoomOpenSig.Set(false) }
				img := ui.Image(st.bm).Fit(ui.Contain).Label(st.label).Style(s.Width(s.Fill), s.Height(s.Fill))
				v.imageDrag.attach(img, "zoom-gallery", func() *imageDragFile { return st.drag }, close)
			})
		})
	})

	nav := func(label, icon string, prev bool, delta int, off func() bool) ui.Element {
		b := ui.ButtonBase().Label(label).Tooltip(label).Disabled(off).Style(
			s.Position(s.Absolute),
			s.Top(func() s.Length { return s.Px(lay.Get().btnTop) }),
			s.Width(k.Px(40)), s.Height(k.Px(40)), s.Padding(0), s.Radius(k.Px(20)),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.ScrimDeep), s.BorderWidth(1), s.BorderColor(t.OnFill.Alpha(0.22)),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.ScrimDeep.Alpha(0.85))),
			s.Shadow(s.BoxShadow{Y: k.Px(4), Blur: k.Px(12), Color: t.Scrim}),
			s.Opacity(func() float32 {
				if off() {
					return 0.35
				}
				return 1
			}),
		).OnClick(func() { v.zoomStep(delta) })
		if prev {
			b.Style(s.Left(func() s.Length { return s.Px(lay.Get().prevX) }))
		} else {
			b.Style(s.Left(func() s.Length { return s.Px(lay.Get().nextX) }))
		}
		b.Children(func() { k.Icon(icon, 20, t.OnFill.Alpha(0.92)) })
		return b
	}
	prevOff := func() bool { return v.zoomGallerySig.Get().idx <= 0 }
	nextOff := func() bool {
		g := v.zoomGallerySig.Get()
		return g.idx >= len(g.items)-1
	}
	nav(l10n.L("Previous image"), "chevron-left", true, -1, prevOff)
	nav(l10n.L("Next image"), "chevron-right", false, 1, nextOff)

	ui.Column().Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(k.Px(30)),
		s.Align(s.Center), s.Gap(k.Px(10)), s.Cursor(s.CursorDefault),
	).OnClick(func() {}).Children(func() {
		pill := ui.Row().Style(
			s.Height(k.Px(28)), s.PaddingLeft(k.Px(11)), s.PaddingRight(k.Px(11)), s.Radius(k.Px(14)),
			s.Background(t.ScrimDeep), s.BorderWidth(1), s.BorderColor(t.OnFill.Alpha(0.14)),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorDefault),
		).OnClick(func() {})
		pill.Children(func() {
			kit.TextOf(k, func() string {
				g := v.zoomGallerySig.Get()
				return fmt.Sprintf("%d / %d", g.idx+1, len(g.items))
			}, 12, 18).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.OnFill.Alpha(0.92)),
				s.FontFeatures("tnum"), s.LetterSpacing(0.15),
			)
		})
		k.Text(l10n.L("← → to switch · Esc to close"), 12, 18).Style(
			s.TextColor(t.OnFill.Alpha(0.64)), s.Cursor(s.CursorDefault),
		).OnClick(func() {})
	})
}

func (v *View) chevron(open *ui.Signal[bool], size float32, color s.Color) ui.Element {
	k := v.kit()
	return k.Icon("chevron-right", size, color).Style(
		s.Rotate(func() float32 {
			if open.Get() {
				return 90
			}
			return 0
		}),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
			Pose:      true,
		}),
	)
}

func (v *View) quietChevron(open *ui.Signal[bool], size float32) ui.Element {
	k, t := v.look()
	return k.Icon("chevron-right", size, t.MutedForeground).Style(
		s.Rotate(func() float32 {
			if open.Get() {
				return 90
			}
			return 0
		}),
		s.Opacity(func() float32 {
			if open.Get() {
				return 1
			}
			return 0
		}),
		s.GroupHover(s.Opacity(1)),
		s.GroupFocusWithin(s.Opacity(1)),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
			Pose:      true,
		}),
	)
}

// disclosure is the trigger of a fold: label and a chevron that turns as
// it opens; quiet until hovered.
func (v *View) disclosure(open *ui.Signal[bool], label func() string, size, lh float32, weight s.Weight) *ui.CollapsibleParts {
	k, t := v.look()
	p := ui.CollapsibleBase(open)
	p.Trigger.Label(label).OnChange(func() { v.hold() }).Style(
		s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
		s.Gap(k.Px(6)), s.Radius(k.Px(8)), s.MarginLeft(-k.Px(6)), s.Cursor(s.CursorPointer),
		s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
	).Children(func() {
		lbl := kit.TextOf(k, label, size, lh)
		if weight > 0 {
			lbl.Style(s.FontWeight(weight))
		}
		chSize := float32(14)
		if size < 13 {
			chSize = 12
		}
		v.chevron(open, chSize, s.Color{})
	})
	return p
}

// thinking is the ThinkingSection: "Reasoned for 3s", folding the
// reasoning as muted Markdown behind a rule.
func (v *View) thinking(slot *rowSlot) {
	k, t := v.look()
	init := slot.data.Peek()
	if init.block < 0 || init.e == nil || init.block >= len(init.e.Blocks) {
		return
	}
	blockID := init.e.Blocks[init.block].ID
	open := v.flag("thinking:"+blockID, false)
	blockOf := func() (transcript.Block, bool) {
		r := slot.data.Get()
		if r.e == nil || r.block < 0 || r.block >= len(r.e.Blocks) {
			return transcript.Block{}, false
		}
		return r.e.Blocks[r.block], true
	}
	isStreaming := func() bool {
		r := slot.data.Get()
		if r.e == nil {
			return false
		}
		ws := v.workingSig.Get()
		if v.compactingSig.Get() {
			return false
		}
		return ws == string(protocol.DroidWorkingStateStreamingAssistantMessage) &&
			len(v.entries) > 0 && v.entries[len(v.entries)-1].ID == r.e.ID
	}
	label := func() string {
		b, ok := blockOf()
		if !ok {
			return l10n.L("Reasoning")
		}
		switch {
		case b.DurationMs != nil && *b.DurationMs > 0:
			return l10n.L("Reasoned for %s", transcript.FormatDuration(*b.DurationMs))
		case isStreaming():
			return l10n.L("Reasoning…")
		}
		return l10n.L("Reasoning")
	}
	ui.Column().Children(func() {
		p := v.disclosure(open, label, 13, 19.5, 0)
		p.Trigger.Style(s.Padding(k.Px(4), k.Px(6)))
		p.Panel(func(ui.Element) {
			ui.Column().Selectable().Style(
				s.MarginTop(k.Px(8)), s.BorderWidth(0, 0, 0, 2), s.BorderColor(t.Border),
				s.PaddingLeft(k.Px(16)),
			).Children(func() {
				textFn := func() string {
					b, _ := blockOf()
					return b.Text
				}
				doneFn := func() bool { return !isStreaming() }
				markdownText(textFn, doneFn, v.md.Options(k, mdThinking), !ui.Untrack(doneFn))
			})
		})
	})
}

var toolIcons = map[string]string{
	"Execute":    "terminal",
	"Read":       "file-text",
	"Edit":       "file-pen",
	"Create":     "file-plus",
	"ApplyPatch": "file-pen",
	"Grep":       "search",
	"Glob":       "folder-search",
	"LS":         "folder-search",
	"FetchUrl":   "globe",
	"WebSearch":  "globe",
	"Skill":      "book-open",
}

// rowTrigger is the 28px trigger of a tool row; it lights on hover.
func (v *View) rowTrigger(open *ui.Signal[bool], label string) *ui.CollapsibleParts {
	k, t := v.look()
	p := ui.CollapsibleBase(open)
	p.Trigger.Group().Label(label).OnChange(func() { v.hold() }).Style(
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Width(s.Fill), s.Height(k.Px(28)), s.Gap(k.Px(8)),
		s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)), s.Radius(k.Px(8)),
		s.FontSize(k.Px(12.5)), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted.Alpha(0.7))),
	)
	return p
}

// toolRow is a ToolRow: icon, name, the input's summary, the diff's
// counts, and whether it ran; it opens to the input and the result. A
// TaskOutput, TaskStop or WaitFor call with a subagent target shows the
// subagent it is about, with a button to its Session.
func (v *View) toolRow(slot *rowSlot) {
	ui.DynamicOn(func() *transcript.ToolCall { return slot.data.Get().call }, func(call *transcript.ToolCall) {
		if call == nil {
			return
		}
		if tool, ok := transcript.WorkstreamTool(call); ok {
			v.workstreamRow(call, tool)
			return
		}
		v.renderToolRow(call)
	})
}

func (v *View) renderToolRow(call *transcript.ToolCall) {
	v.renderToolRowWith(call, toolRowOptions{})
}

type toolRowOptions struct {
	nestedInScript bool
}

func (v *View) renderToolRowWith(call *transcript.ToolCall, opts toolRowOptions) {
	if tool, ok := transcript.WorkstreamTool(call); ok {
		v.workstreamRow(call, tool)
		return
	}
	k, t := v.look()
	server, name := transcript.ToolName(call.Use.Name)
	custom, hasCustom := toolViewOf(call.Use.Name)
	icon := toolIcons[call.Use.Name]
	if hasCustom && custom.Icon != "" {
		icon = custom.Icon
	}
	if icon == "" {
		icon = "wrench"
		if server != "" {
			icon = "plug"
		}
	}
	res := v.result(call)
	open := v.flag("tool:"+call.Use.ID, hasCustom && custom.Open)
	wantTarget := subagents.TaskTarget(call)
	type targetInfo struct{ id, title string }
	targetMemo := ui.NewMemo(func() targetInfo {
		if wantTarget == "" || v.env.OpenSession == nil {
			return targetInfo{}
		}
		id, title := v.taskTarget(call, v.linksMemo.Get())
		return targetInfo{id: id, title: title}
	})
	defaultParts := transcript.SummaryParts(call)
	defaultSummary := transcript.Summary(call)
	ui.Column().Key(call.Use.ID).Children(func() {
		var p *ui.CollapsibleParts
		trigger := func() {
			summary := defaultSummary
			if tg := ui.Untrack(targetMemo.Get); tg.title != "" {
				summary = tg.title
			}
			p = v.rowTrigger(open, call.Use.Name+": "+summary)
			if opts.nestedInScript {
				p.Trigger.Style(s.MarginLeft(0), s.Gap(k.Px(6)))
			}
			p.Trigger.Children(func() {
				fg, iconColor := t.Foreground, t.MutedForeground
				if res.IsError {
					fg, iconColor = t.DestructiveForeground, t.DestructiveForeground
				} else if opts.nestedInScript && res.Pending {
					iconColor = t.Tint
				}
				iconSize := float32(14)
				if opts.nestedInScript {
					iconSize = 13
				}
				k.Icon(icon, iconSize, iconColor)
				if server != "" {
					k.Text(server, 11.5, 17.25).Style(s.TextColor(t.MutedForeground.Alpha(0.7)), s.NoShrink(true))
				}
				k.Text(name, 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.NoShrink(true))
				spansFn := func() []ui.Span {
					parts := defaultParts
					if wantTarget != "" {
						if tg := targetMemo.Get(); tg.title != "" {
							parts = []transcript.SummaryPart{{Value: tg.title}}
						}
					}
					spans := make([]ui.Span, 0, 3*len(parts))
					for i, part := range parts {
						if i > 0 {
							spans = append(spans, ui.Span{Text: " · ", Style: s.TextColor(t.MutedForeground.Alpha(0.5))})
						}
						if part.Key != "" {
							spans = append(spans, ui.Span{Text: part.Key + ": ", Style: s.TextColor(t.MutedForeground.Alpha(0.6))})
						}
						spans = append(spans, ui.Span{Text: part.Value})
					}
					return spans
				}
				if opts.nestedInScript {
					v.renderScriptChipSummary(defaultParts, wantTarget, func() string { return targetMemo.Get().title })
				} else {
					ui.Spans(spansFn).Style(
						s.Font(k.Mono), s.FontSize(k.Px(11.5)), s.FixedLineHeight(k.Px(17.25)),
						s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
					)
				}
				if d := res.Diff; d != nil {
					ui.Spans([]ui.Span{
						{Text: "+" + strconv.Itoa(d.Added), Style: s.TextColor(t.Added)},
						{Text: " "},
						{Text: "−" + strconv.Itoa(d.Removed), Style: s.TextColor(t.Removed)},
					}).Style(s.Font(k.Mono), s.FontSize(k.Px(11)), s.FontFeatures("tnum"), s.NoShrink(true))
				}
				if res.Pending {
					if opts.nestedInScript {
						k.Text(l10n.L("Running"), 11, 16.5).Role(ui.RoleStatus).Style(s.TextColor(t.Tint), s.NoShrink(true))
						return
					}
					k.Spinner(14, t.MutedForeground).Role(ui.RoleStatus).Label(l10n.L("Running"))
					return
				}
				showJob := ui.NewMemo(func() bool {
					j, ok := v.job(call.Use.ID)
					return ok && (j.Done || !j.Script)
				})
				ui.Show(showJob, func() {
					v.jobMark(func() transcript.Job {
						j, _ := v.job(call.Use.ID)
						return j
					})
				}, func() {
					if opts.nestedInScript {
						if res.IsError {
							k.Badge(l10n.L("Failed"), t.Destructive.Alpha(0.12), t.DestructiveForeground)
						}
						return
					}
					if res.IsError {
						k.Icon("circle-x", 14, t.DestructiveForeground).Label(l10n.L("Failed"))
					} else {
						k.Icon("check", 14, t.Success).Label(l10n.L("Succeeded"))
					}
				})
				v.quietChevron(open, 14)
			})
		}
		if wantTarget == "" || v.env.OpenSession == nil {
			trigger()
		} else {
			ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center)).Children(func() {
				trigger()
				p.Trigger.Style(s.Shrink(1), s.MinWidth(0))
				ui.Show(func() bool { return targetMemo.Get().id != "" }, func() {
					lbl := func() string {
						if tt := targetMemo.Get().title; tt != "" {
							return l10n.L("Open %s", tt)
						}
						return l10n.L("Open subagent session")
					}
					k.IconButton("arrow-up-right", "", 28).Label(lbl).OnClick(func() {
						if id := targetMemo.Peek().id; id != "" {
							v.env.OpenSession(id)
						}
					})
				})
			})
		}
		p.Panel(func(ui.Element) {
			if hasCustom && custom.Detail != nil {
				v.customToolDetail(custom, call, res)
				return
			}
			v.toolDetail(call, res)
		})
	})
}

// customToolDetail is a row's panel drawn by a registered ToolView, in the
// card toolDetail draws.
func (v *View) customToolDetail(tv ToolView, call *transcript.ToolCall, res transcript.ToolResultView) {
	k, t := v.look()
	ui.Column().Style(
		s.Margin(k.Px(2), 0, k.Px(4), 0), s.Padding(k.Px(10)),
		theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(10)), s.Overflow(s.Clip),
	).Children(func() {
		tv.Detail(ToolContext{Kit: k, Call: call, Result: res})
	})
}

// toolDetail is a row's panel: the input, then the diff, the status or
// the result's first lines, and its pictures.
func (v *View) toolDetail(call *transcript.ToolCall, res transcript.ToolResultView) {
	k, t := v.look()
	mono := func(text string, color s.Color) ui.Element {
		return k.Text(text, 11.5, 20).Selectable().Style(s.Font(k.Mono), s.TextColor(color))
	}
	ui.Column().Style(
		s.Margin(k.Px(2), 0, k.Px(4), 0),
		theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(10)), s.Overflow(s.Clip),
	).Children(func() {
		input := transcript.InputText(call)
		if res.Diff != nil {
			ui.Box().Style(
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border), s.Padding(k.Px(6), k.Px(10)),
			).Children(func() { mono(input, t.Foreground) })
			v.diffView(res.Diff)
		} else {
			var job transcript.Job
			isJob := ui.Untrack(func() bool {
				var ok bool
				job, ok = v.job(call.Use.ID)
				return ok
			})
			output := isJob && ui.Untrack(func() bool { return v.ShowsOutput(job) })
			ui.ScrollView().Style(s.MaxHeight(k.Px(384))).Children(func() {
				ui.Column().Style(s.Padding(k.Px(10))).Children(func() {
					mono(input, t.Foreground)
					if isJob {
						kit.TextOf(k, func() string {
							if cur, ok := v.job(call.Use.ID); ok {
								return v.JobState(cur)
							}
							return v.JobState(job)
						}, 11.5, 20).Selectable().Style(s.Font(k.Mono), s.TextColor(t.Foreground))
					}
					switch {
					case output:
					case res.Status != nil:
						color, icon, msg := t.Success, "check", l10n.L("Succeeded")
						if !res.Status.Success {
							color, icon, msg = t.DestructiveForeground, "circle-x", l10n.L("Failed")
						}
						if res.Status.Message != "" {
							msg = res.Status.Message
						}
						ui.Row().Style(s.Gap(k.Px(6)), s.MarginTop(k.Px(4)), s.Align(s.Center)).Children(func() {
							k.Icon(icon, 14, color)
							mono(msg, color)
						})
					case res.Text != "":
						color := t.MutedForeground
						if res.IsError {
							color = t.DestructiveForeground
						}
						mono(transcript.TruncateLines(res.Text, resultPreviewLines), color)
					}
				})
			})
			if output {
				ui.Box().Style(theme.Hairline(t.Border))
				v.JobOutput(job)
			}
		}
		for i, img := range res.Images {
			ui.Box().Style(s.Padding(0, k.Px(10), k.Px(10), k.Px(10))).Children(func() {
				v.picture(call.Use.ID+":"+strconv.Itoa(i), img, 320, l10n.L("Picture from %s", call.Use.Name), callImageName(call))
			})
		}
	})
}

// diffView is the DiffView: both line numbers, the sign, the line, tinted
// green and red.
func (v *View) diffView(d *transcript.Diff) {
	k, t := v.look()
	width := 1
	for _, l := range d.Lines {
		width = max(width, len(strconv.Itoa(max(l.Old, l.New))))
	}
	ch := k.Px(11.5) * 0.6
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	ui.ScrollView().Label(l10n.L("Diff")).Style(s.Overflow(s.ScrollBoth), s.MaxHeight(k.Px(384))).Children(func() {
		ui.Column().Style(s.PaddingY(k.Px(4)), s.MinWidth(s.Percent(100))).Children(func() {
			for _, l := range d.Lines {
				if l.Type == "header" {
					ui.Box().Style(
						s.Background(t.Muted),
						s.BorderWidth(1, 0, 1, 0), s.BorderColor(t.Border),
						s.Padding(k.Px(3), k.Px(10)),
					).Children(func() {
						k.Text(l.Content, 11, 18).Selectable().Style(s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
					})
					continue
				}
				bg, fg, sign := s.Transparent, t.Foreground, " "
				switch l.Type {
				case "added":
					bg, fg, sign = t.Added.Alpha(0.1), t.AddedForeground, "+"
				case "removed":
					bg, fg, sign = t.Removed.Alpha(0.1), t.RemovedForeground, "−"
				}
				ui.Row().Style(s.Background(bg), s.Align(s.Start)).Children(func() {
					ui.Row().Style(s.Gap(k.Px(6)), s.Padding(0, k.Px(8), 0, k.Px(10)), s.NoShrink(true)).Children(func() {
						for _, n := range []int{l.Old, l.New} {
							k.Text(num(n), 11.5, 20).Style(
								s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.6)),
								s.FontFeatures("tnum"), s.MinWidth(ch*float32(width)), s.TextAlign(s.End),
							)
						}
					})
					k.Text(sign, 11.5, 20).Style(s.Font(k.Mono), s.TextColor(fg), s.Width(k.Px(16)), s.NoShrink(true))
					k.Text(l.Content, 11.5, 20).Selectable().Style(
						s.Font(k.Mono), s.TextColor(fg), s.NoWrap(true), s.PaddingRight(k.Px(12)),
					)
				})
			}
		})
	})
}

// scriptGroup is a ScriptGroup's row, which opens to its program, inputs
// and output.
func (v *View) scriptGroup(slot *rowSlot) {
	ui.DynamicOn(func() *transcript.ToolCall {
		return slot.data.Get().call
	}, func(call *transcript.ToolCall) {
		if call == nil {
			return
		}
		v.renderScriptGroup(call, len(call.Nested) > 0)
	})
}

func (v *View) renderScriptGroup(call *transcript.ToolCall, hasNested bool) {
	k, t := v.look()
	run := v.scriptRun(call)
	summary := v.scriptSummary(call)
	failed := run.Status == "failed" || run.Status == "cancelled"
	active := call.Result == nil || run.Status == "running"
	open := v.flag("script:"+call.Use.ID, false)
	ui.Column().Key(call.Use.ID).Children(func() {
		p := v.rowTrigger(open, call.Use.Name+": "+summary)
		p.Trigger.Children(func() {
			fg, iconColor := t.Foreground, t.MutedForeground
			if failed {
				fg, iconColor = t.DestructiveForeground, t.DestructiveForeground
			} else if active {
				iconColor = t.Tint
			}
			k.Icon("braces", 14, iconColor)
			k.Text(l10n.L("Script"), 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.NoShrink(true))
			k.Text(summary, 11.5, 17.25).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
			if n := len(call.Nested); n > 0 {
				countText := l10n.L("%d calls", n)
				if n == 1 {
					countText = l10n.L("1 call")
				}
				k.Text(countText, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true))
			}
			switch {
			case call.Result == nil:
				k.Spinner(14, t.Tint).Role(ui.RoleStatus).Label(l10n.L("Running"))
			case run.Status == "running":
				doneJob := ui.NewMemo(func() bool {
					j, ok := v.job(call.Use.ID)
					return ok && j.Done
				})
				ui.Show(doneJob, func() {
					v.jobMark(func() transcript.Job {
						j, _ := v.job(call.Use.ID)
						return j
					})
				}, func() {
					k.Icon("clock", 14, t.MutedForeground).Label(l10n.L("Still running"))
				})
			case run.Status == "stalled":
				k.Icon("circle-alert", 14, t.Attention).Label(l10n.L("Stalled"))
			case failed:
				label := l10n.L("Failed")
				if run.Status == "cancelled" {
					label = l10n.L("Cancelled")
				}
				k.Icon("circle-x", 14, t.DestructiveForeground).Label(label)
			default:
				k.Icon("check", 14, t.Success).Label(l10n.L("Succeeded"))
			}
			if call.Result != nil {
				v.quietChevron(open, 14)
			}
		})
		if hasNested {
			ui.Show(func() bool { return !open.Get() }, func() {
				scriptRailHeaderStem(k, t)
			})
		}
		p.Panel(func(ui.Element) { v.scriptDetail(call, run) })
	})
}

func (v *View) scriptDetail(call *transcript.ToolCall, run transcript.ScriptRun) {
	k, t := v.look()
	c := ui.Current()
	section := func(label string, fn func()) {
		ui.Column().Role(ui.RoleGroup).Label(label).Children(func() {
			k.Text(strings.ToUpper(label), 10.5, 15.75).Style(
				s.FontWeight(s.Medium), s.LetterSpacing(k.Px(0.26)),
				s.TextColor(t.MutedForeground.Alpha(0.8)),
				s.Padding(k.Px(6), k.Px(10), k.Px(4), k.Px(10)),
			)
			fn()
		})
	}
	pre := func(text string, color s.Color, maxH float32) {
		ui.ScrollView().Style(s.MaxHeight(k.Px(maxH))).Children(func() {
			k.Text(text, 11.5, 20).Selectable().Style(
				s.Font(k.Mono), s.TextColor(color), s.Padding(0, k.Px(10), k.Px(8), k.Px(10)),
			)
		})
	}
	divider := func() { ui.Box().Style(theme.Hairline(t.Border)) }
	ui.Column().Style(
		s.Margin(k.Px(2), 0, k.Px(4), 0),
		theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(10)), s.Overflow(s.Clip),
	).Children(func() {
		first := true
		sep := func() {
			if !first {
				divider()
			}
			first = false
		}
		script, inputs, ok := transcript.ScriptSource(call)
		if ok {
			sep()
			section(l10n.L("Source"), func() { sourceView(k, script, nil, k.Px(320)) })
			for _, in := range inputs {
				sep()
				section("inputs."+in.Name, func() { pre(transcript.TruncateLines(in.Text, resultPreviewLines), t.MutedForeground, 240) })
			}
		}
		if run.Error != "" || run.Output != "" || run.Value != "" || len(run.Images) > 0 {
			sep()
			section(l10n.L("Output"), func() {
				var spans []ui.Span
				if run.Output != "" {
					spans = append(spans, ui.Span{Text: transcript.TruncateLines(run.Output, resultPreviewLines)})
				}
				if run.Value != "" {
					lead := ""
					if run.Output != "" {
						lead = "\n"
					}
					spans = append(spans, ui.Span{Text: lead + transcript.TruncateLines(run.Value, resultPreviewLines), Style: s.TextColor(t.Foreground)})
				}
				if run.Error != "" {
					lead := ""
					if run.Output != "" || run.Value != "" {
						lead = "\n"
					}
					spans = append(spans, ui.Span{Text: lead + run.Error, Style: s.TextColor(t.DestructiveForeground)})
				}
				ui.ScrollView().Style(s.MaxHeight(k.Px(384))).Children(func() {
					ui.Spans(spans).Selectable().Style(
						s.Font(k.Mono), s.FontSize(k.Px(11.5)), s.FixedLineHeight(k.Px(20)),
						s.TextColor(t.MutedForeground), s.Padding(0, k.Px(10), k.Px(8), k.Px(10)),
					)
				})
				for i, img := range run.Images {
					ui.Box().Style(s.Padding(0, k.Px(10), k.Px(10), k.Px(10))).Children(func() {
						v.picture(call.Use.ID+":run:"+strconv.Itoa(i), img, 320, l10n.L("Picture from Script"), "")
					})
				}
			})
		}
		if run.Stats != "" || run.LogPath != "" {
			sep()
			ui.Row().Style(s.MinHeight(k.Px(28)), s.Gap(k.Px(8)), s.Padding(k.Px(4), k.Px(10)), s.Align(s.Center)).Children(func() {
				if run.Stats != "" {
					k.Text(run.Stats, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true))
				}
				if run.LogPath != "" {
					k.Text(run.LogPath, 10.5, 15.75).Tooltip(run.LogPath).Style(
						s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.7)),
						s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
					)
					copied := v.flag("logcopied:"+call.Use.ID, false)
					lbl := func() string {
						if copied.Get() {
							return l10n.L("Copied log path")
						}
						return l10n.L("Copy log path")
					}
					iconName := func() string {
						if copied.Get() {
							return "check"
						}
						return "copy"
					}
					b := ui.ButtonBase().Label(lbl).Style(
						s.Width(k.Px(20)), s.Height(k.Px(20)), s.Radius(k.Px(4)),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(t.Muted)),
					).OnClick(func() {
						c.WriteClipboard(run.LogPath)
						copied.Set(true)
					})
					b.Children(func() { k.DynamicIcon(iconName, 12, t.MutedForeground) })
				}
			})
		}
	})
}

// sourceView is a program with its line numbers, the lines in marked
// tinted, as a permission request points at them. When maxH is positive it
// scrolls both ways up to maxH; otherwise it scrolls horizontally inside an
// outer vertical scroll container.
func sourceView(k *kit.Kit, script string, marked map[int]bool, maxH float32) {
	t := k.T
	lines := strings.Split(strings.TrimSuffix(script, "\n"), "\n")
	width := float32(len(strconv.Itoa(len(lines))))*k.Px(11.5)*0.6 + k.Px(18)
	scroll := ui.ScrollView().Label(l10n.L("Script source"))
	if maxH > 0 {
		scroll = scroll.Style(s.Overflow(s.ScrollBoth), s.MaxHeight(maxH))
	} else {
		scroll = scroll.Style(s.Overflow(s.ScrollX), s.Width(s.Fill), s.Align(s.Start))
	}
	scroll.Children(func() {
		ui.Column().Style(s.PaddingBottom(k.Px(6)), s.MinWidth(s.Percent(100)), s.NoShrink(true)).Children(func() {
			for i, line := range lines {
				n := i + 1
				rowStyle := s.Of(s.Align(s.Start))
				numColor := t.MutedForeground.Alpha(0.6)
				if marked[n] {
					rowStyle = s.Of(rowStyle, s.Background(t.Attention.Alpha(0.1)))
					numColor = t.Attention
				}
				ui.Row().Style(rowStyle).Children(func() {
					k.Text(strconv.Itoa(n), 11.5, 20).Style(
						s.Font(k.Mono), s.TextColor(numColor), s.FontFeatures("tnum"), s.TextAlign(s.End),
						s.Width(width), s.Padding(0, k.Px(8), 0, k.Px(10)), s.NoShrink(true),
					)
					k.Text(line, 11.5, 20).Style(
						s.Font(k.Mono), s.TextColor(t.Foreground), s.NoWrap(true), s.PaddingRight(k.Px(12)),
					)
				})
			}
		})
	})
}

// countL is a count with its noun, "1 tool" or "3 tools"; one and many are
// l10n.N keys holding a %d, and extra values fill any other verbs.
func countL(n int, one, many string, extra ...any) string {
	key := many
	if n == 1 {
		key = one
	}
	return fmt.Sprintf(l10n.T(key), append([]any{n}, extra...)...)
}

var taskStateLabels = map[subagents.TaskState]string{
	"pending":          l10n.N("Starting"),
	"running":          l10n.N("Running"),
	subagents.Launched: l10n.N("Started in background"),
	"completed":        l10n.N("Completed"),
	"failed":           l10n.N("Failed"),
	"cancelled":        l10n.N("Cancelled"),
}

// complexityLabels name the Task's complexity tiers, as Settings does.
var complexityLabels = map[string]string{
	"light":  l10n.N("Light task"),
	"medium": l10n.N("Medium task"),
	"heavy":  l10n.N("Heavy task"),
}

type subagentSnapshot struct {
	name      string
	desc      string
	sessionID string
	state     subagents.TaskState
	running   bool
	facts     []string
	tool      string
	summary   string
	prompt    string
	report    string
}

func sameSubagentSnapshot(a, b subagentSnapshot) bool {
	return a.name == b.name && a.desc == b.desc && a.sessionID == b.sessionID &&
		a.state == b.state && a.running == b.running && a.tool == b.tool &&
		a.summary == b.summary && a.prompt == b.prompt && a.report == b.report &&
		len(a.facts) == len(b.facts) && strings.Join(a.facts, "\x00") == strings.Join(b.facts, "\x00")
}

// subagentCard is a SubagentCard: the subagent's name and task, how the
// run went (live, its latest tool), a button to stop it and one to its
// Session, and the prompt and report folded.
func (v *View) subagentCard(slot *rowSlot) {
	k, t := v.look()
	init := slot.data.Peek()
	if init.e == nil || init.block < 0 || init.block >= len(init.e.Blocks) || init.e.Blocks[init.block].Call == nil {
		return
	}
	callID := init.e.Blocks[init.block].Call.Use.ID
	open := v.flag("subagent:"+callID, false)

	sidMemo := ui.NewMemo(func() string {
		r := slot.data.Get()
		if r.e == nil || r.block < 0 || r.block >= len(r.e.Blocks) || r.e.Blocks[r.block].Call == nil {
			return ""
		}
		return subagents.LinkFor(r.e.Blocks[r.block].Call, v.linksMemo.Get()).SessionID
	})

	ui.DynamicOn(sidMemo.Get, func(sid string) {
		var subSig *ui.Signal[int64]
		if sid != "" {
			subSig = v.subagentSignal(sid)
		}
		snap := ui.NewMemoFunc(func() subagentSnapshot {
			r := slot.data.Get()
			if r.e == nil || r.block < 0 || r.block >= len(r.e.Blocks) || r.e.Blocks[r.block].Call == nil {
				return subagentSnapshot{}
			}
			call := r.e.Blocks[r.block].Call
			links := v.linksMemo.Get()
			if subSig != nil {
				_ = subSig.Get()
			}
			link := subagents.LinkFor(call, links)
			name := subagents.SubagentName(link.Request.SubagentType)
			if link.Request.Resume != "" {
				name = l10n.L("Resume %s", name)
			}
			desc := link.Request.Description
			if desc == "" {
				desc = l10n.L("Task")
			}
			running := link.State == subagents.TaskState(subagents.Running) || link.State == subagents.TaskState(subagents.Pending)
			prog := v.readSubagentProgress(link.SessionID)
			var facts []string
			switch {
			case link.Run != nil && link.Run.ToolUseCount != nil:
				facts = append(facts, countL(*link.Run.ToolUseCount, l10n.N("%d tool"), l10n.N("%d tools")))
			case running && prog != nil && prog.count > 0:
				facts = append(facts, countL(prog.count, l10n.N("%d tool"), l10n.N("%d tools")))
			}
			if link.Run != nil && link.Run.DurationMs != nil {
				facts = append(facts, subagents.FormatRunDuration(*link.Run.DurationMs))
			}
			if tier := complexityLabels[link.Request.Complexity]; tier != "" {
				facts = append(facts, l10n.T(tier))
			}
			if prog != nil && prog.model != "" {
				facts = append(facts, prog.model)
			}
			out := subagentSnapshot{
				name:      name,
				desc:      link.Request.Description,
				sessionID: link.SessionID,
				state:     link.State,
				running:   running,
				facts:     facts,
				prompt:    link.Request.Prompt,
				report:    link.Report,
			}
			if prog != nil {
				out.tool, out.summary = prog.tool, prog.summary
			}
			if out.desc == "" {
				out.desc = desc
			}
			return out
		}, sameSubagentSnapshot)

		cardLabel := func() string {
			st := snap.Get()
			return st.name + ": " + st.desc
		}
		ui.Column().Role(ui.RoleGroup).Label(cardLabel).Style(
			theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
		).Children(func() {
			ui.Row().Style(s.Gap(k.Px(10)), s.Padding(k.Px(8), k.Px(8), k.Px(8), k.Px(10)), s.Align(s.Center)).Children(func() {
				ui.Box().Style(
					s.Width(k.Px(32)), s.Height(k.Px(32)), s.Radius(k.Px(8)),
					s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				).Children(func() {
					k.Icon("bot", 16, t.MutedForeground)
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.End)).Children(func() {
						kit.TextOf(k, func() string { return snap.Get().name }, 13, 19.5).Style(
							s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.NoShrink(true),
						)
						kit.TextOf(k, func() string { return snap.Get().desc }, 13, 19.5).Style(
							s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1),
						)
					})
					ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
						ui.DynamicOn(func() subagents.TaskState { return snap.Get().state }, func(st subagents.TaskState) {
							v.stateMark(st)
						})
						ui.DynamicOn(func() string { return strings.Join(snap.Get().facts, "\x00") }, func(_ string) {
							for _, f := range snap.Peek().facts {
								k.Text("·", 11.5, 17.25).Style(s.TextColor(t.MutedForeground))
								k.Text(f, 11.5, 17.25).Style(
									s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
								)
							}
						})
					})
					ui.Show(func() bool { st := snap.Get(); return st.running && st.tool != "" }, func() {
						ui.Row().Label(l10n.L("Latest tool")).Style(s.Gap(k.Px(6)), s.MinWidth(0), s.Align(s.Center)).Children(func() {
							k.DynamicIcon(func() string {
								if icon := toolIcons[snap.Get().tool]; icon != "" {
									return icon
								}
								return "wrench"
							}, 12, t.MutedForeground.Alpha(0.7))
							kit.TextOf(k, func() string { return snap.Get().tool }, 11.5, 17.25).Style(
								s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.NoShrink(true),
							)
							kit.TextOf(k, func() string { return snap.Get().summary }, 11.5, 17.25).Style(
								s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.8)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							)
						})
					})
				})
				ui.Show(func() bool { st := snap.Get(); return st.running && st.sessionID != "" && v.env.Controller != nil }, func() {
					StopSubagentButton(k).OnClick(func() {
						if id := snap.Peek().sessionID; id != "" {
							StopSubagent(v.env.Ctx, v.env.Controller, id)
						}
					})
				})
				if v.env.OpenSession != nil {
					ui.Show(func() bool { return snap.Get().sessionID != "" }, func() {
						b := ui.ButtonBase().Label(l10n.L("Open subagent session")).Style(
							s.Direction(s.Horizontal), s.Align(s.Center),
							s.Height(k.Px(28)), s.Gap(k.Px(4)), s.PaddingX(k.Px(8)),
							s.Radius(k.Px(8)), s.NoShrink(true), s.Cursor(s.CursorPointer),
							s.TextColor(t.MutedForeground),
							s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
						).OnClick(func() {
							if id := snap.Peek().sessionID; id != "" {
								v.env.OpenSession(id)
							}
						})
						b.Children(func() {
							k.Text(l10n.L("Open"), 12, 16).Style(s.FontWeight(s.Medium))
							k.Icon("arrow-up-right", 14, s.Color{})
						})
					})
				}
			})
			p := ui.CollapsibleBase(open)
			p.Trigger.Label(l10n.L("Details")).OnChange(func() { v.hold() }).Style(
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Width(s.Fill), s.Height(k.Px(28)), s.Gap(k.Px(4)), s.PaddingX(k.Px(12)),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border), s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Muted.Alpha(0.6)), s.TextColor(t.Foreground)),
			).Children(func() {
				v.chevron(open, 12, s.Color{})
				k.Text(l10n.L("Details"), 11.5, 17.25)
			})
			p.Panel(func(ui.Element) {
				ui.ScrollView().Style(
					s.MaxHeight(k.Px(384)), s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
				).Children(func() {
					ui.Column().Style(s.Padding(k.Px(10), k.Px(12)), s.Gap(k.Px(8))).Children(func() {
						heading := func(str string) ui.Element {
							return k.Text(strings.ToUpper(str), 11, 16.5).Style(
								s.FontWeight(s.Medium), s.LetterSpacing(k.Px(0.275)),
								s.TextColor(t.MutedForeground), s.MarginBottom(k.Px(4)),
							)
						}
						ui.Column().Role(ui.RoleGroup).Label(l10n.L("Prompt")).Children(func() {
							heading(l10n.L("Prompt"))
							kit.TextOf(k, func() string { return snap.Get().prompt }, 12.5, 20).Selectable().Style(s.TextColor(t.Foreground))
						})
						ui.Show(func() bool { return snap.Get().report != "" }, func() {
							ui.Column().Role(ui.RoleGroup).Label(l10n.L("Report")).Selectable().Children(func() {
								heading(l10n.L("Report")).Unselectable()
								markdown.View(func() string { return snap.Get().report }, v.md.Options(k, mdReport))
							})
						})
					})
				})
			})
		})
	})
}

// StopSubagentButton is the small square button that stops a running
// subagent, as the composer's stop is drawn; attach OnClick to handle clicks.
func StopSubagentButton(k *kit.Kit) ui.Element {
	t := k.T
	b := ui.ButtonBase().Label(l10n.L("Stop subagent")).Tooltip(l10n.L("Stop subagent")).Style(
		s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted)),
	)
	b.Group().Children(func() {
		ui.Box().Style(
			s.Width(k.Px(8)), s.Height(k.Px(8)), s.Radius(k.Px(2)),
			s.Background(t.MutedForeground), s.GroupHover(s.Background(t.Foreground)),
		)
	})
	return b
}

// StopSubagent stops a subagent's running turn, as TaskStop does: the
// Daemon then reports the run cancelled to its caller. Interrupting the
// caller leaves a background subagent running.
func StopSubagent(ctx context.Context, ctl *controller.Controller, id string) {
	go func() { _ = ctl.InterruptSession(ctx, id) }()
}

func (v *View) stateMark(state subagents.TaskState) {
	k, t := v.look()
	running := state == "running" || state == "pending"
	color, icon := t.MutedForeground, "circle-dashed"
	switch {
	case running:
		color = t.Info
	case state == "completed":
		color, icon = t.Success, "check"
	case state == "failed":
		color, icon = t.DestructiveForeground, "circle-x"
	case state == "cancelled":
		icon = "circle-slash"
	}
	row := ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center))
	if running {
		row.Role(ui.RoleStatus)
	}
	row.Children(func() {
		if running {
			k.Spinner(12, color)
		} else {
			k.Icon(icon, 12, color)
		}
		k.Text(l10n.T(taskStateLabels[state]), 11.5, 17.25).Style(s.TextColor(color))
	})
}

// SubagentRuns are the runs of the listed subagents the Store knows of,
// by their Session.
func SubagentRuns(store *session.Store, listed []sessions.Summary) map[string]subagents.Run {
	runs := map[string]subagents.Run{}
	for _, s := range listed {
		if s.CallingSessionID == "" {
			continue
		}
		if r, ok := SubagentRun(store, s.SessionID); ok {
			runs[s.SessionID] = r
		}
	}
	return runs
}

// SubagentRun is what the Store knows of one subagent's run, listed yet or
// not: a background Task's subagent reaches the Store through its caller's
// notifications before the Session list is read again.
func SubagentRun(store *session.Store, id string) (subagents.Run, bool) {
	working := ""
	if h := store.Session(id); h != nil {
		working = string(h.WorkingState())
	}
	var summary *subagents.Run
	if sum, ok := store.SubagentInvocationSummary(id); ok {
		summary = subagents.FromSummary(sum)
	}
	return subagents.RunFrom(summary, working)
}

func (v *View) subagentRun(id string) (subagents.Run, bool) {
	if v.env.Controller == nil {
		return subagents.Run{}, false
	}
	return SubagentRun(v.env.Controller.Store(), id)
}

func (v *View) subagentSignal(id string) *ui.Signal[int64] {
	v.subagentMu.Lock()
	defer v.subagentMu.Unlock()
	sig := v.subagentSigs[id]
	if sig == nil {
		sig = ui.NewSignal[int64](0)
		v.subagentSigs[id] = sig
	}
	return sig
}

func (v *View) hasSubagentWatcher(id string) bool {
	v.subagentMu.Lock()
	_, ok := v.subagentSigs[id]
	v.subagentMu.Unlock()
	return ok
}

func (v *View) bumpSubagent(id string) {
	v.subagentMu.Lock()
	sig := v.subagentSigs[id]
	v.subagentMu.Unlock()
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

type subagentProgress struct {
	count   int
	tool    string
	summary string
	model   string
}

func (v *View) readSubagentProgress(id string) *subagentProgress {
	ctl := v.env.Controller
	if id == "" || ctl == nil {
		return nil
	}
	sess := ctl.Store().Session(id)
	if sess == nil {
		return nil
	}
	p := &subagentProgress{}
	var call *transcript.ToolCall
	var n int
	sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) { call, n = transcript.LatestTool(msgs) })
	p.count = n
	if call != nil {
		_, p.tool = transcript.ToolName(call.Use.Name)
		p.summary = transcript.Summary(call)
	}
	if model := sess.Settings().ModelID; model != "" {
		p.model = model
		for _, m := range sess.AvailableModels() {
			if m.ID == model && m.DisplayName != "" {
				p.model = m.DisplayName
			}
		}
	}
	return p
}

// taskTarget is the subagent a TaskOutput or TaskStop call is about, and
// its title, when the transcript reaches it and its Session can be opened.
func (v *View) taskTarget(call *transcript.ToolCall, links *subagents.Links) (id, title string) {
	want := subagents.TaskTarget(call)
	if want == "" || v.env.OpenSession == nil || links == nil {
		return "", ""
	}
	for sessionID, callID := range links.Latest {
		// The Daemon takes the start of an id too.
		if sessionID != want && (len(want) < 8 || !strings.HasPrefix(sessionID, want)) {
			continue
		}
		title = links.ByToolUse[callID].Title
		if ctl := v.env.Controller; title == "" && ctl != nil {
			if sess := ctl.Store().Session(sessionID); sess != nil {
				title = sess.Title()
			}
		}
		return sessionID, title
	}
	return "", ""
}
