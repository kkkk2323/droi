package sessionview

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// artifactStripDefault is the most cells one strip row shows without
// folding: at the reading width, the latest four pictures and a rest entry,
// or all pictures up to five.
const artifactStripDefault = 5

func artifactLabel(a thinkingArtifact) string {
	if a.source == "Script" {
		return l10n.L("Picture from Script")
	}
	return l10n.L("Picture from %s", a.source)
}

// artifactStripSlots is how many 96x64 cells fit in one row of availW DIPs:
// no fewer than two and no more than the five the strip shows without
// folding. An unmeasured or degenerate width keeps the default.
func artifactStripSlots(availW, tileW, gap float32) int {
	if availW <= 0 || tileW <= 0 {
		return artifactStripDefault
	}
	slots := int(math.Floor(float64((availW + gap) / (tileW + gap))))
	if slots < 2 {
		return 2
	}
	if slots > artifactStripDefault {
		return artifactStripDefault
	}
	return slots
}

// thinkingArtifacts is the always-visible strip of pictures the turn produced,
// shown below the header outside the collapsible body. More pictures than fit
// in one row fold into a +N cell and the latest thumbnails; the bounded,
// scrollable gallery holds every picture on demand.
func (v *View) thinkingArtifacts(k *kit.Kit, g *activityGroup) {
	if g == nil || len(g.artifacts) == 0 {
		return
	}
	arts := append([]thinkingArtifact(nil), g.artifacts...)
	expanded := v.flag("artifacts:"+g.key, false)
	ui.Show(func() bool { return expanded.Get() }, func() {
		v.artifactGallery(k, arts, expanded)
	}, func() {
		v.artifactCappedStrip(k, arts, expanded)
	})
}

func (v *View) artifactCappedStrip(k *kit.Kit, arts []thinkingArtifact, expanded *ui.Signal[bool]) {
	t := k.T
	targetW, targetH := artifactThumbTargets(k)
	tileW, gap, leftPad := k.Px(96), k.Px(8), k.Px(26)

	row := ui.Row().Style(
		s.Width(s.Fill), s.Wrap(false), s.Gap(gap), s.PaddingLeft(leftPad),
		s.MarginTop(k.Px(8)), s.MarginBottom(k.Px(4)),
		s.Align(s.Center), s.Height(k.Px(64)),
	)
	size := row.Size()
	win := ui.Current().Size()
	slots := ui.NewMemo(func() int {
		w := size.Get().Width
		if w <= 0 {
			// Before layout gives the row its width, estimate the reading
			// column's width from the window so narrow windows do not decode
			// thumbnails that will not fit once the row is measured.
			if ww := win.Get().Width; ww > 0 {
				col := min(ww-2*scrollGutter, k.Px(ColumnWidth)) - 2*k.Px(24)
				w = col
			}
		}
		if w <= 0 {
			return artifactStripDefault
		}
		return artifactStripSlots(w-leftPad, tileW, gap)
	})

	visibleKey := func(n int) string {
		first := max(len(arts)-n, 0)
		var b strings.Builder
		for i := first; i < len(arts); i++ {
			b.WriteString(arts[i].id)
			b.WriteByte(0)
		}
		return b.String()
	}
	ui.Watch(func() string { return visibleKey(slots.Get()) }, func(_, before string) {
		if before == "" {
			return
		}
		// A narrower row or a folded append hides pictures that were shown;
		// drop only those, so a collapsed strip keeps exactly its visible
		// thumbnails cached.
		first := max(len(arts)-slots.Peek(), 0)
		live := make(map[string]struct{}, len(arts)-first)
		for i := first; i < len(arts); i++ {
			live[arts[i].id] = struct{}{}
		}
		for i := range arts {
			id := arts[i].id
			if _, ok := live[id]; ok {
				continue
			}
			entry := v.thumbCache[id]
			if entry == nil {
				continue
			}
			if entry.job != nil {
				entry.job.canceled.Store(true)
				entry.job = nil
			}
			delete(v.thumbCache, id)
			if p := v.zoomPending; p != nil && p.id == id {
				v.zoomPending = nil
			}
		}
	})

	row.Children(func() {
		ui.DynamicOn(slots.Get, func(n int) {
			first := max(len(arts)-n, 0)
			if len(arts) > n {
				base := arts[first]
				entry := v.artifactThumb(base.id, base.img, targetW, targetH)
				hidden := len(arts) - (n - 1)
				label := l10n.L("Show %d more pictures", hidden)

				stack := ui.ButtonBase().Label(label).Tooltip(label).Focusable().Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Width(tileW), s.Height(k.Px(64)), s.Shrink(0), s.MinWidth(0), s.Padding(0),
					s.Position(s.Relative), s.Overflow(s.Clip), s.Radius(k.Px(8)),
					s.Background(t.Muted), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				).OnClick(func() {
					expanded.Set(true)
					v.hold()
				})
				stack.Children(func() {
					ui.Image(func() ui.ImageSource { return entry.state.Get().bm }).
						Fit(ui.Cover).
						Hidden(func() bool { return entry.state.Get().failed }).
						Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0),
							s.Width(tileW), s.Height(k.Px(64)),
						)
					ui.Box().Style(
						s.Position(s.Absolute), s.Left(0), s.Top(0),
						s.Width(tileW), s.Height(k.Px(64)),
						s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.56)),
					).Children(func() {
						k.Text(fmt.Sprintf("+%d", hidden), 17, 22).Style(
							s.FontWeight(s.Semibold), s.TextColor(t.OnFill), s.FontFeatures("tnum"),
						)
					})
					ui.Box().Style(
						s.Position(s.Absolute), s.Left(0), s.Top(0),
						s.Width(tileW), s.Height(k.Px(64)),
						s.Radius(k.Px(8)), theme.Border(t.Border),
					)
				})
				first++
			}
			for i := first; i < len(arts); i++ {
				a := arts[i]
				entry := v.artifactThumb(a.id, a.img, targetW, targetH)
				v.artifactPicture(k, t, arts, i, entry)
			}
		})
	})
}

func (v *View) artifactPicture(k *kit.Kit, t *theme.Tokens, arts []thinkingArtifact, idx int, entry *artifactThumbEntry) ui.Element {
	a := arts[idx]
	label := artifactLabel(a)
	drag := &imageDragFile{name: a.name, img: a.img}
	el := ui.Image(func() ui.ImageSource { return entry.state.Get().bm }).
		Fit(ui.Cover).Label(label).Role(ui.RoleButton).Focusable().Tooltip(l10n.L("Click to enlarge")).
		Hidden(func() bool { return entry.state.Get().failed }).
		Style(
			s.Width(k.Px(96)), s.Height(k.Px(64)), s.Shrink(0), s.MinWidth(0),
			theme.Border(t.Border), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		)
	v.imageDrag.attach(el, "artifact:"+a.id, func() *imageDragFile {
		st := entry.state.Peek()
		if st.failed || st.bm == nil || entry.bmRev != entry.rev {
			return nil
		}
		return drag
	}, func() {
		v.zoomArtifacts(arts, idx, entry)
	})
	return el
}

func (v *View) artifactGallery(k *kit.Kit, arts []thinkingArtifact, expanded *ui.Signal[bool]) {
	t := k.T
	targetW, targetH := artifactThumbTargets(k)
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.ScrollView().Style(
			s.Width(s.Fill), s.MaxWidth(k.Px(640)), s.MaxHeight(k.Px(216)),
			s.MarginLeft(k.Px(26)), s.MarginTop(k.Px(8)),
			theme.Surface(t.Card.Alpha(0.45), t.Border, k.Px(10)), s.Padding(k.Px(8)),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(k.Px(8))).Children(func() {
				for i := range arts {
					a := arts[i]
					entry := v.artifactThumb(a.id, a.img, targetW, targetH)
					v.artifactPicture(k, t, arts, i, entry)
				}
			})
		})
		v.artifactGalleryControls(k, t, expanded, len(arts))
	})
}

func (v *View) artifactGalleryControls(k *kit.Kit, t *theme.Tokens, expanded *ui.Signal[bool], total int) {
	ui.Row().Style(
		s.Width(s.Fill), s.PaddingLeft(k.Px(26)), s.MarginTop(k.Px(8)), s.Align(s.Center), s.Gap(k.Px(10)),
	).Children(func() {
		label := l10n.L("Show less")
		b := ui.ButtonBase().Label(label).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Height(k.Px(24)), s.Gap(k.Px(4)),
			s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)), s.Radius(k.Px(8)),
			s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
			s.Hover(s.TextColor(t.Foreground), s.Background(t.Muted.Alpha(0.6))),
		).OnClick(func() {
			expanded.Set(false)
			v.hold()
		})
		b.Children(func() {
			icon := k.Icon("chevron-down", 12, t.MutedForeground)
			icon.Style(s.Rotate(180))
			k.Text(label, 11.5, 16.5)
		})
		k.Text(l10n.L("%d pictures total", total), 12, 20).Style(
			s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
		)
	})
}

// clearArtifactFlags drops every artifact gallery's open flag, for Release.
func clearArtifactFlags(flags map[string]*ui.Signal[bool]) {
	for key := range flags {
		if strings.HasPrefix(key, "artifacts:") {
			delete(flags, key)
		}
	}
}

// pruneArtifactFlags drops the open flags of Thinking States that left the
// transcript, so long Sessions do not keep a signal per past group.
func (v *View) pruneArtifactFlags(rows []transcriptRow) {
	has := false
	for key := range v.flags {
		if strings.HasPrefix(key, "artifacts:") {
			has = true
			break
		}
	}
	if !has {
		return
	}
	live := make(map[string]struct{})
	for i := range rows {
		r := &rows[i]
		if r.kind == rowActivitySummary && r.activity != nil {
			live[r.activity.key] = struct{}{}
		}
	}
	for key := range v.flags {
		if groupKey, ok := strings.CutPrefix(key, "artifacts:"); ok {
			if _, ok := live[groupKey]; !ok {
				delete(v.flags, key)
			}
		}
	}
}
