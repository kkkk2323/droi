package ownership

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"unicode"

	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

// MaxExtractedPRLinks bounds how many PR links one text extraction returns,
// including links from registered PRLinkParsers.
const MaxExtractedPRLinks = 50

const (
	maxPRLinkURLLength = 2048
	maxPRLinkFieldLen  = 256
	maxPRLinkNumber    = 1_000_000_000
)

type registeredPRLinkParser struct {
	name   string
	parser webhook.PRLinkParser
}

var prLinkParsers struct {
	mu      sync.RWMutex
	entries []registeredPRLinkParser
}

func validPRLinkParserName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func safePRLinkParserName(p webhook.PRLinkParser) (name string, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("PR link parser Name panicked")
		}
	}()
	return p.Name(), nil
}

// RegisterPRLinkParser adds a process-wide PR link parser. Names use lower
// case letters, digits and dashes and must be unique. A parser that panics in
// Name is rejected rather than crashing the Host.
func RegisterPRLinkParser(p webhook.PRLinkParser) error {
	if p == nil {
		return errors.New("PR link parser is nil")
	}
	name, err := safePRLinkParserName(p)
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("PR link parser needs a name")
	}
	if !validPRLinkParserName(name) {
		return fmt.Errorf("PR link parser name %q must use lowercase letters, digits and dashes", name)
	}
	prLinkParsers.mu.Lock()
	defer prLinkParsers.mu.Unlock()
	for _, entry := range prLinkParsers.entries {
		if entry.name == name {
			return fmt.Errorf("PR link parser %q is already registered", name)
		}
	}
	prLinkParsers.entries = append(prLinkParsers.entries, registeredPRLinkParser{name: name, parser: p})
	return nil
}

// RegisteredPRLinkParsers returns the registered parsers in registration order.
func RegisteredPRLinkParsers() []webhook.PRLinkParser {
	entries := parserSnapshot()
	out := make([]webhook.PRLinkParser, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.parser)
	}
	return out
}

// ResetPRLinkParsersForTest clears the parser registry. Tests call it to
// restore the built-in-only state after registering a parser.
func ResetPRLinkParsersForTest() {
	prLinkParsers.mu.Lock()
	defer prLinkParsers.mu.Unlock()
	prLinkParsers.entries = nil
}

func parserSnapshot() []registeredPRLinkParser {
	prLinkParsers.mu.RLock()
	defer prLinkParsers.mu.RUnlock()
	return append([]registeredPRLinkParser(nil), prLinkParsers.entries...)
}

// CleanHTTPURL validates one explicit http or https link: a non-empty host,
// no userinfo, and no whitespace or control characters. It returns the trimmed
// link when valid.
func CleanHTTPURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxPRLinkURLLength {
		return "", false
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "", false
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return raw, true
}

func cleanParserField(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxPRLinkFieldLen {
		return "", false
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", false
		}
	}
	return raw, true
}

// sanitizeParserPRLink keeps one parser result only when it is a complete PR
// link: a positive number, a clean http or https URL, clean repository fields
// and an identity that can match a normalized repository: a URL slug, or a
// native key with a host. A bare NativeKey without a host is rejected because
// it would match the same key on any host.
func sanitizeParserPRLink(name string, in webhook.PRLink) (PRLink, bool) {
	if in.Number <= 0 || in.Number > maxPRLinkNumber {
		return PRLink{}, false
	}
	linkURL, ok := CleanHTTPURL(in.URL)
	if !ok {
		return PRLink{}, false
	}
	platform, ok := cleanParserField(in.Platform)
	if !ok {
		return PRLink{}, false
	}
	nativeKey, ok := cleanParserField(in.NativeKey)
	if !ok {
		return PRLink{}, false
	}
	urlSlug, ok := cleanParserField(in.URLSlug)
	if !ok {
		return PRLink{}, false
	}
	host, ok := cleanParserField(in.Host)
	if !ok || strings.ContainsAny(host, "/\\@") {
		return PRLink{}, false
	}
	ref := normalizeRef(RepoRef{Platform: platform, NativeKey: nativeKey, URLSlug: urlSlug, Host: host})
	if ref.URLSlug == "" && (ref.NativeKey == "" || ref.Host == "") {
		return PRLink{}, false
	}
	return PRLink{Repo: ref, Number: in.Number, URL: linkURL, Parser: name}, true
}

func safeParserParse(p webhook.PRLinkParser, raw string) (link webhook.PRLink, ok bool) {
	defer func() {
		if recover() != nil {
			link, ok = webhook.PRLink{}, false
		}
	}()
	return p.ParsePRLink(raw)
}

func safeParserExtract(p webhook.PRLinkParser, text string) (links []webhook.PRLink) {
	defer func() {
		if recover() != nil {
			links = nil
		}
	}()
	return p.ExtractPRLinks(text)
}

// parserPRLink asks registered parsers, in registration order, for one
// explicit link. A parser that panics or returns an invalid link is skipped.
func parserPRLink(raw string) (PRLink, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return PRLink{}, false
	}
	for _, entry := range parserSnapshot() {
		parsed, ok := safeParserParse(entry.parser, raw)
		if !ok {
			continue
		}
		if link, ok := sanitizeParserPRLink(entry.name, parsed); ok {
			return link, true
		}
	}
	return PRLink{}, false
}
