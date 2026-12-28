// Package host is the native app's Host (CONTEXT.md): it starts and watches
// the Daemon, supplies the Factory credential, keeps the Shell settings and
// makes Scratch Workspaces. The window talks to the Daemon directly, so there
// is no Gateway in between: what the Gateway added to frames (the credential,
// the System Prompt Addition) the Host hands to the Controller instead.
package host

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// DefaultMemoryModel is the model Memory Sessions run on (ADR 0011, 0031):
// of the four compared on real Sessions, the one whose summaries kept the
// most of what the user said, at the lowest price.
const DefaultMemoryModel = "claude-haiku-5-5"

// Settings are the Shell settings, in the layout of the Desktop Shell's
// settings.json (apps/desktop/src/main/shell-settings.ts).
type Settings struct {
	RemoteAccess bool    `json:"remoteAccess"`
	DroidPath    *string `json:"droidPath"`
	// DroidKind "droi" starts the Daemon from Droi's droid of
	// DroiDroidVersion with the Key Pool (ADR 0033), as does the Patched
	// Droid's "patched" (ADR 0027); "" from DroidPath or the installed droid.
	DroidKind         string  `json:"droidKind,omitempty"`
	DroiDroidVersion  string  `json:"droiDroidVersion,omitempty"`
	FactoryAPIBaseURL *string `json:"factoryApiBaseUrl"`
	// MagpieEnabled offers the models of a Magpie gateway running on this
	// computer to its Daemon, as custom models in the Runtime Overlay.
	MagpieEnabled      bool    `json:"magpieEnabled"`
	MagpieBaseURL      *string `json:"magpieBaseUrl"`
	AppendSystemPrompt *string `json:"appendSystemPrompt"`
	ScratchFolder      *string `json:"scratchFolder"`
	MemoryEnabled      bool    `json:"memoryEnabled"`
	// MemoryModel writes Session Summaries; MemorySummaryModel keeps the
	// Memory Summary, and is MemoryModel's when unset (ADR 0031).
	MemoryModel        *string `json:"memoryModel"`
	MemorySummaryModel *string `json:"memorySummaryModel,omitempty"`
	PairingToken       string  `json:"pairingToken"`
	ComputerID         string  `json:"computerId"`
	// RelayURL is the Relay Remote Access also meets phones at (ADR 0034),
	// RelayKey its registration key, and RelayID how phones address this
	// computer there.
	RelayURL *string `json:"relayUrl"`
	RelayKey *string `json:"relayKey,omitempty"`
	RelayID  string  `json:"relayId"`
	APIKey   *string `json:"apiKey"`
	Login    *string `json:"login"`
	// Accounts are the ids of the Factory accounts added beside the droid
	// CLI's own; ActiveAccount is the one the Daemon runs as, "" the CLI's.
	Accounts      []string `json:"accounts,omitempty"`
	ActiveAccount string   `json:"activeAccount,omitempty"`
	// VisibleOrgsAdded are the organization ids Droi put in droid's
	// sessionVisibleOrganizationIds, the ones it may take out again.
	VisibleOrgsAdded []string `json:"visibleOrgsAdded,omitempty"`
	// Git holds Git hosting services' non-secret settings. Tokens never go
	// here: they stay in the system keychain or in memory.
	Git *GitSettings `json:"git,omitempty"`
}

// GitSettings are the configured Git hosting services.
type GitSettings struct {
	Codeup *CodeupSettings `json:"codeup,omitempty"`
}

// CodeupSettings are Codeup's non-secret settings. Edition is "central" or
// "region"; Domain is the OpenAPI domain; OrganizationID is required by the
// central edition and filled from a Codeup repository URL when possible.
type CodeupSettings struct {
	Edition        string `json:"edition,omitempty"`
	Domain         string `json:"domain,omitempty"`
	OrganizationID string `json:"organizationId,omitempty"`
}

// SettingsStore keeps Settings in a JSON file created mode 0600; like the
// droid CLI's credentials, the user's home directory is the trust boundary.
type SettingsStore struct {
	mu   sync.Mutex
	file string
	env  func(string) string
	cur  Settings
}

// Codeup returns Codeup's non-secret settings, with defaults filled in.
func (s *SettingsStore) Codeup() CodeupSettings {
	st := s.Get()
	if st.Git == nil || st.Git.Codeup == nil {
		return CodeupSettings{Edition: "central", Domain: "openapi-rdc.aliyuncs.com"}
	}
	c := *st.Git.Codeup
	if c.Edition == "" {
		c.Edition = "central"
	}
	if c.Domain == "" {
		if c.Edition == "region" {
			c.Domain = ""
		} else {
			c.Domain = "openapi-rdc.aliyuncs.com"
		}
	}
	return c
}

// SaveCodeup replaces Codeup's non-secret settings.
func (s *SettingsStore) SaveCodeup(c CodeupSettings) error {
	return s.Update(func(st *Settings) {
		if st.Git == nil {
			st.Git = &GitSettings{}
		}
		cc := c
		st.Git.Codeup = &cc
	})
}

// SetCodeupOrganizationID fills Codeup's organization ID when it is empty,
// as a repository URL provides it.
func (s *SettingsStore) SetCodeupOrganizationID(org string) error {
	org = strings.TrimSpace(org)
	if org == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur.Git != nil && s.cur.Git.Codeup != nil && strings.TrimSpace(s.cur.Git.Codeup.OrganizationID) != "" {
		return nil
	}
	if s.cur.Git == nil {
		s.cur.Git = &GitSettings{}
	}
	if s.cur.Git.Codeup == nil {
		s.cur.Git.Codeup = &CodeupSettings{Edition: "central", Domain: "openapi-rdc.aliyuncs.com"}
	}
	s.cur.Git.Codeup.OrganizationID = org
	return s.saveLocked()
}

// OpenSettings loads the file, creating it with a Pairing Token and a
// computer id when it is new or unreadable.
func OpenSettings(file string, env func(string) string) *SettingsStore {
	if env == nil {
		env = os.Getenv
	}
	s := &SettingsStore{file: file, env: env}
	b, err := os.ReadFile(file)
	loaded := err == nil && json.Unmarshal(b, &s.cur) == nil
	changed := false
	if s.cur.PairingToken == "" {
		s.cur.PairingToken = randomToken()
		changed = true
	}
	if s.cur.ComputerID == "" {
		s.cur.ComputerID = randomUUID()
		changed = true
	}
	if s.cur.RelayID == "" {
		s.cur.RelayID = randomToken()
		changed = true
	}
	if !loaded || changed {
		_ = s.saveLocked()
	}
	return s
}

func (s *SettingsStore) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.cur, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

// Get returns a copy of the settings.
func (s *SettingsStore) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Update changes the settings with fn and saves them.
func (s *SettingsStore) Update(fn func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cur)
	return s.saveLocked()
}

// ResetPairingToken makes a new Pairing Token; phones paired with the old
// one need pairing again.
func (s *SettingsStore) ResetPairingToken() error {
	return s.Update(func(st *Settings) { st.PairingToken = randomToken() })
}

// APIKey is FACTORY_API_KEY, else the stored key.
func (s *SettingsStore) APIKey() string {
	if k := s.env("FACTORY_API_KEY"); k != "" {
		return k
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return deref(s.cur.APIKey)
}

// MemoryModelOrDefault is the model that writes Session Summaries.
func (s Settings) MemoryModelOrDefault() string {
	if m := deref(s.MemoryModel); m != "" {
		return m
	}
	return DefaultMemoryModel
}

// MemorySummaryModelOrDefault is the model that keeps the Memory Summary.
func (s Settings) MemorySummaryModelOrDefault() string {
	if m := deref(s.MemorySummaryModel); m != "" {
		return m
	}
	return s.MemoryModelOrDefault()
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// OptString is nil for an empty or blank string.
func OptString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	t := strings.TrimSpace(s)
	return &t
}

var hostName = regexp.MustCompile(`(?i)^(\[[0-9a-f:.]+\]|[a-z0-9.-]+)$`)

// RelayAddressOf reads a relay address as droi-relay prints it,
// "https://relay.example.com/#key=<key>": the Relay's address, https unless
// it says http, and its registration key, nil without one. "relay.example.com"
// or one with a path is an address too. Both are nil for empty text and for
// what is not a relay address.
func RelayAddressOf(text string) (address, key *string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, nil
	}
	if !regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`).MatchString(t) {
		t = "https://" + t
	}
	u, err := url.Parse(t)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !hostName.MatchString(u.Hostname()) || u.RawQuery != "" {
		return nil, nil
	}
	if f := u.EscapedFragment(); f != "" {
		v, err := url.ParseQuery(f)
		if key = OptString(v.Get("key")); err != nil || key == nil {
			return nil, nil
		}
	}
	out := u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/")
	return &out, key
}

// ScratchFolderOf is what the user typed for the Scratch folder as an
// absolute path, ~ being the home directory; nil for empty or relative.
func ScratchFolderOf(text, home string) *string {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil
	}
	switch {
	case t == "~":
		t = home
	case strings.HasPrefix(t, "~/"):
		t = filepath.Join(home, t[2:])
	}
	if !filepath.IsAbs(t) {
		return nil
	}
	t = filepath.Clean(t)
	return &t
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	const hex = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, c := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hex[c>>4], hex[c&15])
	}
	return string(out)
}
