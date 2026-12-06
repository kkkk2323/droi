package sessionview

import (
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// PastedCardOptions configures a PastedCard.
type PastedCardOptions struct {
	Text string
	// Action is the link under the title, nil for none.
	Action func() string
	// Expanded, optional, is the disclosure state when Action opens the text.
	Expanded ui.Reader[bool]
	// OnAction runs when Action is clicked.
	OnAction func()
	// Remove labels the button that removes the card, "" for none.
	Remove string
	// OnRemove runs when the remove button is clicked.
	OnRemove func()
}

// PastedCard is a pasted text's card, as tall as an attached image: a
// document, the text's first line and its size.
func PastedCard(k *kit.Kit, o PastedCardOptions) ui.Element {
	t := k.T
	title := pasted.Title(o.Text)
	if title == "" {
		title = l10n.L("Pasted text")
	}
	size := countL(utf8.RuneCountInString(o.Text), l10n.N("%d character"), l10n.N("%d characters"))
	if n := pasted.Lines(o.Text); n > 1 {
		size = countL(n, l10n.N("%d line"), l10n.N("%d lines"))
	}
	return ui.Row().Role(ui.RoleGroup).Label(l10n.L("Pasted text, %s", size)).Style(
		s.Width(k.Px(240)), s.MaxWidth(s.Percent(100)), s.Height(k.Px(64)),
		s.Gap(k.Px(10)), s.Padding(0, k.Px(12), 0, k.Px(10)),
		theme.Surface(t.Background, t.Border, k.Px(8)),
	).Children(func() {
		ui.Box().Style(
			s.Width(k.Px(40)), s.Height(k.Px(40)), s.Radius(k.Px(6)),
			s.Background(t.Secondary), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			k.Icon("file-text", 18, t.MutedForeground)
		})
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(k.Px(2))).Children(func() {
			k.Text(title, 13, 18).Tooltip(title).Style(
				s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true),
			)
			ui.Row().Style(s.Gap(k.Px(4))).Children(func() {
				k.Text(size, 11.5, 16).Style(
					s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
				)
				if o.Action == nil {
					return
				}
				k.Text("·", 11.5, 16).Style(s.TextColor(t.MutedForeground))
				b := ui.ButtonBase().Label(o.Action).Style(
					s.Cursor(s.CursorPointer), s.Shrink(1), s.MinWidth(0),
					s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
				)
				if o.Expanded != nil {
					b.Expanded(o.Expanded.Get)
				}
				if o.OnAction != nil {
					b.OnClick(o.OnAction)
				}
				b.Children(func() {
					kit.TextOf(k, o.Action, 11.5, 16).Style(s.FontWeight(s.Medium), s.SingleLine(true))
				})
			})
		})
		if o.Remove == "" {
			return
		}
		x := ui.ButtonBase().Label(o.Remove).Style(
			s.Width(k.Px(20)), s.Height(k.Px(20)),
			theme.Surface(t.Background, t.Border, k.Px(10)),
			s.Position(s.Absolute), s.Top(-k.Px(6)), s.Right(-k.Px(6)),
			s.Align(s.Center), s.Justify(s.Center),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: t.ShadowFaint}),
			s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
		)
		if o.OnRemove != nil {
			x.OnClick(o.OnRemove)
		}
		x.Children(func() { k.Icon("x", 12, s.Color{}) })
	})
}
