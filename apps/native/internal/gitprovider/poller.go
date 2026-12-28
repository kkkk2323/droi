package gitprovider

import (
	"context"
	"sync"
	"time"
)

// PollInterval is how often the Host checks open pull requests of active
// Workstreams. Sixty seconds keeps merge notices reasonably prompt while
// spending little quota: a Workstream usually has a handful of open PRs, and
// Codeup allows about 100 read calls a second. Closed and merged PRs stop
// being queried, and failures back off exponentially up to 15 minutes.
const PollInterval = 60 * time.Second

const pollMaxBackoff = 15 * time.Minute

// BranchQuery asks for the pull request a branch has in a repository.
type BranchQuery struct {
	Provider ProviderID
	Host     string
	Repo     string
	Branch   string
	Dir      string
}

// PollTarget is one active Workstream and the pull requests its agents
// produced.
type PollTarget struct {
	WorkstreamID   string
	OrchestratorID string
	URLs           []string
	Branches       []BranchQuery
}

// PollerConfig is what a Poller needs.
type PollerConfig struct {
	// Interval defaults to PollInterval.
	Interval time.Duration
	Now      func() time.Time
	// Targets lists active Workstreams and their PR links/branches.
	Targets func(ctx context.Context) ([]PollTarget, error)
	// Lookup queries one pull request (Codeup on the Host, GitHub/GitLab
	// through the Daemon).
	Lookup func(ctx context.Context, q Query) (Snapshot, error)
	// Notify delivers a merged/closed notice to the Orchestrator.
	Notify func(ctx context.Context, orchestratorID string, notice Notice) error
	Store  *NoticeStore
	Log    func(string)
}

// Poller periodically looks up active Workstreams' pull requests and sends
// one notice per merge or close.
type Poller struct {
	cfg PollerConfig
	mu  sync.Mutex
	// nextTry and fails implement per-query failure backoff.
	nextTry map[string]time.Time
	fails   map[string]int
	// resolved maps a branch query key to the PR it resolved to, so a
	// terminal PR is not looked up again by branch.
	resolved map[string]Ref
}

// NewPoller builds a Poller.
func NewPoller(cfg PollerConfig) *Poller {
	if cfg.Interval <= 0 {
		cfg.Interval = PollInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Store == nil {
		cfg.Store = OpenNoticeStore("")
	}
	return &Poller{
		cfg:      cfg,
		nextTry:  map[string]time.Time{},
		fails:    map[string]int{},
		resolved: map[string]Ref{},
	}
}

func (p *Poller) log(msg string) {
	if p.cfg.Log != nil {
		p.cfg.Log(msg)
	}
}

// Run polls at Interval until ctx ends. A sleeping computer resumes polling
// when the timer fires after wake, and an offline provider recovers when a
// backed-off lookup succeeds.
func (p *Poller) Run(ctx context.Context) {
	p.PollOnce(ctx)
	t := time.NewTicker(p.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.PollOnce(ctx)
		}
	}
}

type pollQuery struct {
	key    string
	q      Query
	owners []pollOwner
}

type pollOwner struct {
	workstreamID   string
	orchestratorID string
}

// PollOnce runs one polling cycle.
func (p *Poller) PollOnce(ctx context.Context) {
	if p.cfg.Targets == nil || p.cfg.Lookup == nil {
		return
	}
	targets, err := p.cfg.Targets(ctx)
	if err != nil {
		p.log("git poll targets: " + err.Error())
		return
	}
	if len(targets) == 0 {
		return
	}
	now := p.cfg.Now()
	order := []string{}
	queries := map[string]*pollQuery{}
	add := func(key string, q Query, owner pollOwner) {
		if _, ok := queries[key]; !ok {
			queries[key] = &pollQuery{key: key, q: q}
			order = append(order, key)
		}
		exists := false
		for _, o := range queries[key].owners {
			if o.workstreamID == owner.workstreamID && o.orchestratorID == owner.orchestratorID {
				exists = true
				break
			}
		}
		if !exists {
			queries[key].owners = append(queries[key].owners, owner)
		}
	}
	for _, t := range targets {
		owner := pollOwner{workstreamID: t.WorkstreamID, orchestratorID: t.OrchestratorID}
		for _, raw := range t.URLs {
			ref, ok := ParseURL(raw)
			if !ok || ref.Provider == Unknown {
				continue
			}
			if p.cfg.Store.Terminal(ref) {
				continue
			}
			r := ref
			add(ref.Key(), Query{Ref: &r}, owner)
		}
		for _, bq := range t.Branches {
			if bq.Branch == "" || bq.Repo == "" || bq.Host == "" {
				continue
			}
			if bq.Provider == Unknown {
				continue
			}
			if IsLikelyDefaultBranch(bq.Dir, bq.Branch) {
				continue
			}
			key := queryKey(Query{Provider: bq.Provider, Host: bq.Host, Repo: bq.Repo, Branch: bq.Branch})
			p.mu.Lock()
			resolved, hasResolved := p.resolved[key]
			p.mu.Unlock()
			if hasResolved && p.cfg.Store.Terminal(resolved) {
				continue
			}
			add(key, Query{Provider: bq.Provider, Host: bq.Host, Repo: bq.Repo, Branch: bq.Branch, Dir: bq.Dir}, owner)
		}
	}
	if len(order) == 0 {
		return
	}
	type result struct {
		key  string
		snap Snapshot
	}
	results := make([]result, 0, len(order))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, key := range order {
		q := queries[key]
		p.mu.Lock()
		next := p.nextTry[key]
		p.mu.Unlock()
		if !next.IsZero() && now.Before(next) {
			continue
		}
		wg.Add(1)
		go func(key string, q Query) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			snap, err := p.cfg.Lookup(ctx, q)
			if err != nil {
				snap = Snapshot{State: StateUnavailable, Reason: ReasonLookupFailed}
			}
			mu.Lock()
			results = append(results, result{key: key, snap: snap})
			mu.Unlock()
		}(key, q.q)
	}
	wg.Wait()
	// Process in deterministic order.
	byKey := map[string]Snapshot{}
	for _, r := range results {
		byKey[r.key] = r.snap
	}
	for _, key := range order {
		snap, ok := byKey[key]
		if !ok {
			continue
		}
		p.handleResult(ctx, queries[key], snap, now)
	}
}

func (p *Poller) handleResult(ctx context.Context, pq *pollQuery, snap Snapshot, now time.Time) {
	if snap.State == StateUnavailable {
		if snap.Reason == ReasonNotConnected || snap.Reason == ReasonUnsupportedRemote {
			// Cheap local check; retry next cycle without backoff.
			return
		}
		p.mu.Lock()
		p.fails[pq.key]++
		n := p.fails[pq.key]
		delay := p.cfg.Interval * time.Duration(1<<min(n-1, 5))
		if delay > pollMaxBackoff {
			delay = pollMaxBackoff
		}
		p.nextTry[pq.key] = now.Add(delay)
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	delete(p.fails, pq.key)
	delete(p.nextTry, pq.key)
	p.mu.Unlock()
	if snap.State == StateNone || snap.State == StateUnknown {
		return
	}
	ref := snap.Ref
	if pq.q.Ref != nil && (ref.Host == "" || ref.Repo == "" || ref.Number == 0) {
		ref = *pq.q.Ref
	}
	if ref.Number == 0 && snap.Number > 0 {
		ref.Number = snap.Number
	}
	if ref.URL == "" {
		ref.URL = snap.URL
	}
	if pq.q.Ref == nil && ref.Number > 0 {
		p.mu.Lock()
		p.resolved[pq.key] = ref
		p.mu.Unlock()
	}
	notify, storeKey, prev := p.cfg.Store.Observe(ref, snap.State, now)
	if !notify || p.cfg.Notify == nil {
		return
	}
	notice := Notice{
		Ref:    ref,
		State:  snap.State,
		Title:  snap.Title,
		URL:    snap.URL,
		Number: snap.Number,
		At:     now,
	}
	if notice.Number == 0 {
		notice.Number = ref.Number
	}
	if notice.URL == "" {
		notice.URL = ref.URL
	}
	for _, owner := range pq.owners {
		notice.WorkstreamID = owner.workstreamID
		notice.OrchestratorID = owner.orchestratorID
		if owner.orchestratorID == "" {
			continue
		}
		if err := p.cfg.Notify(ctx, owner.orchestratorID, notice); err != nil {
			p.log("git poll notify: " + err.Error())
			p.cfg.Store.Revert(storeKey, prev)
			return
		}
	}
}
