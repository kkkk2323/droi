package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/settingsview"
)

// autonomyLevels are the levels the composer offers, in order.
var autonomyLevels = []string{"off", "low", "medium", "high"}

// pickerState is a model picker's own state while it is open.
type pickerState = settingsview.PickerState

// pickerToolMode is the picker's Tools row, for a Session about to start.
type pickerToolMode = settingsview.ToolModeChoice

// settingsBar is the SessionSettingsBar: the model with its reasoning
// effort, Spec mode toggle, and the autonomy level.
func (v *sessionView) settingsBar(narrowBar func() bool) {
	a := v.a
	cs := &v.composer
	settings := func() session.Settings {
		_ = v.settingsRevSig.Get()
		if sess := v.Session(); sess != nil {
			return sess.Settings()
		}
		return session.Settings{}
	}
	choicesMemo := ui.NewMemoFunc(func() []models.Choice {
		_ = v.settingsRevSig.Get()
		if sess := v.Session(); sess != nil {
			return models.ToChoices(sess.AvailableModels())
		}
		return nil
	}, nil)
	choices := choicesMemo.Get
	update := func(p protocol.UpdateSessionSettingsParams) {
		p.SessionID = v.id
		go func() {
			cl, err := a.ctl.Client()
			if err == nil {
				_, err = cl.UpdateSessionSettings(a.ctx, p)
			}
			if err != nil {
				v.Fail(err)
			}
		}()
	}

	opts := make([]kit.Option, len(autonomyLevels))
	for i, l := range autonomyLevels {
		opts[i] = kit.Option{Value: l, Label: l10n.T(models.AutonomyLabels[l])}
	}

	ui.DynamicOn(narrowBar, func(compact bool) {
		if compact {
			a.modelPickerCompact(cs.modelOpenSig, &cs.picker, choices,
				func() string { return settings().ModelID },
				func() string { return string(settings().ReasoningEffort) },
				func(id string) { update(protocol.UpdateSessionSettingsParams{ModelID: id}) },
				func(e string) {
					update(protocol.UpdateSessionSettingsParams{ReasoningEffort: protocol.ReasoningEffort(e)})
				},
				nil,
			)
		} else {
			a.modelPicker(cs.modelOpenSig, &cs.picker, choices,
				func() string { return settings().ModelID },
				func() string { return string(settings().ReasoningEffort) },
				func(id string) { update(protocol.UpdateSessionSettingsParams{ModelID: id}) },
				func(e string) {
					update(protocol.UpdateSessionSettingsParams{ReasoningEffort: protocol.ReasoningEffort(e)})
				},
				nil,
			)
		}
	})

	// A Mission's Sessions have modes of their own.
	showSpec := func() bool {
		mode := settings().InteractionMode
		return mode == "" || mode == protocol.DroidInteractionModeAuto || mode == protocol.DroidInteractionModeSpec
	}
	ui.Show(showSpec, func() {
		specOn := func() bool { return settings().InteractionMode == protocol.DroidInteractionModeSpec }
		specToggleAs(a.kit, specOn, narrowBar, func() {
			cur := ui.Untrack(settings)
			next := protocol.DroidInteractionModeSpec
			if cur.InteractionMode == protocol.DroidInteractionModeSpec {
				next = protocol.DroidInteractionModeAuto
			}
			update(protocol.UpdateSessionSettingsParams{InteractionMode: next, AutonomyLevel: cur.AutonomyLevel})
		})
	})

	ui.DynamicOn(narrowBar, func(compact bool) {
		val := func() string { return string(settings().AutonomyLevel) }
		optsFn := func() []kit.Option { return opts }
		onSel := func(next string) {
			update(protocol.UpdateSessionSettingsParams{AutonomyLevel: protocol.AutonomyLevel(next)})
		}
		if compact {
			a.kit.QuietIconSelectWith(L("Autonomy"), "shield-check", val, optsFn, onSel)
		} else {
			a.kit.QuietSelectWith(L("Autonomy"), "shield-check", val, optsFn, onSel)
		}
	})
}

// specToggle is the Spec mode switch beside the composer's settings: in
// Spec mode Droid plans with the user before it changes anything.
func specToggle(k *kit.Kit, on func() bool, onClick func()) {
	specToggleAs(k, on, nil, onClick)
}

// specToggleAs is specToggle, with only its icon when iconOnly returns true.
func specToggleAs(k *kit.Kit, on func() bool, iconOnly func() bool, onClick func()) {
	t := k.T
	b := k.QuietTrigger(L("Spec mode"), nil).
		Role(ui.RoleToggleButton).
		Checked(on).
		Tooltip(L("Plan with Droid before it changes anything")).
		OnClick(onClick).
		Style(
			s.TextColor(t.Foreground.Alpha(0.75)),
			s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			s.When(on, s.Background(t.Info.Alpha(0.12)), s.TextColor(t.InfoForeground)),
		)
	b.Children(func() {
		k.Icon("list-checks", 14, s.Color{})
		if iconOnly == nil {
			k.Text("Spec", 13, 19.5).Style(s.SingleLine(true))
		} else {
			ui.Show(func() bool { return !iconOnly() }, func() {
				k.Text("Spec", 13, 19.5).Style(s.SingleLine(true))
			})
		}
	})
}

func (a *App) modelPicker(open *ui.Signal[bool], st *pickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string), tools *pickerToolMode) {
	settingsview.ModelPicker(a.kit, a.prefs, open, st, choices, value, effort, onModel, onEffort, tools)
}

func (a *App) modelPickerCompact(open *ui.Signal[bool], st *pickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string), tools *pickerToolMode) {
	settingsview.ModelPickerCompact(a.kit, a.prefs, open, st, choices, value, effort, onModel, onEffort, tools)
}

func (a *App) modelField(label string, disabled func() bool, open *ui.Signal[bool], st *pickerState, choices func() []models.Choice, value func() string, onModel func(string)) {
	settingsview.ModelField(a.kit, a.prefs, label, disabled, open, st, choices, value, onModel)
}

func contains(list []string, target string) bool {
	for _, x := range list {
		if x == target {
			return true
		}
	}
	return false
}
