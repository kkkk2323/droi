package sessionview

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// wakeEntry is what woke the Session while no one spoke to it, where it
// woke: one quiet row saying what woke it, which opens to what the Daemon
// told Droid and the calls a background Script made meanwhile.
func (v *View) wakeEntry(e *transcript.Entry) {
	k, t := v.look()
	b := e.Blocks[0]
	label, detail := transcript.WakeLabel(b)
	icon := "braces"
	if n := len(b.Notices); n > 0 {
		icon = "bell"
		if b.Notices[n-1].Kind == transcript.CommandEnded {
			icon = "terminal"
		}
	}
	fg := t.MutedForeground
	if transcript.WakeFailed(b) {
		fg = t.DestructiveForeground
	}
	when := transcript.FormatTimestamp(e.CreatedAt, v.env.Now())
	line := func(chevron func()) {
		k.Icon(icon, 14, fg)
		k.Text(label, 12.5, 18.75).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.NoShrink(true))
		k.Text(detail, 11.5, 17.25).Style(
			s.Font(k.Mono), s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
		)
		k.Text(when, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true))
		if chevron != nil {
			chevron()
		}
	}
	v.column().Role(ui.RoleGroup).Label(label).Style(s.PaddingX(k.Px(24))).Children(func() {
		if !wakeHasDetail(b) {
			ui.Row().Style(
				s.Width(s.Fill), s.Height(k.Px(28)), s.Gap(k.Px(8)),
				s.PaddingX(k.Px(6)), s.MarginLeft(-k.Px(6)), s.Align(s.Center),
			).Children(func() { line(nil) })
			return
		}
		open := v.flag("wake:"+e.ID, false)
		name := label
		if detail != "" {
			name += ": " + detail
		}
		p := v.rowTrigger(open, name)
		p.Trigger.Children(func() {
			line(func() { v.quietChevron(open, 14) })
		})
		p.Panel(func(ui.Element) { v.wakeDetail(b) })
	})
}

func wakeHasDetail(b transcript.Block) bool {
	if len(b.Calls) > 0 {
		return true
	}
	for _, n := range b.Notices {
		if n.Text != "" {
			return true
		}
	}
	return false
}

// wakeDetail is what the Daemon told Droid, and the calls the Script made.
func (v *View) wakeDetail(b transcript.Block) {
	k, t := v.look()
	ui.Column().Style(s.Gap(k.Px(6)), s.MarginY(k.Px(4))).Children(func() {
		for _, n := range b.Notices {
			if n.Text == "" {
				continue
			}
			label := l10n.L("Notification")
			if n.Kind == transcript.CommandEnded {
				label = l10n.L("Output")
			}
			ui.Column().Key(n.ID).Role(ui.RoleGroup).Label(label).Style(
				theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(6)), s.Overflow(s.Clip),
			).Children(func() {
				ui.ScrollView().Style(s.MaxHeight(k.Px(240))).Children(func() {
					k.Text(n.Text, 11.5, 20).Selectable().Style(
						s.Font(k.Mono), s.TextColor(t.MutedForeground), s.Padding(k.Px(6), k.Px(10)),
					)
				})
			})
		}
		if len(b.Calls) == 0 {
			return
		}
		ui.Column().Style(
			s.MarginLeft(k.Px(6)), s.BorderWidth(0, 0, 0, 1), s.BorderColor(t.Border),
			s.PaddingLeft(k.Px(12)), s.Gap(k.Px(2)),
		).Children(func() {
			for _, call := range b.Calls {
				call := call
				sl := &rowSlot{
					key:  call.Use.ID,
					kind: rowCall,
					data: ui.NewSignalFunc(transcriptRow{kind: rowCall, key: call.Use.ID, call: call}, sameTranscriptRow),
				}
				ui.Column().Key(call.Use.ID).Children(func() { v.toolRow(sl) })
			}
		})
	})
}
