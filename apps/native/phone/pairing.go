package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/app"
	"github.com/kkkk2323/droi/apps/native/internal/computer"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

func pairingButton[L ui.StringValue, D ui.BoolValue](k *kit.Kit, v kit.Variant, icon string, label L, disabled D, onClick func()) {
	t := k.T
	b := k.Button(v, 44, false, "").
		Label(label).
		Disabled(disabled).
		OnClick(onClick).
		Style(s.Width(s.Fill), s.FontSize(k.Px(15)))
	b.Children(func() {
		if icon != "" {
			color := t.Foreground
			if v == kit.Primary {
				color = t.PrimaryForeground
			}
			k.Icon(icon, 16, color)
		}
		ui.Text(label)
	})
}

// pairingView is what the window shows while the phone follows no
// computer: the pairing link from Droi → Settings → Remote Access, scanned
// or pasted, and the computers paired before.
func (p *phone) pairingView(k *kit.Kit) {
	t := k.T
	c := ui.Current()
	scope := kit.NewScope()

	ui.Watch(k.Appearance, func(_, _ kit.Appearance) {
		ut := k.UITheme(c.Theme())
		// The bands past the safe area take the root's colour: the page's.
		ut.Background = k.T.Background
		c.SetTheme(ut)
	})

	link := ui.NewSignal("")
	checking := ui.NewSignal(false)
	errMsg := ui.NewSignal("")
	remembered := kit.Subscribe(
		func() []computer.Paired { return computer.Remembered(p.prefs) },
		p.prefs.OnChange,
		slices.Equal,
	)

	verify := p.verifyFn
	if verify == nil {
		verify = func(ctx context.Context, raw string) (computer.Paired, error) {
			return computer.Verify(ctx, raw, "")
		}
	}
	scan := p.scanFn
	if scan == nil {
		scan = scanQR
	}

	pair := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || checking.Peek() {
			return
		}
		checking.Set(true)
		errMsg.Set("")
		scope.Go(func(parent context.Context) {
			ctx, cancel := context.WithTimeout(parent, 15*time.Second)
			defer cancel()
			paired, err := verify(ctx, raw)
			scope.Post(func() {
				checking.Set(false)
				if err != nil {
					errMsg.Set(app.ComputerError(err))
					return
				}
				link.Set("")
				computer.Follow(p.prefs, paired)
				p.show(&paired)
			})
		})
	}

	ui.ScrollView().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(t.Background),
		s.TextColor(t.Foreground),
	).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(k.Px(48), k.Px(24), k.Px(24), k.Px(24)),
			s.Gap(k.Px(16)),
		).Children(func() {
			k.Text(l10n.L("Pair with a computer"), 22, 28).
				Role(ui.RoleHeading).
				Style(s.FontWeight(s.Semibold))
			k.Text(l10n.L("Open Droi on your computer and turn on Settings → Remote Access. Scan its pairing code, or paste its pairing link."), 15, 22).
				Style(s.TextColor(t.MutedForeground))

			pairingButton(k, kit.Primary, "scan-qr-code", l10n.L("Scan QR code"), checking, func() {
				scope.Go(func(context.Context) {
					code, err := scan()
					scope.Post(func() {
						switch {
						case err != nil:
							errMsg.Set(scanError(err))
						case code != "":
							pair(code)
						}
					})
				})
			})

			ui.TextInput(link).
				Placeholder("http://…/#pair=…").
				Keyboard(ui.KeyboardURL).
				Capitalize(ui.CapitalizeNone).
				Autocorrect(false).
				ReturnKey(ui.ReturnGo).
				OnSubmit(func() { pair(link.Peek()) }).
				Label(l10n.L("Pairing link")).
				Style(
					s.Width(s.Fill),
					s.Height(k.Px(44)),
					s.FontSize(k.Px(15)),
					s.Radius(k.Px(10)),
					theme.Border(t.Input),
					s.PaddingX(k.Px(12)),
					s.MarginTop(k.Px(8)),
				)

			pairingButton(
				k,
				kit.Outline,
				"",
				func() string {
					if checking.Get() {
						return l10n.L("Checking the link…")
					}
					return l10n.L("Connect")
				},
				func() bool {
					return strings.TrimSpace(link.Get()) == "" || checking.Get()
				},
				func() { pair(link.Peek()) },
			)

			ui.Show(func() bool { return errMsg.Get() != "" }, func() {
				kit.TextOf(k, errMsg, 14, 20).
					Role(ui.RoleStatus).
					Style(s.TextColor(t.DestructiveForeground))
			})

			ui.Show(func() bool { return len(remembered.Get()) > 0 }, func() {
				k.Text(l10n.L("Paired computers"), 13, 18).Style(
					s.FontWeight(s.Medium),
					s.TextColor(t.MutedForeground),
					s.MarginTop(k.Px(16)),
				)
				ui.For(remembered, func(pc computer.Paired) string { return pc.ID }, func(pc computer.Paired) {
					name := pc.Name
					if name == "" {
						name = pc.Gateway
					}
					ui.Row().Key(pc.ID).Style(s.Width(s.Fill), s.Gap(k.Px(8)), s.Align(s.Center)).Children(func() {
						ui.ButtonBase().Label(name).OnClick(func() {
							computer.Follow(p.prefs, pc)
							p.show(&pc)
						}).Style(
							s.Direction(s.Horizontal),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.Grow(1),
							s.MinWidth(0),
							s.Height(k.Px(52)),
							s.PaddingX(k.Px(12)),
							s.Gap(k.Px(10)),
							s.Radius(k.Px(10)),
							theme.Border(t.Border),
						).Children(func() {
							k.Icon("laptop", 16, t.MutedForeground)
							k.Text(name, 15, 22).Style(s.SingleLine(true), s.Shrink(1))
						})
						k.IconButton("trash", l10n.L("Forget %s", name), 44).OnClick(func() {
							computer.Forget(p.prefs, pc.ID)
							remembered.Set(computer.Remembered(p.prefs))
						})
					})
				})
			})
		})
	})
}

func scanError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return l10n.L("The camera closed before it read a code.")
	}
	return l10n.L("Could not scan: %s", err.Error())
}
