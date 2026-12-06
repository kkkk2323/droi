package app

import (
	s "github.com/egoist/mygo/style"

	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
)

// usageLook is dashkit's Look, which the Usage tab and the menu bar panel
// draw with: they copy droid-proxy's window, so they use its colors rather
// than the theme's. The Key Pool's sections are its methods.
type usageLook struct{ dashkit.Look }

func (a *App) usageLook() usageLook {
	return usageLook{dashkit.New(a.kit)}
}

// tokensInfo is the info icon whose tooltip turns credits into each
// model's tokens.
func (u usageLook) tokensInfo(tokens string) {
	u.Info(L("In tokens"), tokens, 11)
}

func providerColor(p *dashkit.Palette, class string) s.Color {
	if c, ok := p.Providers[class]; ok {
		return c
	}
	return p.Providers[""]
}
