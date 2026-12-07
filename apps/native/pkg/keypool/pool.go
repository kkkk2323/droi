// Package keypool is the Key Pool (ADR 0027, 0033): the Factory API keys
// Droi owns for the LLM requests of Droi's droid, the key file its hook
// reads, and the LLM proxy that records those requests and moves droid to
// another key when one runs out. Everything lives in Droi's own data folder
// (Dir); nothing is shared with droid-proxy.
package keypool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/droidhook"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/config"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/diag"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/proxy"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/smartwarm"
)

// sessionIdleTTL is how long an idle session keeps its bound key. Beyond
// this (past Anthropic's 1-hour prompt cache TTL), the session's next
// request picks the pool's best key anew.
const sessionIdleTTL = time.Hour

// Options say where the Key Pool keeps its files and what it talks to.
type Options struct {
	// Dir holds keys.json, the key file and the logs; created mode 0700.
	Dir string
	// Upstream is the Factory API base URL the proxy forwards to.
	Upstream string
	// FactoryHome is the .factory folder whose Sessions the smart cache
	// warming learns from.
	FactoryHome string
	// Sessions lists the Daemon's open Sessions, for cache warming.
	Sessions proxy.SessionStates
	// OnChange hears every change of State.
	OnChange func()
	// ScriptModels reports the model IDs Settings lets use Script in
	// addition to Factory's list; nil adds none.
	ScriptModels func() []string
	// UsageURL replaces Factory's billing endpoint (for tests).
	UsageURL string
}

func (p *Pool) config() *config.Config {
	cfg := config.New()
	if p.opts.Upstream != "" {
		cfg.UpstreamBaseURL = strings.TrimRight(p.opts.Upstream, "/")
		// As the rest of Droi reads an account's usage: off the Factory API
		// base URL in force.
		cfg.UsageAPIURL = cfg.UpstreamBaseURL + "/api/billing/limits"
	}
	if p.opts.UsageURL != "" {
		cfg.UsageAPIURL, cfg.ChatUsageAPIURL = p.opts.UsageURL, ""
	}
	cfg.CacheWarmingModeFile = filepath.Join(p.opts.Dir, "cache-warming.json")
	return cfg
}

// Mode is how the Key Pool picks the key.
type Mode string

const (
	// Auto binds each active session to a key and moves sessions to another
	// key when one runs out, fails, switches pools, or an expiring key needs
	// priority.
	Auto Mode = "auto"
	// Manual keeps the key the user chose; an exhausted key's errors reach
	// the Session.
	Manual Mode = "manual"
)

// Key is one key of the pool as the window shows it: never the key itself.
type Key struct {
	ID      string
	Masked  string
	Current bool
	AddedAt time.Time
	State   keys.KeyState
}

// State is what the Usage page and Settings show.
type State struct {
	Running   bool
	Mode      Mode
	Keys      []Key
	CurrentID string
	// Err is why the proxy is not running, or why the key file is not
	// written.
	Err          string
	CacheWarming *proxy.CacheWarmingStatus
	Events       []diag.Event
}

type storedKey struct {
	Key     string    `json:"key"`
	AddedAt time.Time `json:"addedAt"`
	Plan    string    `json:"plan,omitempty"`
}

type storedPool struct {
	Mode    Mode        `json:"mode"`
	Current string      `json:"current,omitempty"`
	Keys    []storedKey `json:"keys"`
}

type sessionBinding struct {
	key      string
	pool     string
	lastSeen time.Time
}

type keyFileRoutes struct {
	Default  string            `json:"default"`
	Sessions map[string]string `json:"sessions,omitempty"`
}

// Pool is safe for concurrent use.
type Pool struct {
	opts Options

	mu      sync.Mutex
	stored  storedPool
	rotator *keys.KeyRotator
	// idle reads the keys' quota while the proxy is not running; it is
	// never started, so it holds no goroutine.
	idle   *keys.KeyRotator
	px     *proxy.Proxy
	warmer *proxy.CacheWarmer
	sinks  []*diag.FileSink
	cancel context.CancelFunc
	err    string

	sessions      map[string]sessionBinding
	userPreferred bool
	lastWritten   string
	clock         func() time.Time
}

// ErrNoKeys is why Start refuses an empty pool.
var ErrNoKeys = errors.New("the Key Pool has no keys")

// Open reads the pool from opts.Dir; a missing file is an empty pool.
func Open(opts Options) *Pool {
	p := &Pool{opts: opts, stored: storedPool{Mode: Auto}}
	if b, err := os.ReadFile(p.poolFile()); err == nil {
		_ = json.Unmarshal(b, &p.stored)
	}
	if p.stored.Mode != Manual {
		p.stored.Mode = Auto
	}
	return p
}

func (p *Pool) now() time.Time {
	if p.clock != nil {
		return p.clock()
	}
	return time.Now()
}

func (p *Pool) poolFile() string { return filepath.Join(p.opts.Dir, "keys.json") }

// KeyFile is the file the hook of Droi's droid reads the LLM key from.
func (p *Pool) KeyFile() string { return filepath.Join(p.opts.Dir, "llm-key") }

func (p *Pool) logFile(name string) string { return filepath.Join(p.opts.Dir, "logs", name) }

// UsageLog is where the billing window snapshots go, for the spend history.
func (p *Pool) UsageLog() string { return p.logFile("usage.jsonl") }

// KeyID is the id State gives key, which Remove and Use take: for an app
// that puts keys of its own in the pool and takes them out again.
func KeyID(key string) string { return keyID(strings.TrimSpace(key)) }

func keyID(key string) string {
	s := sha256.Sum256([]byte(key))
	return hex.EncodeToString(s[:6])
}

func (p *Pool) changed() {
	if p.opts.OnChange != nil {
		p.opts.OnChange()
	}
}

func (p *Pool) saveLocked() error {
	b, err := json.MarshalIndent(p.stored, "", "  ")
	if err != nil {
		return err
	}
	return droidhook.WritePrivate(p.poolFile(), b)
}

func (p *Pool) keyByIDLocked(id string) string {
	for _, k := range p.stored.Keys {
		if keyID(k.Key) == id {
			return k.Key
		}
	}
	return ""
}

func (p *Pool) currentKeyLocked() string {
	if k := p.keyByIDLocked(p.stored.Current); k != "" {
		return k
	}
	if len(p.stored.Keys) > 0 {
		return p.stored.Keys[0].Key
	}
	return ""
}

func (p *Pool) pruneSessionsLocked(now time.Time) {
	if p.stored.Mode == Manual {
		p.sessions = nil
		return
	}
	for sid, b := range p.sessions {
		if now.Sub(b.lastSeen) > sessionIdleTTL || p.keyByIDLocked(keyID(b.key)) == "" {
			delete(p.sessions, sid)
		}
	}
}

// writeKeyFileLocked writes the default key (or JSON route table when active
// sessions are bound) to KeyFile, skipping disk writes when unchanged.
func (p *Pool) writeKeyFileLocked() error {
	p.pruneSessionsLocked(p.now())
	def := p.currentKeyLocked()
	if def == "" {
		return nil
	}
	var payload []byte
	if len(p.sessions) == 0 {
		payload = []byte(def)
	} else {
		routes := keyFileRoutes{
			Default:  def,
			Sessions: make(map[string]string, len(p.sessions)),
		}
		for sid, b := range p.sessions {
			routes.Sessions[sid] = b.key
		}
		var err error
		payload, err = json.Marshal(routes)
		if err != nil {
			p.err = err.Error()
			return err
		}
	}
	if string(payload) == p.lastWritten {
		return nil
	}
	if err := droidhook.WritePrivate(p.KeyFile(), payload); err != nil {
		p.err = err.Error()
		return err
	}
	p.err = ""
	p.lastWritten = string(payload)
	return nil
}

// useLocked makes key the default key in the key file and persists Current.
func (p *Pool) useLocked(key string) error {
	p.stored.Current = keyID(key)
	if err := p.writeKeyFileLocked(); err != nil {
		return err
	}
	return p.saveLocked()
}

// Configure sets the upstream and the Factory home for the next Start. A
// running proxy with another upstream stops, so the next Start uses it.
func (p *Pool) Configure(upstream, factoryHome string) {
	p.mu.Lock()
	moved := p.px != nil && strings.TrimRight(upstream, "/") != strings.TrimRight(p.opts.Upstream, "/")
	p.opts.Upstream, p.opts.FactoryHome = upstream, factoryHome
	p.mu.Unlock()
	if moved {
		p.Stop()
	}
}

// FactoryScriptModels are the models Factory's feature flags listed for
// Script when the running proxy last relayed them, without the models
// Settings added; false while the proxy is not running or has seen none.
func (p *Pool) FactoryScriptModels() ([]string, bool) {
	p.mu.Lock()
	px := p.px
	p.mu.Unlock()
	if px == nil {
		return nil, false
	}
	return px.FactoryScriptModels()
}

// Len is how many keys the pool has.
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.stored.Keys)
}

// Start writes the key file and starts the proxy; it answers the base URL
// the Daemon's FACTORY_API_BASE_URL points at. Starting a running pool
// answers its URL.
func (p *Pool) Start() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.px != nil {
		return p.px.BaseURL(), nil
	}
	current := p.currentKeyLocked()
	if current == "" {
		p.err = l10n.L("The Key Pool has no key yet. It starts once you add one.")
		return "", ErrNoKeys
	}
	p.lastWritten = ""
	p.sessions = nil
	if err := p.useLocked(current); err != nil {
		return "", err
	}
	cfg := p.config()
	cfg.ApplyCacheWarmingModeFile()

	var list []string
	for _, k := range p.stored.Keys {
		list = append(list, k.Key)
	}
	rotator := keys.NewKeyRotator(cfg, list)
	p.seedPlansLocked(rotator)
	rotator.SetOnRefresh(p.afterUsage)
	p.idle = nil
	usageSink, err := diag.OpenFileSink(p.UsageLog(), 10<<20, -1)
	if err != nil {
		p.err = err.Error()
		return "", err
	}
	rotator.SetUsageLog(usageSink)
	p.sinks = []*diag.FileSink{usageSink}
	px := proxy.NewProxy(cfg.UpstreamBaseURL, rotator, nil)
	px.SetSessionRouter(p)
	px.SetScriptModels(p.opts.ScriptModels)
	rec := px.Recorder()
	rotator.SetOnPlanError(func(masked string, status int, detail string) {
		rec.RecordEvent(diag.Event{Time: time.Now(), Kind: "plan_lookup_failed", Key: masked, Status: status, Detail: detail})
	})
	if sink, err := diag.OpenFileSink(p.RequestLog(), 10<<20, -1); err == nil {
		rec.PersistRequests(sink)
		p.sinks = append(p.sinks, sink)
	}
	if sink, err := diag.OpenFileSink(p.logFile("events.jsonl"), 10<<20, 3); err == nil {
		rec.PersistEvents(sink)
		p.sinks = append(p.sinks, sink)
	}
	base, err := px.Start("127.0.0.1", 0)
	if err != nil {
		p.err = err.Error()
		p.closeSinksLocked()
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	sessions := p.opts.Sessions
	if sessions == nil {
		sessions = noSessions{}
	}
	warmer := proxy.NewCacheWarmer(proxy.CacheWarmingConfigFrom(cfg), rotator, sessions, proxy.MacScreenLock{}, rec)
	if p.opts.FactoryHome != "" {
		advisor := smartwarm.NewAdvisor(filepath.Join(p.opts.FactoryHome, "sessions"))
		warmer.SetSmartAdvisor(advisor)
		if cfg.CacheWarmingMode == proxy.CacheWarmingSmart {
			advisor.Prepare()
		}
	}
	px.SetCacheWarmer(warmer)
	p.rotator, p.px, p.warmer, p.cancel = rotator, px, warmer, cancel
	go func() {
		rotator.FetchAllUsages(ctx)
		rotator.StartRefreshLoop(ctx)
		p.afterUsage()
	}()
	return base, nil
}

// afterUsage keeps an Auto pool's default key pointed at the best available
// key and evicts sessions bound to keys whose pool is no longer usable.
func (p *Pool) afterUsage() {
	p.mu.Lock()
	r := p.rotator
	px := p.px
	if r == nil || px == nil || p.stored.Mode != Auto {
		p.mu.Unlock()
		p.changed()
		return
	}
	p.pruneSessionsLocked(p.now())
	for sid, b := range p.sessions {
		if !r.CanServePool(b.key, b.pool) {
			delete(p.sessions, sid)
		}
	}
	cur := p.currentKeyLocked()
	var want string
	if p.userPreferred {
		want, _ = r.SelectKeyForModel(cur, "", nil)
	} else {
		want, _ = r.SelectKeyForModel("", "", nil)
	}
	switched := false
	if want != "" && want != cur && p.keyByIDLocked(keyID(want)) != "" {
		p.userPreferred = false
		if p.useLocked(want) == nil {
			switched = true
		}
	} else {
		_ = p.writeKeyFileLocked()
	}
	p.mu.Unlock()
	if switched {
		r.NoteKeyUsed(want)
		px.Recorder().RecordEvent(diag.Event{Time: time.Now(), Kind: "key_switched", Key: keys.MaskKey(want), Detail: "updated default key after usage refresh"})
	}
	p.changed()
}

// Route implements proxy.SessionRouter. It keeps each active session bound to
// its key (until idle past sessionIdleTTL, exhausted, pool-mismatched, or
// preempted by an expiring key) while new sessions pick the pool's best key
// (or the user's preferred key after Use in Auto mode).
func (p *Pool) Route(sessionID, presentedKey, model string) (wantKey, pool string, switched bool) {
	p.mu.Lock()
	r := p.rotator
	if r == nil {
		p.mu.Unlock()
		return presentedKey, keys.ModelBillingPool(model), false
	}
	if p.stored.Mode != Auto {
		p.mu.Unlock()
		return presentedKey, keys.ModelBillingPool(model), false
	}
	now := p.now()
	cur := p.currentKeyLocked()

	if sessionID == "" {
		if p.userPreferred && presentedKey == cur {
			wantKey, pool = r.SelectKeyForModel(presentedKey, model, nil)
		} else {
			wantKey, pool = r.SelectKeyForModel("", model, nil)
		}
		if wantKey == "" || p.keyByIDLocked(keyID(wantKey)) == "" {
			wantKey = presentedKey
		}
		var err error
		if wantKey != "" && wantKey != cur {
			if p.userPreferred && presentedKey == cur && wantKey != presentedKey {
				p.userPreferred = false
			}
			err = p.useLocked(wantKey)
		} else {
			err = p.writeKeyFileLocked()
		}
		p.mu.Unlock()
		if wantKey != "" && wantKey != presentedKey && err == nil {
			p.changed()
			return wantKey, pool, true
		}
		return wantKey, pool, false
	}

	b, hasBinding := p.sessions[sessionID]
	active := hasBinding && now.Sub(b.lastSeen) <= sessionIdleTTL && p.keyByIDLocked(keyID(b.key)) != ""
	if active {
		wantKey, pool = r.SelectKeyForModel(b.key, model, nil)
	} else if p.userPreferred && presentedKey == cur {
		wantKey, pool = r.SelectKeyForModel(presentedKey, model, nil)
		if wantKey != "" && wantKey != presentedKey {
			p.userPreferred = false
		}
	} else {
		wantKey, pool = r.SelectKeyForModel("", model, nil)
	}
	if wantKey == "" || p.keyByIDLocked(keyID(wantKey)) == "" {
		wantKey = presentedKey
	}
	if p.sessions == nil {
		p.sessions = make(map[string]sessionBinding)
	}
	p.sessions[sessionID] = sessionBinding{key: wantKey, pool: pool, lastSeen: now}
	defaultChanged := false
	if !p.userPreferred && pool == keys.PoolStandard && wantKey != "" && wantKey != cur {
		p.stored.Current = keyID(wantKey)
		defaultChanged = true
	}
	err := p.writeKeyFileLocked()
	if err == nil && defaultChanged {
		_ = p.saveLocked()
	}
	p.mu.Unlock()
	if defaultChanged || (wantKey != "" && wantKey != presentedKey && err == nil) {
		p.changed()
	}
	return wantKey, pool, err == nil && wantKey != "" && wantKey != presentedKey
}

// EvictAndSwitch implements proxy.SessionRouter. When failedKey hits a runtime
// error (401/403/402/429), it selects a replacement key, evicts sessions bound
// to failedKey so concurrent sessions do not each hit the same wall, binds
// sessionID to the replacement, and updates KeyFile.
func (p *Pool) EvictAndSwitch(sessionID, failedKey, model, _ string, evictAll bool) string {
	p.mu.Lock()
	r := p.rotator
	if r == nil || p.stored.Mode != Auto {
		p.mu.Unlock()
		return ""
	}
	next, nextPool := r.SelectKeyForModel("", model, map[string]struct{}{failedKey: {}})
	if next == "" || next == failedKey || p.keyByIDLocked(keyID(next)) == "" {
		p.mu.Unlock()
		return ""
	}
	for sid, b := range p.sessions {
		if b.key == failedKey && (evictAll || !r.CanServePool(failedKey, b.pool)) {
			delete(p.sessions, sid)
		}
	}
	if sessionID != "" {
		if p.sessions == nil {
			p.sessions = make(map[string]sessionBinding)
		}
		p.sessions[sessionID] = sessionBinding{key: next, pool: nextPool, lastSeen: p.now()}
	}
	defaultChanged := false
	if p.currentKeyLocked() == failedKey {
		p.userPreferred = false
		p.stored.Current = keyID(next)
		defaultChanged = true
	}
	err := p.writeKeyFileLocked()
	if err == nil && defaultChanged {
		_ = p.saveLocked()
	}
	p.mu.Unlock()
	p.changed()
	if err != nil {
		return ""
	}
	return next
}

func (p *Pool) closeSinksLocked() {
	for _, s := range p.sinks {
		_ = s.Close()
	}
	p.sinks = nil
}

// Stop ends the proxy; the key file stays for a Daemon still running.
func (p *Pool) Stop() {
	p.mu.Lock()
	px, warmer, rotator, cancel, sinks := p.px, p.warmer, p.rotator, p.cancel, p.sinks
	p.px, p.warmer, p.rotator, p.cancel, p.sinks = nil, nil, nil, nil, nil
	p.sessions = nil
	p.lastWritten = ""
	p.mu.Unlock()
	if px == nil {
		for _, s := range sinks {
			_ = s.Close()
		}
		return
	}
	cancel()
	warmer.Stop()
	rotator.Stop()
	ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
	_ = px.Shutdown(ctx)
	done()
	// The recorder closes the request and event logs; the usage log is the
	// pool's.
	_ = px.Recorder().Close()
	if len(sinks) > 0 {
		_ = sinks[0].Close()
	}
	p.changed()
}

// Add checks key against Factory's billing endpoint and adds it.
func (p *Pool) Add(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "fk-") || strings.ContainsAny(key, " \t\r\n") {
		return errors.New(l10n.L("A Factory API key starts with fk- and has no spaces."))
	}
	p.mu.Lock()
	if p.keyByIDLocked(keyID(key)) != "" {
		p.mu.Unlock()
		return errors.New(l10n.L("This key is already in the Key Pool."))
	}
	r := p.readerLocked()
	p.mu.Unlock()
	usage, err := r.CheckKey(ctx, key)
	if err != nil {
		code := strings.TrimPrefix(err.Error(), "key probe failed: ")
		if keys.IsInvalidKeyError(code) {
			return errors.New(l10n.L("Factory does not accept this key. Check that you copied the whole key."))
		}
		return errors.New(l10n.L("Droi could not check this key's quota (%s). Check the key and try again.", code))
	}
	p.mu.Lock()
	if p.keyByIDLocked(keyID(key)) != "" {
		p.mu.Unlock()
		return errors.New(l10n.L("This key is already in the Key Pool."))
	}
	// Start, or a Stop and Start, can have replaced r while the key was
	// checked, with a rotator made from the keys stored then.
	p.readerLocked().AddCheckedKey(key, usage)
	p.stored.Keys = append(p.stored.Keys, storedKey{Key: key, AddedAt: time.Now().UTC(), Plan: usage.Plan})
	err = p.saveLocked()
	p.mu.Unlock()
	p.changed()
	return err
}

// Remove takes the key out of the pool. Removing the current key moves the
// key file to another key; the last key cannot be removed while the proxy
// runs, since Droi's droid would have none.
func (p *Pool) Remove(id string) error {
	p.mu.Lock()
	key := p.keyByIDLocked(id)
	if key == "" {
		p.mu.Unlock()
		return nil
	}
	if p.px != nil && len(p.stored.Keys) == 1 {
		p.mu.Unlock()
		return errors.New(l10n.L("The Key Pool needs at least one key while it is on. Add another key before removing this one."))
	}
	kept := p.stored.Keys[:0:0]
	for _, k := range p.stored.Keys {
		if k.Key != key {
			kept = append(kept, k)
		}
	}
	p.stored.Keys = kept
	for sid, b := range p.sessions {
		if b.key == key {
			delete(p.sessions, sid)
		}
	}
	if p.rotator != nil {
		p.rotator.RemoveKey(key)
	}
	if p.idle != nil {
		p.idle.RemoveKey(key)
	}
	var err error
	if p.stored.Current == id {
		p.stored.Current = ""
		p.userPreferred = false
		next := p.currentKeyLocked()
		if p.rotator != nil {
			if want := p.rotator.GetActiveKey(); want != "" {
				next = want
			}
		}
		if next != "" {
			p.stored.Current = keyID(next)
		}
	}
	if p.px != nil {
		err = p.writeKeyFileLocked()
	}
	if err == nil {
		err = p.saveLocked()
	}
	p.mu.Unlock()
	p.changed()
	return err
}

// Use makes the key with id the default key at once. In Auto mode, active
// sessions keep their bound keys and new sessions start on this key until it
// runs out or is preempted by an expiring key. In Manual mode, all requests
// use this key.
func (p *Pool) Use(id string) error {
	p.mu.Lock()
	key := p.keyByIDLocked(id)
	if key == "" {
		p.mu.Unlock()
		return errors.New(l10n.L("This key is no longer in the Key Pool."))
	}
	p.stored.Current = id
	if p.stored.Mode == Auto {
		p.userPreferred = true
	} else {
		p.userPreferred = false
		p.sessions = nil
	}
	var err error
	if p.px != nil {
		err = p.writeKeyFileLocked()
	}
	if err == nil {
		err = p.saveLocked()
	}
	p.mu.Unlock()
	p.changed()
	return err
}

// SetMode switches between Auto and Manual.
func (p *Pool) SetMode(m Mode) error {
	if m != Manual {
		m = Auto
	}
	p.mu.Lock()
	p.stored.Mode = m
	p.userPreferred = false
	if m == Manual {
		p.sessions = nil
	}
	running := p.px != nil
	var err error
	if running && m == Manual {
		err = p.writeKeyFileLocked()
	}
	if err == nil {
		err = p.saveLocked()
	}
	p.mu.Unlock()
	if running && m == Auto {
		p.afterUsage()
		return err
	}
	p.changed()
	return err
}

// RefreshUsage reads every key's usage now.
func (p *Pool) RefreshUsage(ctx context.Context) {
	p.mu.Lock()
	r, running := p.readerLocked(), p.rotator != nil
	p.mu.Unlock()
	r.RefreshNow(ctx)
	if running {
		p.afterUsage()
		return
	}
	p.changed()
}

func (p *Pool) seedPlansLocked(r *keys.KeyRotator) {
	plans := make(map[string]string, len(p.stored.Keys))
	for _, k := range p.stored.Keys {
		if k.Plan != "" {
			plans[k.Key] = k.Plan
		}
	}
	r.SeedPlans(plans)
	r.SetOnPlan(p.savePlan)
}

func (p *Pool) savePlan(key, tier string) {
	p.mu.Lock()
	var changed bool
	for i := range p.stored.Keys {
		if p.stored.Keys[i].Key == key {
			if p.stored.Keys[i].Plan != tier {
				p.stored.Keys[i].Plan = tier
				_ = p.saveLocked()
				changed = true
			}
			break
		}
	}
	p.mu.Unlock()
	if changed {
		p.changed()
	}
}

// readerLocked is the rotator that knows the keys' quota: the running one,
// else the idle one, made with the stored keys on first use.
func (p *Pool) readerLocked() *keys.KeyRotator {
	if p.rotator != nil {
		return p.rotator
	}
	if p.idle == nil {
		var list []string
		for _, k := range p.stored.Keys {
			list = append(list, k.Key)
		}
		p.idle = keys.NewKeyRotator(p.config(), list)
		p.seedPlansLocked(p.idle)
	}
	return p.idle
}

// SetCacheWarmingMode changes the cache warming mode and keeps it.
func (p *Pool) SetCacheWarmingMode(mode string) error {
	p.mu.Lock()
	w := p.warmer
	p.mu.Unlock()
	if w == nil {
		return errors.New(l10n.L("The Key Pool is not running"))
	}
	err := w.SetMode(mode)
	p.changed()
	return err
}

// RequestLog is the file the proxy logs every LLM request to, kept across
// restarts; it is read while the pool is off too.
func (p *Pool) RequestLog() string { return p.logFile("requests.jsonl") }

// Session is what the Key Pool has seen of Session id's model calls since
// it started, and the one under way for it (nil when none is); ok is false
// when it has seen none.
func (p *Pool) Session(id string) (calls diag.SessionCalls, live *diag.LiveCall, ok bool) {
	p.mu.Lock()
	px := p.px
	p.mu.Unlock()
	if px == nil || id == "" {
		return diag.SessionCalls{}, nil, false
	}
	calls, ok = px.Recorder().Session(id)
	for _, l := range px.Live() {
		// The newest, the conversation's own call over a side call (a title,
		// a compaction).
		if l.SessionID == id && (live == nil || l.CallType == "" || live.CallType != "") {
			live = &l
		}
	}
	return calls, live, ok || live != nil
}

// State is a snapshot for the window.
func (p *Pool) State() State {
	p.mu.Lock()
	st := State{Running: p.px != nil, Mode: p.stored.Mode, Err: p.err}
	if cur := p.currentKeyLocked(); cur != "" {
		// The key the key file gets on the next Start, when none was chosen.
		st.CurrentID = keyID(cur)
	}
	stored := append([]storedKey(nil), p.stored.Keys...)
	r, px, w := p.readerLocked(), p.px, p.warmer
	p.mu.Unlock()
	byKey := map[string]keys.KeyState{}
	if r != nil {
		snap := r.Snapshot()
		for i, k := range r.Keys() {
			if i < len(snap) {
				byKey[k] = snap[i]
			}
		}
	}
	for i, k := range stored {
		ks, ok := byKey[k.Key]
		if !ok {
			ks = keys.KeyState{Index: i + 1, Key: keys.MaskKey(k.Key), Status: "no_usage_data"}
		}
		if ks.Plan == "" && k.Plan != "" {
			ks.Plan = k.Plan
		}
		ks.Index = i + 1
		id := keyID(k.Key)
		ks.Active = id == st.CurrentID
		st.Keys = append(st.Keys, Key{ID: id, Masked: keys.MaskKey(k.Key), Current: ks.Active, AddedAt: k.AddedAt, State: ks})
	}
	if w != nil {
		st.CacheWarming = w.Status()
	}
	if px != nil {
		st.Events = px.Recorder().Events()
	}
	return st
}

type noSessions struct{}

func (noSessions) ListOpenedSessions(context.Context) ([]proxy.OpenedSession, error) {
	return nil, errors.New("no Daemon")
}
