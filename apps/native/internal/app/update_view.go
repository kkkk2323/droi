package app

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/internal/updates"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

// mdNotes is how the release notes read.
var mdNotes = sessionview.MarkdownStyle{Size: 13, Muted: true}

func describeUpdate(st updates.State) string {
	switch st.Status {
	case updates.Checking:
		return L("Checking…")
	case updates.UpToDate:
		return L("Up to date")
	case updates.Available:
		return L("%s is available", st.Version)
	case updates.Downloading:
		return L("Downloading %d%%", st.Percent)
	case updates.Ready:
		return L("%s is installed", st.Version)
	case updates.Failed:
		return st.Message
	}
	return ""
}

func (a *App) checkForUpdate() { go a.cfg.Updater.Check(context.Background()) }
func (a *App) installUpdate()  { go a.cfg.Updater.Install(context.Background()) }
func (a *App) relaunch() {
	if a.cfg.Relaunch != nil {
		a.cfg.Relaunch()
	}
}

func (a *App) updateState() updates.State {
	_ = a.updaterRev()
	if a.cfg.Updater == nil {
		return updates.State{}
	}
	return a.cfg.Updater.State()
}

// RelaunchIfIdle starts the installed update when updates are automatic
// and nobody would notice: no Session is working or waiting for an answer
// and the window is in the background. Drafts are saved as they are typed,
// so none is lost. Otherwise the user restarts from the card or About.
func (a *App) RelaunchIfIdle() bool {
	u := a.cfg.Updater
	if u == nil || !u.Automatic() || u.State().Status != updates.Ready || a.focused() {
		return false
	}
	if len(a.activityNow()) > 0 {
		return false
	}
	a.relaunch()
	return true
}

// updateControl is the About row's control: one button that walks the
// update through check → download → restart, the state written beside it.
func (a *App) updateControl() {
	k, t := a.kit, a.kit.T
	ui.Dynamic(func() {
		st := a.updateState()
		working := st.Status == updates.Checking || st.Status == updates.Downloading
		ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
			if d := describeUpdate(st); d != "" {
				k.Text(d, 12, 16).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground), s.MaxWidth(k.Px(260)), s.MaxLines(2))
			}
			switch st.Status {
			case updates.Available:
				k.SmallButton(kit.Primary, L("Update to %s", st.Version), "arrow-down-to-line").OnClick(a.installUpdate)
			case updates.Ready:
				k.SmallButton(kit.Primary, L("Restart to update"), "").OnClick(a.relaunch)
			default:
				label := L("Check for updates")
				if st.Status == updates.Failed {
					label = L("Try again")
				}
				k.SmallButton(kit.Outline, label, "").Disabled(working).OnClick(a.checkForUpdate)
			}
		})
	})
}

// showsNotes is whether the About row shows a release's notes: while it
// waits, downloads or is installed.
func showsNotes(st updates.State) bool {
	return st.Notes != "" && (st.Status == updates.Available || st.Status == updates.Downloading || st.Status == updates.Ready)
}

// updateNotes are what the release changes, under the About row.
func (a *App) updateNotes(st updates.State) {
	k := a.kit
	ui.Column().Role(ui.RoleGroup).Label(L("Release notes")).Children(func() {
		k.Text(L("What’s new in %s", st.Version), 13, 20).Style(s.FontWeight(s.Medium))
		markdown.View(st.Notes, a.notesMD.Options(k, mdNotes))
	})
}

// cardButton is a corner card's button: smaller than a settings button, so
// the card reads as a note beside the sidebar rather than a dialog.
func (a *App) cardButton(v kit.Variant, label string) ui.Element {
	k, t := a.kit, a.kit.T
	color := t.Foreground
	if v == kit.Primary {
		color = t.PrimaryForeground
	}
	b := k.Button(v, k.Dense(24, 26), false, label).Style(s.PaddingX(k.Px(10)), s.Radius(k.Px(6)))
	b.Children(func() {
		k.Text(label, 12, 16).Style(s.FontWeight(s.Medium), s.TextColor(color))
	})
	return b
}

// updateCard is the corner card once a release waits, downloads or is
// installed; closing it hides that one step.
func (a *App) updateCard() {
	if a.cfg.Updater == nil {
		return
	}
	k, t := a.kit, a.kit.T
	ui.Dynamic(func() {
		st := a.updateState()
		if st.Status != updates.Available && st.Status != updates.Downloading && st.Status != updates.Ready {
			return
		}
		step := string(st.Status) + ":" + st.Version
		if a.updateDismissedSig.Get() == step {
			return
		}
		icon, title := "arrow-down-to-line", L("Droi %s is available", st.Version)
		switch st.Status {
		case updates.Ready:
			icon, title = "refresh-cw", L("Droi %s is ready", st.Version)
		case updates.Downloading:
			title = L("Downloading Droi %s…", st.Version)
		}
		a.cornerCard(L("Update"), icon, func() {
			k.Text(title, 13, 18).Style(s.FontWeight(s.Medium))
			switch st.Status {
			case updates.Downloading:
				ui.Box().Role(ui.RoleProgress).Label(L("Download progress")).Style(
					s.Width(s.Fill), s.Height(k.Px(4)), s.Radius(k.Px(2)),
					s.Background(t.Muted), s.MarginTop(k.Px(8)), s.Overflow(s.Clip),
				).Children(func() {
					ui.Box().Style(
						s.Width(s.Percent(float32(st.Percent))), s.Height(s.Fill),
						s.Radius(k.Px(2)), s.Background(t.Primary),
					)
				})
			case updates.Ready:
				a.cardButton(kit.Primary, L("Restart now")).OnClick(a.relaunch).Style(s.AlignSelf(s.Start), s.MarginTop(k.Px(10)))
			default:
				if a.cfg.Version != "" {
					k.Text(L("You have %s.", a.cfg.Version), 12, 16).Style(s.TextColor(t.MutedForeground), s.MarginTop(k.Px(2)))
				}
				ui.Row().Style(s.Gap(k.Px(4)), s.MarginTop(k.Px(10))).Children(func() {
					a.cardButton(kit.Primary, L("Update")).OnClick(a.installUpdate)
					a.cardButton(kit.Ghost, L("Details")).OnClick(func() { a.Go(Route{Name: "settings", Tab: "about"}) })
				})
				// A quiet link, not a third button: skipping is the rare choice.
				ui.ButtonBase().Label(L("Skip this version")).OnClick(func() {
					prefs.SkippedUpdate.Set(a.prefs, st.Version)
					a.cfg.Updater.Skip(st.Version)
				}).BaseStyle(
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.AlignSelf(s.Start), s.Height(k.Px(24)), s.MarginTop(k.Px(4)),
					s.Cursor(s.CursorPointer), s.TextColor(t.MutedForeground),
					s.Hover(s.TextColor(t.Foreground)),
				).Children(func() {
					k.Text(L("Skip this version"), 12, 16)
				})
			}
		}, func() { a.updateDismissedSig.Set(step) })
	})
}
