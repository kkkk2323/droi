package sessionview

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/jsonrender"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// richReply draws a reply text reactively, splitting it only when it carries
// render tags or :::tabs. A plain reply mounts Markdown directly.
func (v *View) richReply(k *kit.Kit, o *markdown.Options, src func() string, done func() bool, startStreaming func() bool) {
	needsSplit := ui.NewMemo(func() bool { return jsonrender.NeedsSplit(src()) })
	ui.Show(needsSplit, func() {
		v.replySegmentsReactive(k, o, src, done, startStreaming)
	}, func() {
		markdownText(src, done, o, ui.Untrack(startStreaming))
	})
}

func (v *View) replySegmentsReactive(k *kit.Kit, o *markdown.Options, src func() string, done func() bool, startStreaming func() bool) {
	segsMemo := ui.NewMemoFunc(func() []jsonrender.Segment {
		return jsonrender.SplitReply(src())
	}, segmentsEqual)
	itemsMemo := ui.NewMemoFunc(func() []replySegItem {
		segs := segsMemo.Get()
		items := make([]replySegItem, len(segs))
		for i, seg := range segs {
			item := replySegItem{index: i, kind: seg.Kind, html: seg.HTML, title: seg.Title}
			switch seg.Kind {
			case jsonrender.Markdown:
				item.key = fmt.Sprintf("md:%d", i)
			case jsonrender.Render:
				item.key = fmt.Sprintf("jr:%d", i)
			case jsonrender.Pending:
				item.key = fmt.Sprintf("pending:%d", i)
			case jsonrender.Visualization:
				item.key = fmt.Sprintf("vis:%d:%s", i, visContentHash(seg.HTML))
			case jsonrender.VisualizationPending:
				item.key = fmt.Sprintf("vis-pending:%d", i)
			case jsonrender.Tabs:
				item.key = fmt.Sprintf("tabs:%d", i)
			}
			items[i] = item
		}
		return items
	}, slices.Equal)
	ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
		ui.For(itemsMemo, func(it replySegItem) string { return it.key }, func(it replySegItem) {
			idx := it.index
			switch it.kind {
			case jsonrender.Markdown:
				segText := func() string {
					segs := segsMemo.Get()
					if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.Markdown {
						return segs[idx].Text
					}
					return ""
				}
				segDone := func() bool {
					if done() {
						return true
					}
					segs := segsMemo.Get()
					return idx < len(segs)-1
				}
				start := ui.Untrack(startStreaming) && idx == len(segsMemo.Peek())-1
				markdownText(segText, segDone, o, start)
			case jsonrender.Render:
				ui.DynamicOn(func() *jsonrender.Spec {
					segs := segsMemo.Get()
					if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.Render {
						return segs[idx].Spec
					}
					return nil
				}, func(spec *jsonrender.Spec) {
					if spec != nil {
						renderTree(k, spec)
					}
				})
			case jsonrender.Pending:
				k.Text(l10n.L("Rendering…"), 13, 19.5).Style(s.TextColor(k.T.MutedForeground))
			case jsonrender.Visualization:
				v.visualizationBlock(it.html, it.title)
			case jsonrender.VisualizationPending:
				visualizationPending(k, func() string {
					segs := segsMemo.Get()
					if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.VisualizationPending {
						return segs[idx].Title
					}
					return ""
				})
			case jsonrender.Tabs:
				v.tabsBlock(k, o, func() jsonrender.TabsSpec {
					segs := segsMemo.Get()
					if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.Tabs && segs[idx].Tabs != nil {
						return *segs[idx].Tabs
					}
					return jsonrender.TabsSpec{}
				}, startStreaming)
			}
		})
	})
}

func segmentsEqual(a, b []jsonrender.Segment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Text != b[i].Text || a[i].Raw != b[i].Raw ||
			a[i].HTML != b[i].HTML || a[i].Title != b[i].Title || a[i].Spec != b[i].Spec ||
			!jsonrender.EqualTabs(a[i].Tabs, b[i].Tabs) {
			return false
		}
	}
	return true
}

// toneColors maps a metric tone (or trend when tone is absent) to readable
// text and a faint fill in the current theme.
func toneColors(k *kit.Kit, tone, trend string) (fg, bg s.Color) {
	t := k.T
	if tone == "" {
		switch trend {
		case "up":
			tone = "success"
		case "down":
			tone = "error"
		case "flat":
			tone = "muted"
		}
	}
	switch tone {
	case "success":
		return t.AddedForeground, t.Success.Alpha(0.14)
	case "warning":
		return t.AttentionForeground, t.Attention.Alpha(0.16)
	case "error":
		return t.DestructiveForeground, t.Destructive.Alpha(0.12)
	case "info":
		return t.InfoForeground, t.Info.Alpha(0.12)
	case "muted":
		return t.MutedForeground, t.Muted
	}
	return t.MutedForeground, t.Muted
}

func plotColor(k *kit.Kit, i int) s.Color {
	p := theme.PlotPalette(k.T)
	return p[((i%len(p))+len(p))%len(p)]
}

func plotCardStyle(k *kit.Kit) s.Attr {
	t := k.T
	return theme.Surface(t.Card.Alpha(0.72), t.Border, k.Px(10))
}
