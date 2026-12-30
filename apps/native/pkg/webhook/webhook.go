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

// PRLink is one pull or merge request link normalized by a PRLinkParser.
// Platform, NativeKey, URLSlug and Host identify the repository the link
// belongs to the same way a Provider's Event does. Number must be positive;
// URL must be an http or https link with a host, no credentials and no
// whitespace or control characters. The Host rejects a link that breaks
// these rules.
type PRLink struct {
	Platform  string
	NativeKey string
	URLSlug   string
	Host      string
	Number    int
	URL       string
}

// PRLinkParser recognizes pull request links of a hosting service the built-in
// GitHub, GitLab and Codeup rules do not cover, such as an internal developer
// portal. The Host validates, cleans and caps what it returns: links must use
// http or https without credentials, control characters or whitespace, and
// only the first links of an extraction are kept.
type PRLinkParser interface {
	// Name identifies the parser in logs: lowercase letters, digits and
	// dashes, unique and never empty.
	Name() string
	// ParsePRLink normalizes one explicit link, returning false when it is
	// not one of this service's pull request links.
	ParsePRLink(rawURL string) (PRLink, bool)
	// ExtractPRLinks finds this service's pull request links in free text,
	// such as an agent's report or a task note. It must not return links that
	// are not pull requests.
	ExtractPRLinks(text string) []PRLink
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
