package sessionview

import (
	"hash/fnv"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func activityWakeBlock(e *transcript.Entry, block int) transcript.Block {
	if e == nil || block < 0 || block >= len(e.Blocks) {
		return transcript.Block{}
	}
	return e.Blocks[block]
}

func stepWakeBlock(step *thinkingStep) transcript.Block {
	if step == nil {
		return transcript.Block{}
	}
	return activityWakeBlock(step.e, step.block)
}

// sameWakeBlockData compares what a Wake step renders: its notices, calls,
// failure state and label/detail, so a streamed notice or call updates it.
func sameWakeBlockData(a, b transcript.Block) bool {
	if a.Kind != transcript.Wake || b.Kind != transcript.Wake ||
		len(a.Notices) != len(b.Notices) || len(a.Calls) != len(b.Calls) {
		return false
	}
	for i := range a.Notices {
		x, y := a.Notices[i], b.Notices[i]
		if x.ID != y.ID || x.Kind != y.Kind || x.Run != y.Run || x.Text != y.Text ||
			x.Status != y.Status || x.CreatedAt != y.CreatedAt || x.Summary != y.Summary {
			return false
		}
		if (x.ExitCode == nil) != (y.ExitCode == nil) || (x.ExitCode != nil && *x.ExitCode != *y.ExitCode) {
			return false
		}
	}
	for i := range a.Calls {
		x, y := a.Calls[i], b.Calls[i]
		if x == y {
			continue
		}
		if x == nil || y == nil || x.Use.ID != y.Use.ID || x.Use.Name != y.Use.Name || x.Result != y.Result {
			return false
		}
	}
	al, ad := transcript.WakeLabel(a)
	bl, bd := transcript.WakeLabel(b)
	return al == bl && ad == bd && transcript.WakeFailed(a) == transcript.WakeFailed(b)
}

// wakeBlockSignature fingerprints what a Wake step shows, including notices
// and calls, so an in-place wake update still changes the activity group.
func wakeBlockSignature(b transcript.Block) uint64 {
	h := fnv.New64a()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	label, detail := transcript.WakeLabel(b)
	write(label)
	write(detail)
	if transcript.WakeFailed(b) {
		write("failed")
	}
	for _, n := range b.Notices {
		write(n.ID)
		write(strconv.Itoa(int(n.Kind)))
		write(n.Run)
		write(n.Text)
		write(n.Status)
		write(strconv.FormatFloat(n.CreatedAt, 'g', -1, 64))
		write(n.Summary)
		if n.ExitCode != nil {
			write(strconv.Itoa(*n.ExitCode))
		} else {
			write("-")
		}
	}
	for _, c := range b.Calls {
		if c == nil {
			write("-")
			continue
		}
		write(c.Use.ID)
		write(c.Use.Name)
		write(transcript.Summary(c))
		write(strconv.Itoa(int(transcript.StateOf(c))))
		if callIsError(c) {
			write("error")
		}
		if c.Result != nil {
			write(string(c.Result.Content))
		}
	}
	return h.Sum64()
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
		ui.Column().Style(s.MarginTop(k.Px(2))).Children(func() {
			for i, call := range b.Calls {
				call := call
				first, last := i == 0, i == len(b.Calls)-1
				ui.Column().Key(call.Use.ID).Children(func() {
					v.scriptRailRow(call, first, last)
				})
			}
		})
	})
}
