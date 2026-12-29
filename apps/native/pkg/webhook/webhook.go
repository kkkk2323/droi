// Package webhook is the shape an app built on Droi adds a webhook
// provider with. It imports only the standard library.
package webhook

import (
	"net/http"
	"net/url"
)

// Request is one inbound webhook request after the Host's size limit.
type Request struct {
	Headers http.Header
	Query   url.Values
	Body    []byte
}

// Event is a normalized event. Every field is untrusted text from the
// external service; the Host cleans, truncates and wraps it.
type Event struct {
	Platform, EventType, Action, Repo, RepoName string
	PRNumber                                    int
	Title, Author, SourceBranch, TargetBranch   string
	HeadSHA, URL, CommentBody, RawPayload       string
	PRKey, EventKey, Summary                    string
	// RepoURL is an optional repository root or clone URL from the provider
	// payload. It helps Codeup and extension providers normalize a repository
	// when the event URL is a UI link with an irregular path.
	RepoURL string
	// Labels and ChangedPaths are optional provider-normalized metadata. The
	// Host cleans, truncates and wraps them as untrusted event data. Built-in
	// GitHub/Codeup webhooks do not provide changed-file lists.
	Labels       []string
	ChangedPaths []string
}

// Provider authenticates and normalizes one external service's webhooks.
type Provider interface {
	// Name is stored in HEARTBEAT.md as webhookProvider: lowercase letters,
	// digits and dashes, unique, and never a reserved built-in name.
	Name() string
	// Label is the editor's name (an English l10n key; Chinese comes from
	// extension.Chinese).
	Label() string
	// Verify only authenticates; it must not parse untrusted payload. It
	// returns the concrete platform ("git" may return "github" or "codeup").
	Verify(secret string, req Request) (platform string, ok bool)
	// Parse normalizes a verified request. relevant=false means the event is
	// ignored on purpose, with ignoreReason.
	Parse(platform string, req Request) (ev Event, relevant bool, ignoreReason string, err error)
}
