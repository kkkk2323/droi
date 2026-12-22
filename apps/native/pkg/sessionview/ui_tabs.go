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
)

// tabsBlock draws a :::tabs container: frameless underline tabs over the
// selected tab's Markdown. The selected index lives in a local signal and
// survives streaming deltas and label changes.
func (v *View) tabsBlock(k *kit.Kit, o *markdown.Options, getSpec func() jsonrender.TabsSpec, streaming func() bool) {
	selected := ui.NewSignal(0)
	specMemo := ui.NewMemoFunc(func() jsonrender.TabsSpec { return getSpec() }, func(a, b jsonrender.TabsSpec) bool {
		return jsonrender.EqualTabs(&a, &b)
	})
	labelsMemo := ui.NewMemoFunc(func() []string {
		spec := specMemo.Get()
		labels := make([]string, len(spec.Tabs))
		for i, tab := range spec.Tabs {
			labels[i] = tab.Label
			if labels[i] == "" {
				labels[i] = l10n.L("Tab %d", i+1)
			}
		}
		return labels
	}, slices.Equal)
	ui.Watch(func() int {
		n := len(labelsMemo.Get())
		sel := selected.Get()
		if n == 0 {
			return 0
		}
		if sel >= n {
			return n - 1
		}
		if sel < 0 {
			return 0
		}
		return sel
	}, func(clamped, _ int) {
		if clamped != selected.Peek() {
			selected.Set(clamped)
		}
	})
	keyMemo := ui.NewMemo(func() string { return fmt.Sprintf("%q", labelsMemo.Get()) })
	ui.DynamicOn(keyMemo.Get, func(_ string) {
		labels := labelsMemo.Peek()
		if len(labels) == 0 {
			return
		}
		t := k.T
		tabEls := make([]ui.Element, len(labels))
		row := ui.Row().Role(ui.RoleTabList).Label(l10n.L("Tabs")).Style(
			s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(k.Px(18)),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
			s.MinWidth(0), s.Wrap(true),
		)
		row.Children(func() {
			for i, label := range labels {
				idx := i
				tab := ui.ButtonBase().Role(ui.RoleTab).Label(label).Checked(func() bool { return selected.Get() == idx })
				tab.Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Padding(k.Px(7), k.Px(2), 0, k.Px(2)), s.Radius(0),
					s.Background(s.Transparent), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.Transparent)),
				)
				tab.OnClick(func() { selected.Set(idx) })
				tab.OnKey(func(ev ui.KeyEvent) bool {
					if ev.Mods != 0 {
						return false
					}
					next := -1
					switch ev.Key {
					case ui.KeyLeft:
						next = (idx - 1 + len(labels)) % len(labels)
					case ui.KeyRight:
						next = (idx + 1) % len(labels)
					case ui.KeyHome:
						next = 0
					case ui.KeyEnd:
						next = len(labels) - 1
					default:
						return false
					}
					if next >= 0 && next < len(tabEls) && tabEls[next].Valid() {
						selected.Set(next)
						tabEls[next].Focus()
					}
					return true
				})
				tab.Children(func() {
					ui.Column().Style(s.Align(s.Center), s.Gap(k.Px(7)), s.MinWidth(0)).Children(func() {
						k.Text(label, 12, 18).Style(
							s.TextColor(func() s.Color {
								if selected.Get() == idx {
									return t.Foreground
								}
								return t.MutedForeground
							}),
							s.FontWeight(func() s.Weight {
								if selected.Get() == idx {
									return s.Semibold
								}
								return s.Medium
							}),
							s.NoWrap(true),
						)
						ui.Box().Style(
							s.Width(s.Fill), s.Height(k.Px(2)), s.NoShrink(true),
							s.Background(func() s.Color {
								if selected.Get() == idx {
									return t.Tint
								}
								return s.Transparent
							}),
						)
					})
				})
				tabEls[idx] = tab
			}
		})
		panel := ui.Column().Role(ui.RoleTabPanel).Label(func() string {
			ls := labelsMemo.Get()
			sel := selected.Get()
			if sel >= 0 && sel < len(ls) {
				return ls[sel]
			}
			return l10n.L("Tabs")
		}).Style(s.PaddingTop(k.Px(4)), s.MinWidth(0), s.AlignSelf(s.Stretch))
		panel.Children(func() {
			ui.DynamicOn(selected.Get, func(idx int) {
				if idx < 0 || idx >= len(labels) {
					return
				}
				v.tabPanel(k, o, specMemo, idx, streaming)
			})
		})
	})
}

func (v *View) tabPanel(k *kit.Kit, o *markdown.Options, specMemo *ui.Memo[jsonrender.TabsSpec], idx int, streaming func() bool) {
	content := ui.NewMemo(func() string {
		spec := specMemo.Get()
		if idx >= 0 && idx < len(spec.Tabs) {
			return spec.Tabs[idx].Content
		}
		return ""
	})
	done := func() bool {
		if !streaming() {
			return true
		}
		spec := specMemo.Get()
		return !spec.Open || idx < len(spec.Tabs)-1
	}
	start := func() bool {
		return ui.Untrack(streaming) && idx == len(specMemo.Peek().Tabs)-1
	}
	v.richReply(k, o, content.Get, done, start)
}
