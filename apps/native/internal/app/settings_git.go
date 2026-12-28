package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// gitSettingsState is Settings → Git services' typed fields and test state.
type gitSettingsState struct {
	initialized bool
	rev         *ui.Signal[int]
	edition     *ui.Signal[string]
	domain      *ui.Signal[string]
	org         *ui.Signal[string]
	token       *ui.Signal[string]
	busy        *ui.Signal[bool]
	note        *ui.Signal[string]
	testResult  *ui.Signal[gitprovider.TestResult]
}

func (g *gitSettingsState) init(svc *gitprovider.Service) {
	if g.rev == nil {
		g.rev = ui.NewSignal(0)
		g.edition = ui.NewSignal("central")
		g.domain = ui.NewSignal(gitprovider.CodeupDefaultDomain)
		g.org = ui.NewSignal("")
		g.token = ui.NewSignal("")
		g.busy = ui.NewSignal(false)
		g.note = ui.NewSignal("")
		g.testResult = ui.NewSignal(gitprovider.TestResult{})
	}
	if g.initialized || svc == nil {
		return
	}
	c := svc.CodeupSettings()
	g.edition.Set(c.Edition)
	g.domain.Set(c.Domain)
	g.org.Set(c.OrganizationID)
	if st := svc.CodeupStatus(); st.LastTest != nil {
		g.testResult.Set(*st.LastTest)
	}
	g.initialized = true
}

func codeupTestLabel(r gitprovider.TestResult, t *theme.Tokens) string {
	if r.At == "" {
		return ""
	}
	if r.OK {
		return L("Connection works.")
	}
	_, _, label := prReasonVisual(t, r.Reason)
	if label == "" {
		label = L("Connection failed")
	}
	if r.Status > 0 {
		return L("%s (HTTP %d)", label, r.Status)
	}
	return label
}

func (a *App) gitTab() {
	svc := a.cfg.GitProviders
	if svc == nil {
		return
	}
	k, t := a.kit, a.kit.T
	g := &a.settings.git
	g.init(svc)

	bump := func() {
		g.rev.Set(g.rev.Peek() + 1)
	}
	status := func() gitprovider.CodeupStatus {
		_ = g.rev.Get()
		return svc.CodeupStatus()
	}
	saveSettings := func(mut func(*host.CodeupSettings)) {
		c := svc.CodeupSettings()
		mut(&c)
		if err := svc.UpdateCodeupSettings(c); err != nil {
			a.setSettingsErr(err.Error())
			return
		}
		a.setSettingsErr("")
		c = svc.CodeupSettings()
		g.edition.Set(c.Edition)
		g.domain.Set(c.Domain)
		g.org.Set(c.OrganizationID)
		bump()
	}

	a.kit.SettingGroup(L("Codeup"), L("Codeup merge requests are read-only. Droi queries them on this computer; the token is never shown in Sessions, logs or prompts."), func() {
		k.SettingRow(L("Codeup"), L("Show Codeup merge requests in the PR panel and notify the orchestrator when one merges or closes."), func() {
			k.StatusPillWith(
				func() bool { return status().HasToken },
				func() string {
					st := status()
					switch {
					case st.HasToken && st.MemoryOnly:
						return L("Connected this session only")
					case st.HasToken:
						return L("Connected")
					}
					return L("Not connected")
				},
			)
			k.SmallButton(kit.Outline, L("Test connection"), "refresh-cw").OnClick(func() {
				if g.busy.Peek() || !status().HasToken {
					return
				}
				g.busy.Set(true)
				g.note.Set("")
				go func() {
					res := svc.TestCodeup(a.ctx)
					a.post(func() {
						g.testResult.Set(res)
						g.busy.Set(false)
						bump()
					})
				}()
			})
			ui.Show(func() bool { return status().HasToken }, func() {
				k.SmallButton(kit.Destructive, L("Disconnect"), "").OnClick(func() {
					if err := svc.DisconnectCodeup(); err != nil {
						a.setSettingsErr(err.Error())
						return
					}
					a.setSettingsErr("")
					g.testResult.Set(gitprovider.TestResult{})
					g.note.Set(L("Disconnected."))
					bump()
				})
			})
		}, func() {
			ui.Show(func() bool { return g.note.Get() != "" }, func() {
				kit.TextOf(k, g.note.Get, 12, 18).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
			})
			ui.Show(func() bool { return status().MemoryOnly }, func() {
				k.Text(L("The system keychain is unavailable. The token is kept in memory only and is forgotten when Droi quits."), 12, 18).
					Role(ui.RoleStatus).Style(s.TextColor(t.AttentionForeground))
			})
			ui.Show(func() bool { return codeupTestLabel(g.testResult.Get(), t) != "" }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6))).Children(func() {
					kit.TextOf(k, func() string { return codeupTestLabel(g.testResult.Get(), t) }, 12, 18).
						Role(ui.RoleStatus).
						Style(s.TextColor(func() s.Color {
							if g.testResult.Get().OK {
								return t.Success
							}
							return t.DestructiveForeground
						}))
				})
			})
			ui.Show(func() bool { return status().LastError != "" }, func() {
				kit.TextOf(k, func() string {
					_, _, label := prReasonVisual(t, status().LastError)
					if label == "" {
						label = L("Lookup failed")
					}
					return L("Last lookup: %s", label)
				}, 12, 18).Role(ui.RoleStatus).Style(s.TextColor(t.MutedForeground))
			})
		})
	}, func() {
		k.SettingRow(L("Edition"), L("Central is the default openapi-rdc.aliyuncs.com endpoint. Region uses your Codeup instance's API domain."), func() {
			k.FieldSelectWith(L("Codeup edition"),
				func() string { return g.edition.Get() },
				func() []kit.Option {
					return []kit.Option{
						{Value: "central", Label: L("Central")},
						{Value: "region", Label: L("Region")},
					}
				},
				nil,
				func(next string) {
					g.edition.Set(next)
					saveSettings(func(c *host.CodeupSettings) { c.Edition = next })
				},
			)
		}, nil)
		k.SettingRow(L("API domain"), L("HTTPS host name of the Codeup OpenAPI endpoint. The token is sent only to this domain."), nil, func() {
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.Field(g.domain, L("API domain"), "openapi-rdc.aliyuncs.com", true, false).
					Placeholder(func() string {
						if g.edition.Get() == "central" {
							return gitprovider.CodeupDefaultDomain
						}
						return "your-instance.devops.aliyuncs.com"
					}).
					OnSubmit(func() {
						v := g.domain.Peek()
						saveSettings(func(c *host.CodeupSettings) { c.Domain = v })
					})
				k.SmallButton(kit.Outline, L("Save"), "").Label(L("Save domain")).OnClick(func() {
					v := g.domain.Peek()
					saveSettings(func(c *host.CodeupSettings) { c.Domain = v })
				})
			})
		})
		k.SettingRow(L("Organization ID"), L("Filled automatically from the first Codeup repository link. The central edition needs it; Region reads it from the domain."), nil, func() {
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.Field(g.org, L("Organization ID"), "organization ID", true, false).
					OnSubmit(func() {
						v := g.org.Peek()
						saveSettings(func(c *host.CodeupSettings) { c.OrganizationID = v })
					})
				k.SmallButton(kit.Outline, L("Save"), "").Label(L("Save organization ID")).OnClick(func() {
					v := g.org.Peek()
					saveSettings(func(c *host.CodeupSettings) { c.OrganizationID = v })
				})
			})
		})
		k.SettingRow(L("Access token"), L("A Codeup personal access token with read access to code management, merge requests and pipeline runs. Droi stores it in the system keychain and never shows it again."), nil, func() {
			ui.Row().Style(s.Gap(k.Px(8))).Children(func() {
				k.Field(g.token, L("Codeup access token"), "", true, true).
					Placeholder(func() string {
						if status().HasToken {
							return L("•••••••••••• (token stored)")
						}
						return L("Personal access token")
					}).
					OnSubmit(func() {
						tok := strings.TrimSpace(g.token.Peek())
						if tok == "" {
							return
						}
						mem, err := svc.SetCodeupToken(tok)
						if err != nil {
							a.setSettingsErr(err.Error())
							return
						}
						a.setSettingsErr("")
						g.token.Set("")
						if mem {
							g.note.Set(L("The system keychain is unavailable. The token is kept in memory only and is forgotten when Droi quits."))
						} else {
							g.note.Set(L("Token saved in the system keychain."))
						}
						bump()
					})
				k.SmallButton(kit.Primary, L("Save token"), "").Label(L("Save token")).OnClick(func() {
					tok := strings.TrimSpace(g.token.Peek())
					if tok == "" {
						return
					}
					mem, err := svc.SetCodeupToken(tok)
					if err != nil {
						a.setSettingsErr(err.Error())
						return
					}
					a.setSettingsErr("")
					g.token.Set("")
					if mem {
						g.note.Set(L("The system keychain is unavailable. The token is kept in memory only and is forgotten when Droi quits."))
					} else {
						g.note.Set(L("Token saved in the system keychain."))
					}
					bump()
				})
			})
		})
	})
}
