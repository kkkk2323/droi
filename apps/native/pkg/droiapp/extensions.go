package droiapp

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/extension"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/icons"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

// extensions are the app's Extensions, joined for the Host, the window and
// the command line.
type extensions struct {
	list         []extension.Extension
	pages        []extension.Page
	settingsTabs []extension.SettingsTab
	// signIn is the first extension's sign-in page, nil when none has one.
	signIn func(extension.Env)
}

func newExtensions(list []extension.Extension) *extensions {
	x := &extensions{list: list}
	for _, e := range list {
		x.pages = append(x.pages, e.Pages...)
		x.settingsTabs = append(x.settingsTabs, e.SettingsTabs...)
		if x.signIn == nil {
			x.signIn = e.SignIn
		}
	}
	return x
}

// register adds the extensions' icons, words, tool views, json-render
// components, webhook providers and PR link parsers, before anything is
// drawn or the Host starts.
func (x *extensions) register() {
	for _, e := range x.list {
		for name, svg := range e.Icons {
			icons.Register(name, svg)
		}
		if len(e.Chinese) > 0 {
			l10n.Add(e.Chinese)
		}
		for name, v := range e.ToolViews {
			sessionview.RegisterToolView(name, v)
		}
		for typ, draw := range e.Components {
			sessionview.RegisterComponent(typ, draw)
		}
		for _, p := range e.WebhookProviders {
			if err := automations.RegisterWebhookProvider(p); err != nil {
				log.Printf("droi: webhook provider: %v", err)
			}
		}
		for _, p := range e.PRLinkParsers {
			if err := ownership.RegisterPRLinkParser(p); err != nil {
				log.Printf("droi: PR link parser: %v", err)
			}
		}
	}
}

// command is the extensions' subcommand name, nil when none has it.
func (x *extensions) command(name string) func(args []string) int {
	for _, e := range x.list {
		if cmd := e.Commands[name]; cmd != nil {
			return cmd
		}
	}
	return nil
}

// overlay is what the extensions add to h's Runtime Overlay, the first's
// name kept where two give the same.
func (x *extensions) overlay(h *host.Host) host.OverlayOptions {
	var o host.OverlayOptions
	for _, e := range x.list {
		if e.Overlay != nil {
			o = o.Add(e.Overlay(h))
		}
	}
	return o
}

// hiddenTools are the tools the extensions leave out of h's Sessions.
func (x *extensions) hiddenTools(h *host.Host) []string {
	var ids []string
	for _, e := range x.list {
		if e.HiddenTools == nil {
			continue
		}
		for _, id := range e.HiddenTools(h) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// start runs the extensions' Start, each on a goroutine of its own.
func (x *extensions) start(ctx context.Context, h *host.Host) {
	for _, e := range x.list {
		if e.Start != nil {
			go e.Start(ctx, h)
		}
	}
}

// systemPrompt is the extensions' additions to the System Prompt Addition,
// a blank line between them.
func (x *extensions) systemPrompt() string {
	var parts []string
	for _, e := range x.list {
		if e.SystemPrompt == nil {
			continue
		}
		if p := strings.TrimSpace(e.SystemPrompt()); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n\n")
}
