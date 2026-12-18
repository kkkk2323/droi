package app

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// PrefsKit is the Kit the preferences in p ask for, and sets the language
// they and locale pick: what the Phone App draws its pairing page with
// before it has an App.
func PrefsKit(p *prefs.Store, locale string) *kit.Kit {
	k := kit.NewAppearance(kit.Appearance{
		Theme:   theme.Parse(prefs.Theme.Get(p)),
		Font:    theme.FontChoice(prefs.Font.Get(p)),
		Size:    theme.TextSize(prefs.TextSize.Get(p)),
		Density: theme.Density(prefs.Density.Get(p)),
		Zoom:    prefs.Zoom.Get(p),
		Phone:   true,
	})
	l10n.Set(prefs.Language.Get(p), locale)
	return k
}

// ComputerError is err, from computer.Verify, as the window tells it.
func ComputerError(err error) string { return computerError(err) }

// phoneList is a phone's first page, the Session list, which a Session or
// the New session page is pushed over (ADR 0014): the sidebar, filling the
// screen, under the connection's banner.
func (a *App) phoneList() {
	t := a.kit.T
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(t.Sidebar),
		s.TextColor(t.Foreground),
	).Children(func() {
		ui.Show(func() bool {
			return a.startingUp() && a.statusSig.Get().Failure != nil
		}, func() {
			a.followingStartView()
		}, func() {
			a.banner()
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				a.sidebarView()
			})
		})
	})
	a.newWorkstreamDialog()
	a.workstreamSettingsDialog()
	a.archiveWorkstreamDialog()
	a.renameAgentDialog()
	a.archiveAgentForceDialog()
	a.remoteFilePreviewDialog()
	a.editTaskDialog()
}

// pickImages asks for images to attach, off the UI thread: the app's own
// picker, else the system's file dialog.
func (a *App) pickImages() ([]string, error) {
	if a.cfg.PickImages != nil {
		return a.cfg.PickImages()
	}
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    L("Choose images"),
		Multiple: true,
		Filters:  []mygo.FileFilter{{Name: L("Images"), Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"}}},
	})
}

// phoneEdgeBack lets a finger from the screen's left edge go back to the
// Session list, as UIKit's stacks do: past a third of the way, or flung.
func (a *App) phoneEdgeBack() {
	k := a.kit
	sizeR := ui.Current().Size()
	var (
		held      bool
		startX    float32
		edgeSwipe float32
	)
	ui.Overlay(func() {
		ui.Box().
			Label(L("Back to sessions")).
			DragAxis(s.Horizontal).
			OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					held = true
					startX = ev.Window.X
					edgeSwipe = 0
				case ui.PointerMove:
					if held {
						edgeSwipe = ev.Window.X - startX
					}
				case ui.PointerRelease:
					if held {
						held = false
						edgeSwipe = ev.Window.X - startX
						if edgeSwipe > sizeR.Peek().Width/3 {
							a.Go(Route{Name: "home"})
						}
						edgeSwipe = 0
					}
				case ui.PointerCancel:
					held = false
					edgeSwipe = 0
				}
			}).
			Style(
				s.Position(s.Absolute),
				s.Left(0),
				s.Top(k.Px(56)),
				s.Bottom(0),
				s.Width(k.Px(16)),
			)
	})
}
