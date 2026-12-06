package sessionview

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// plainComposer is the plain composer's state.
type plainComposer struct {
	text  *ui.Signal[string]
	input ui.Element
}

// Composer is a plain-text composer in the reading column under the
// transcript, as Droi's looks without its attachments, slash menu and
// settings: Enter sends and Shift+Enter breaks the line; while a turn runs
// Enter queues the message, Cmd+Enter hands it to the running turn and
// Escape stops the turn. The Session's open Prompts stand in for it, or sit
// above it when all are queued question sets.
func (v *View) Composer() {
	v.ensureMounted()
	if v.env.Controller == nil {
		return
	}
	ui.DynamicOn(func() kit.Appearance { return v.kit().Appearance() }, func(_ kit.Appearance) {
		k := v.kit()
		ui.Show(func() bool { return v.sessionSig.Get() != nil }, func() {
			waits := ui.NewMemo(func() bool {
				return WaitsOnUser(v.permsSig.Get(), v.asksSig.Get())
			})
			running := ui.NewMemo(func() bool {
				return v.workingSig.Get() != string(protocol.DroidWorkingStateIdle) || v.compactingSig.Get()
			})
			ready := ui.NewMemo(func() bool {
				return v.loadedSig.Get() || v.hasLoadedSig.Get()
			})
			ui.Shortcut(0, ui.KeyEscape, func() {
				if running.Peek() && !waits.Peek() {
					v.Interrupt()
				}
			})
			Column(k).Style(s.NoShrink(true), s.Padding(0, k.Px(24), k.Px(12), k.Px(24))).Children(func() {
				ui.Show(waits, func() {
					v.Prompts(v.Permissions, v.AskUsers)
				}, func() {
					ui.Show(func() bool { return len(v.asksSig.Get()) > 0 }, func() {
						ui.Box().Key("queued-asks").Style(s.MarginBottom(k.Px(8))).Children(func() {
							v.Prompts(nil, v.AskUsers)
						})
					})
					v.plainComposer(running, ready)
				})
			})
		})
	})
}

func (v *View) plainComposer(running, ready *ui.Memo[bool]) {
	k, t := v.look()
	p := &v.plain
	canSend := ui.NewMemo(func() bool {
		return ready.Get() && strings.TrimSpace(p.text.Get()) != ""
	})
	submit := func(placement protocol.QueuePlacement) bool {
		if !ready.Peek() || strings.TrimSpace(p.text.Peek()) == "" {
			return false
		}
		isRunning := running.Peek()
		switch {
		case !isRunning:
			placement = ""
		case placement == "":
			placement = protocol.QueuePlacementEndOfLoop
		}
		v.Send(p.text.Peek(), nil, placement)
		p.text.Set("")
		return true
	}
	// Keyed, so that the error line coming and going before the text area
	// leaves it its identity, and the keyboard focus with it.
	ui.Column().Key("composer").Role(ui.RoleGroup).Label(l10n.L("Message composer")).Style(s.Gap(k.Px(6))).Children(func() {
		ui.Show(func() bool { return v.errSig.Get() != "" }, func() {
			kit.TextOf(k, v.errSig, 12, 16).Role(ui.RoleStatus).Style(
				s.TextColor(t.DestructiveForeground), s.PaddingX(k.Px(4)),
			)
		})
		ui.Column().Key("card").Style(theme.Surface(t.Background, t.Border, k.Px(16))).Children(func() {
			in := k.TextArea(p.text, l10n.L("Message"), "", kit.AreaStyle{
				Pad:      [4]float32{14, 16, 4, 16},
				Size:     14,
				Line:     24,
				MinLines: 1,
				MaxLines: 8,
				Color:    t.Foreground,
			}).Placeholder(func() string {
				if running.Get() {
					return l10n.L("Queue a message… (⌘↩ inserts it now)")
				}
				return l10n.L("Ask anything")
			}).OnTextKey(func(key ui.TextKey) bool {
				if key.Key != ui.KeyEnter || key.Mods&ui.Shift != 0 {
					return false
				}
				// The key comes with the latest editor buffer text.
				p.text.Set(key.Text())
				placement := protocol.QueuePlacement("")
				if key.Mods&ui.Cmd != 0 {
					placement = protocol.QueuePlacementEndOfTurn
				}
				if submit(placement) {
					key.SetText("")
				}
				return true
			})
			in.Key("message").Ref(&p.input).Disabled(func() bool { return !ready.Get() }).AutoFocus()

			ui.Row().Style(s.Gap(k.Px(4)), s.Padding(k.Px(4), k.Px(8), k.Px(8), k.Px(8))).Children(func() {
				ui.Spacer()
				ui.Show(running, func() {
					stop := k.Button(kit.Secondary, 32, true, l10n.L("Cancel")).Style(s.Radius(k.Px(16))).OnClick(func() {
						v.Interrupt()
					})
					stop.Children(func() {
						ui.Box().Style(s.Width(k.Px(10)), s.Height(k.Px(10)), s.Radius(k.Px(2)), s.Background(t.SecondaryForeground))
					})
					ui.Show(canSend, func() {
						q := k.Button(kit.Primary, 32, true, l10n.L("Queue")).Tooltip(
							l10n.L("Send after this turn (↩); ⌘↩ hands it to the running turn"),
						).Style(s.Radius(k.Px(16))).OnClick(func() {
							submit("")
						})
						q.Children(func() { k.Icon("arrow-up", 16, t.PrimaryForeground) })
					})
				}, func() {
					send := k.Button(kit.Primary, 32, true, l10n.L("Send")).Disabled(func() bool { return !canSend.Get() }).Style(
						s.Radius(k.Px(16)),
					).OnClick(func() {
						submit("")
					})
					send.Children(func() { k.Icon("arrow-up", 16, t.PrimaryForeground) })
				})
			})
		})
	})
}

// quote adds text to the plain composer's message as a Markdown quote, or
// hands it to Env.Quote, and puts the keyboard focus back in the composer.
func (v *View) quote(text string) {
	if v.env.Quote != nil {
		v.env.Quote(text)
		return
	}
	p := &v.plain
	p.text.Set(QuoteText(p.text.Peek(), text))
	if p.input.Valid() {
		p.input.Focus()
	}
}

// QuoteText is message with text added as a Markdown quote, set apart from
// what message holds by a blank line.
func QuoteText(message, text string) string {
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n> ") + "\n\n"
	switch {
	case message == "":
	case strings.HasSuffix(message, "\n\n"):
	case strings.HasSuffix(message, "\n"):
		quoted = "\n" + quoted
	default:
		quoted = "\n\n" + quoted
	}
	return message + quoted
}
