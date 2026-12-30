// Package extension is what an app built on Droi adds to it: MCP servers
// and hooks for the Daemon, subcommands of its executable, pages beside the
// Sessions, Settings sections, and ways to show tool calls and json-render
// elements. droiapp.Run takes a list of them.
package extension

import (
	"context"

	"github.com/kkkk2323/droid-sdk-go/controller"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

// WebhookProvider, WebhookRequest, WebhookEvent, PRLinkParser and PRLink let
// an app implement a webhook provider or a pull request link parser importing
// only this package. They are aliases of package webhook's types.
type (
	WebhookProvider = webhook.Provider
	WebhookRequest  = webhook.Request
	WebhookEvent    = webhook.Event
	PRLinkParser    = webhook.PRLinkParser
	PRLink          = webhook.PRLink
)

// Extension is one app's additions. Every field is optional.
type Extension struct {
	// Name is the extension's, for logs.
	Name string
	// Overlay is what it adds to the Runtime Overlay, read each time the
	// Daemon starts: MCP servers, hooks, environment and models. A server
	// the app's own executable runs is {"type": "stdio", "command":
	// h.Executable(), "args": [a command of Commands]}; h.Executable() is ""
	// under go run. h.RestartDaemon() applies a change.
	Overlay func(h *host.Host) host.OverlayOptions
	// Start runs once this computer's Host has started, in the app and in
	// `<app> host`, on a goroutine of its own: the app's background work,
	// such as keeping the credential it handed the Host current. ctx ends
	// when the app quits.
	Start func(ctx context.Context, h *host.Host)
	// HiddenTools are droid's tools it leaves out of every Session, the
	// Clients' and the Host's own, read at every Session start: tool ids
	// ("WebSearch"), llm ids or MCP selectors ("mcp:<server>/<tool>"), from
	// droid 1.2.0. An extension that serves a tool of its own in place of
	// one of droid's hides droid's while its own is there.
	HiddenTools func(h *host.Host) []string
	// SystemPrompt is added to the System Prompt Addition at every Session
	// start, after the one Settings holds: how to use its tools, say.
	SystemPrompt func() string
	// Commands are subcommands of the app's executable, by name, run in
	// place of the window with what follows the name; each returns the exit
	// code. Droi's own (memory-server, memory-hook, daemon-anchor, host)
	// cannot be taken.
	Commands map[string]func(args []string) int
	// Pages are shown in the sidebar under Automations, in this order.
	Pages []Page
	// SettingsTabs are Settings sections, after the sections of their group.
	SettingsTabs []SettingsTab
	// ToolViews show the calls of tools by name, as the Daemon names them
	// ("corp-db___query" for the query tool of the MCP server corp-db).
	ToolViews map[string]sessionview.ToolView
	// Components draw json-render element types of their own, by type. The
	// model learns of them from SystemPrompt.
	Components map[string]sessionview.Component
	// Icons are SVG icons drawn as Lucide's, by name, for Pages,
	// SettingsTabs and ToolViews (package icons).
	Icons map[string][]byte
	// WebhookProviders are inbound webhook providers this app adds to Droi's
	// Automations. Register fails for duplicate, empty, invalid or reserved
	// names and skips that provider with a log line.
	WebhookProviders []webhook.Provider
	// PRLinkParsers recognize pull request links in a Workstream's tasks and
	// agent reports beyond the built-in GitHub, GitLab and Codeup links, for
	// ownership and the PR panel. Register fails for duplicate, empty,
	// invalid or panicking names and skips that parser with a log line.
	PRLinkParsers []webhook.PRLinkParser
	// Chinese are the Chinese words of its own texts, by English key (l10n.Add).
	Chinese map[string]string
	// SignIn mounts the sign-in view, in place of Droi's sign-in page, while
	// this computer's Host has nothing to authenticate with: no Factory login
	// and no API key. It fills the window between the top strip and the Settings
	// button; once it hands the Host a credential (env.Host.SetAPIKey), the
	// app shows. The first extension's is used.
	SignIn func(env Env)
}

// Page is a page of the main panel, opened from the sidebar.
type Page struct {
	// ID tells the page from the others; Label and Icon (a name of package
	// icons) are its sidebar row.
	ID, Label, Icon string
	// View mounts the page under the window's top strip; it fills the panel
	// and scrolls what it needs to.
	View func(env Env)
}

// SettingsTab is a section of Settings.
type SettingsTab struct {
	// ID tells the section from the others, Droi's included; Label and Icon
	// (a name of package icons) are its row. Group is the heading it goes
	// under: one of Droi's ("Personal", "Sessions", "Devices", "System") or
	// a heading of its own, which goes last.
	ID, Label, Icon, Group string
	// NeedsHost leaves the section out while the window shows another
	// computer, whose Host is not this app's.
	NeedsHost bool
	// View mounts the section under its title; kit.Kit's SettingGroup and
	// SettingRow build Droi's rows.
	View func(env Env)
}

// Env is what a Page, SettingsTab or SignIn view mounts with.
type Env struct {
	Kit *kit.Kit
	// Controller is the window's to the Daemon it shows.
	Controller *controller.Controller
	// Host is this computer's; nil while the window shows another computer.
	Host  *host.Host
	Prefs *prefs.Store
	// Ctx ends when the window's insides are built again or the app quits.
	// Inside a mounted view, kit.NewScope() also cancels when the view unmounts.
	Ctx context.Context
	// OpenSession shows a Session.
	OpenSession func(id string)
}
