package sessionview

import (
	"encoding/json"
	"hash"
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
		if !sameWakeCall(a.Calls[i], b.Calls[i]) {
			return false
		}
	}
	al, ad := transcript.WakeLabel(a)
	bl, bd := transcript.WakeLabel(b)
	return al == bl && ad == bd && transcript.WakeFailed(a) == transcript.WakeFailed(b)
}

func writeWakeString(h hash.Hash64, s string) {
	_, _ = h.Write([]byte(s))
	_, _ = h.Write([]byte{0})
}

func hashWakeCall(h hash.Hash64, c *transcript.ToolCall, depth int) {
	if c == nil {
		writeWakeString(h, "-")
		return
	}
	writeWakeString(h, c.Use.ID)
	writeWakeString(h, c.Use.Name)
	if raw, err := json.Marshal(c.Input); err == nil {
		writeWakeString(h, string(raw))
	} else {
		writeWakeString(h, "!input")
	}
	writeWakeString(h, transcript.Summary(c))
	writeWakeString(h, strconv.Itoa(int(transcript.StateOf(c))))
	writeWakeString(h, strconv.FormatFloat(c.StartedAt, 'g', -1, 64))
	writeWakeString(h, strconv.FormatFloat(c.EndedAt, 'g', -1, 64))
	writeWakeString(h, strconv.FormatBool(c.Lifecycle))
	writeWakeString(h, strconv.Itoa(int(c.Queued)))
	if c.Result != nil {
		writeWakeString(h, string(c.Result.Content))
		if c.Result.IsError != nil {
			writeWakeString(h, strconv.FormatBool(*c.Result.IsError))
		}
	} else {
		writeWakeString(h, "-")
	}
	writeWakeString(h, strconv.Itoa(len(c.Nested)))
	if depth >= 16 {
		writeWakeString(h, "deep")
		return
	}
	for _, nested := range c.Nested {
		hashWakeCall(h, nested, depth+1)
	}
}

func wakeCallSignature(c *transcript.ToolCall) uint64 {
	h := fnv.New64a()
	hashWakeCall(h, c, 0)
	return h.Sum64()
}

func sameWakeCall(a, b *transcript.ToolCall) bool {
	if a == nil || b == nil {
		return a == b
	}
	return wakeCallSignature(a) == wakeCallSignature(b)
}

// wakeBlockSignature fingerprints what a Wake step shows, including notices
// and calls, so an in-place wake update still changes the activity group.
func wakeBlockSignature(b transcript.Block) uint64 {
	h := fnv.New64a()
	label, detail := transcript.WakeLabel(b)
	writeWakeString(h, label)
	writeWakeString(h, detail)
	if transcript.WakeFailed(b) {
		writeWakeString(h, "failed")
	}
	for _, n := range b.Notices {
		writeWakeString(h, n.ID)
		writeWakeString(h, strconv.Itoa(int(n.Kind)))
		writeWakeString(h, n.Run)
		writeWakeString(h, n.Text)
		writeWakeString(h, n.Status)
		writeWakeString(h, strconv.FormatFloat(n.CreatedAt, 'g', -1, 64))
		writeWakeString(h, n.Summary)
		if n.ExitCode != nil {
			writeWakeString(h, strconv.Itoa(*n.ExitCode))
		} else {
			writeWakeString(h, "-")
		}
	}
	for _, c := range b.Calls {
		hashWakeCall(h, c, 0)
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
