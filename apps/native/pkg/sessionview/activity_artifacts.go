package sessionview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// artifactStripDefault is how many pictures a Thinking State's strip shows
// without folding: the latest four and a rest entry, or all pictures up to
// that count.
const artifactStripDefault = 5

func artifactLabel(a thinkingArtifact) string {
	if a.source == "Script" {
		return l10n.L("Picture from Script")
	}
	return l10n.L("Picture from %s", a.source)
}

// thinkingArtifacts is the always-visible strip of pictures the turn produced,
// shown below the header outside the collapsible body. More than five pictures
// fold into one capped row and a bounded, scrollable gallery on demand.
func (v *View) thinkingArtifacts(k *kit.Kit, g *activityGroup) {
	if g == nil || len(g.artifacts) == 0 {
		return
	}
	arts := append([]thinkingArtifact(nil), g.artifacts...)
	if len(arts) <= artifactStripDefault {
		v.artifactStripRow(k, arts)
		return
	}
	expanded := v.flag("artifacts:"+g.key, false)
	ui.Show(func() bool { return expanded.Get() }, func() {
		v.artifactGallery(k, arts, expanded)
	}, func() {
		v.artifactCappedStrip(k, arts, expanded)
	})
}

func (v *View) artifactStripRow(k *kit.Kit, arts []thinkingArtifact) {
	t := k.T
	targetW, targetH := artifactThumbTargets(k)
	ui.Row().Style(
		s.Wrap(true), s.Gap(k.Px(8)), s.PaddingLeft(k.Px(26)), s.MarginTop(k.Px(8)), s.MarginBottom(k.Px(4)),
		s.Align(s.Center),
	).Children(func() {
		for i := range arts {
			a := arts[i]
			entry := v.artifactThumb(a.id, a.img, targetW, targetH)
			v.artifactPicture(k, t, arts, i, entry)
		}
	})
}

func (v *View) artifactCappedStrip(k *kit.Kit, arts []thinkingArtifact, expanded *ui.Signal[bool]) {
	t := k.T
	targetW, targetH := artifactThumbTargets(k)
	n := len(arts)
	hidden := n - (artifactStripDefault - 1)
	base := arts[n-artifactStripDefault]
	entry := v.artifactThumb(base.id, base.img, targetW, targetH)
	label := l10n.L("Show %d more pictures", hidden)

	ui.Row().Style(
		s.Wrap(false), s.Gap(k.Px(8)), s.PaddingLeft(k.Px(26)), s.MarginTop(k.Px(8)), s.MarginBottom(k.Px(4)),
		s.Align(s.Center), s.Height(k.Px(64)),
	).Children(func() {
		stack := ui.ButtonBase().Label(label).Tooltip(label).Focusable().Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Width(k.Px(96)), s.Height(k.Px(64)), s.Shrink(0), s.MinWidth(0), s.Padding(0),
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
					s.Width(k.Px(96)), s.Height(k.Px(64)),
				)
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0),
				s.Width(k.Px(96)), s.Height(k.Px(64)),
				s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, 0.56)),
			).Children(func() {
				k.Text(fmt.Sprintf("+%d", hidden), 17, 22).Style(
					s.FontWeight(s.Semibold), s.TextColor(t.OnFill), s.FontFeatures("tnum"),
				)
			})
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0),
				s.Width(k.Px(96)), s.Height(k.Px(64)),
				s.Radius(k.Px(8)), theme.Border(t.Border),
			)
		})

		for i := n - (artifactStripDefault - 1); i < n; i++ {
			a := arts[i]
			entry := v.artifactThumb(a.id, a.img, targetW, targetH)
			v.artifactPicture(k, t, arts, i, entry)
		}
	})
}

func (v *View) artifactPicture(k *kit.Kit, t *theme.Tokens, arts []thinkingArtifact, idx int, entry *artifactThumbEntry) ui.Element {
	a := arts[idx]
	label := artifactLabel(a)
	return ui.Image(func() ui.ImageSource { return entry.state.Get().bm }).
		Fit(ui.Cover).Label(label).Role(ui.RoleButton).Focusable().Tooltip(l10n.L("Click to enlarge")).
		Hidden(func() bool { return entry.state.Get().failed }).
		Style(
			s.Width(k.Px(96)), s.Height(k.Px(64)), s.Shrink(0), s.MinWidth(0),
			theme.Border(t.Border), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		).OnClick(func() {
		v.zoomArtifacts(arts, idx, entry)
	})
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
