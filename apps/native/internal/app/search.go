package app

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/activity"
	"github.com/kkkk2323/droi/apps/native/internal/sessionfile"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// Fewer characters and the Daemon scans thousands of files for nothing much.
const (
	searchMinLength = 2
	searchLimit     = 20
	searchDebounce  = 250 * time.Millisecond
	// searchRecentWindow is the span searched first; see search.
	searchRecentWindow = 30 * 24 * time.Hour
)

type searchHit struct {
	sessionID string
	title     string
	updatedAt int64
	snippet   []snippetRun
}

type snippetRun struct {
	text  string
	match bool
}

type searchSnapshot struct {
	query   string // the query the hits are for
	hits    []searchHit
	err     string
	pending bool
}

// searchState is the sidebar's search, which the Daemon does
// (daemon.search_sessions) once typing settles.
type searchState struct {
	mu      sync.Mutex
	asked   string // the query sent last
	timer   *time.Timer
	snapSig *ui.Signal[searchSnapshot]
}

func (st *searchState) init() {
	if st.snapSig == nil {
		st.snapSig = ui.NewSignalFunc(searchSnapshot{}, nil)
	}
}

func (a *App) searchBox() {
	a.sidebar.init()
	k, t := a.kit, a.kit.T
	height := k.Dense(28, 32)
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(k.Px(height)), s.Position(s.Relative)).Children(func() {
		ui.TextInputBase(a.sidebar.querySig).
			Placeholder(L("Search")).
			OnChange(func() { a.search(a.sidebar.querySig.Peek()) }).
			Ref(&a.sidebar.searchBox).
			Label(L("Search sessions and workspaces")).
			OnKey(func(ev ui.KeyEvent) bool {
				if ev.Mods == 0 && ev.Key == ui.KeyEscape && a.sidebar.querySig.Peek() != "" {
					a.sidebar.querySig.Set("")
					return true
				}
				return false
			}).
			Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Radius(k.Px(6)),
				s.Padding(0, k.Px(28), 0, k.Px(28)),
				s.FontSize(k.Px(k.Dense(12, 13))),
				s.TextColor(t.Foreground),
				s.BorderWidth(1),
				s.BorderColor(s.Transparent),
				s.Background(t.SidebarAccent),
				s.Focused(s.Background(t.Background), s.BorderColor(t.Ring.Alpha(0.6))),
			)
		k.IconStroke("search", 1.6, 14, t.SidebarMutedForeground).PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Left(k.Px(8)),
			s.Top(k.Px((height-14)/2)),
		)
		ui.Show(func() bool { return a.sidebar.querySig.Get() != "" }, func() {
			k.IconButton("x", L("Clear search"), 24).
				OnClick(func() { a.sidebar.querySig.Set("") }).
				Style(
					s.Position(s.Absolute),
					s.Right(k.Px(2)),
					s.Top(k.Px((height-24)/2)),
				)
		})
	})
}

// search asks the Daemon once the query stops changing for a moment.
func (a *App) search(query string) {
	st := &a.sidebar.search
	st.init()
	q := strings.TrimSpace(query)
	st.mu.Lock()
	if st.timer != nil {
		st.timer.Stop()
	}
	if len([]rune(q)) < searchMinLength || a.ctl == nil {
		st.mu.Unlock()
		return
	}
	st.timer = time.AfterFunc(searchDebounce, func() {
		cl, err := a.ctl.Client()
		if err != nil {
			return
		}
		listed := a.rawListed()
		hits := titleHits(listed, q)
		// publish reports whether q is still the query to answer.
		publish := func(done bool, err error) bool {
			st.mu.Lock()
			current := st.asked == q
			st.mu.Unlock()
			if !current {
				return false
			}
			snap := searchSnapshot{
				query:   q,
				hits:    slices.Clone(hits),
				pending: !done,
			}
			if err != nil && len(hits) == 0 {
				snap.err = err.Error()
			}
			a.post(func() {
				st.mu.Lock()
				still := st.asked == q
				st.mu.Unlock()
				if still {
					st.snapSig.Set(snap)
				}
			})
			return true
		}
		st.mu.Lock()
		st.asked = q
		st.mu.Unlock()
		if !publish(false, nil) {
			return
		}
		limit, perSession, contextChars := float64(searchLimit), 1.0, 80.0
		ask := func(after *float64) ([]searchHit, error) {
			res, err := cl.SearchSessions(a.ctx, protocol.SearchSessionsParams{
				Query:               q,
				Kind:                "message_text",
				LimitSessions:       &limit,
				LimitHitsPerSession: &perSession,
				ContextChars:        &contextChars,
				UpdatedAfterMs:      after,
			})
			if err != nil {
				return nil, err
			}
			return contentHits(res, listed), nil
		}
		// The Daemon reads only its best few hundred candidates, and with thousands
		// of Sessions a short query ranks them all alike, so a search of all of them
		// misses most. The last month is few enough to be read whole.
		after := float64(a.cfg.Now().Add(-searchRecentWindow).UnixMilli())
		recent, err := ask(&after)
		hits = mergeHits(hits, recent)
		if err != nil || len(hits) >= searchLimit {
			publish(true, err)
			return
		}
		if !publish(false, nil) {
			return
		}
		older, err := ask(nil)
		hits = mergeHits(hits, older)
		publish(true, err)
	})
	st.mu.Unlock()
	cur := st.snapSig.Peek()
	cur.pending = true
	st.snapSig.Set(cur)
}

// titleHits are the listed Sessions whose title has the query, newest first.
func titleHits(listed []sessions.Summary, query string) []searchHit {
	q := strings.ToLower(query)
	var found []sessions.Summary
	for _, x := range sessions.WithoutWorkstreamAgents(sessions.MainSessions(listed)) {
		if strings.Contains(strings.ToLower(x.Title), q) {
			found = append(found, x)
		}
	}
	slices.SortStableFunc(found, func(a, b sessions.Summary) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	hits := make([]searchHit, 0, len(found))
	for _, x := range found {
		hits = append(hits, searchHit{sessionID: x.SessionID, title: trimOr(x.Title, L("Untitled session")), updatedAt: x.UpdatedAt})
	}
	return hits
}

// contentHits are the Sessions the Daemon found, without Memory Sessions,
// which the Daemon searches too: its hits carry no tags, so one is told by
// the title Droi gives it, and a listed Session titled so is kept.
func contentHits(res *protocol.SearchSessionsResult, listed []sessions.Summary) []searchHit {
	agents := map[string]bool{}
	for _, x := range listed {
		if sessions.IsWorkstreamAgent(x.Tags) {
			agents[x.SessionID] = true
		}
	}
	var hits []searchHit
	for _, r := range res.Sessions {
		if strings.HasPrefix(r.Title, sessions.MemoryTitlePrefix) &&
			!slices.ContainsFunc(listed, func(x sessions.Summary) bool { return x.SessionID == r.SessionID }) {
			continue
		}
		if agents[r.SessionID] {
			continue
		}
		h := searchHit{sessionID: r.SessionID, title: trimOr(r.Title, L("Untitled session"))}
		if r.UpdatedAt != nil {
			h.updatedAt = int64(*r.UpdatedAt / 1000)
		}
		if len(r.Hits) > 0 && len(r.Hits[0].Snippets) > 0 {
			h.snippet = snippetRuns(r.Hits[0].Snippets[0])
		}
		hits = append(hits, h)
	}
	return hits
}

// mergeHits adds the hits a Session does not have yet, up to searchLimit; a
// Session found by its title takes the snippet a later search found in it.
func mergeHits(hits, more []searchHit) []searchHit {
	out := slices.Clone(hits)
	at := map[string]int{}
	for i, h := range out {
		at[h.sessionID] = i
	}
	for _, h := range more {
		if i, ok := at[h.sessionID]; ok {
			if len(out[i].snippet) == 0 {
				out[i].snippet = h.snippet
			}
			continue
		}
		at[h.sessionID] = len(out)
		out = append(out, h)
	}
	if len(out) > searchLimit {
		out = out[:searchLimit]
	}
	return out
}

var (
	markTag  = regexp.MustCompile(`<mark>|</mark>`)
	anyTag   = regexp.MustCompile(`<[^>]+>`)
	spaceRun = regexp.MustCompile(`\s+`)
)

// snippetRuns splits a Daemon snippet on its <mark> tags; any other tag is
// dropped.
func snippetRuns(snippet string) []snippetRun {
	var runs []snippetRun
	for i, part := range markTag.Split(snippet, -1) {
		if txt := spaceRun.ReplaceAllString(anyTag.ReplaceAllString(part, ""), " "); txt != "" {
			runs = append(runs, snippetRun{txt, i%2 == 1})
		}
	}
	return runs
}

// workspaceHits are the sidebar's Workspaces whose name has the query, in
// the sidebar's order.
func workspaceHits(groups []sessions.Group, query string) []sessions.Group {
	q := strings.ToLower(query)
	var found []sessions.Group
	for _, g := range groups {
		if !g.Scratch && g.Key != sessions.PinnedSessionsGroupKey && strings.Contains(strings.ToLower(g.Label), q) {
			found = append(found, g)
		}
	}
	return found
}

// searchResults are the Workspaces whose name has the query, each as the
// sidebar shows it, then the Sessions the search found.
func (a *App) searchResults(
	selectedSel *ui.Selector[string],
	groupsFn func() []sessions.Group,
	orderFn func() sessions.Order,
	busyFn func() map[string]activity.Activity,
) {
	k, t := a.kit, a.kit.T
	st := &a.sidebar.search
	st.init()
	renamingSel := ui.NewSelector(a.sidebar.renamingSig)

	heading := func(text string) {
		k.Text(text, 11, 16.5).Role(ui.RoleHeading).Style(
			s.FontWeight(s.Medium),
			s.TextColor(t.MutedForeground),
			s.Padding(k.Px(4), k.Px(8)),
		)
	}
	note := func(text string, spin bool) {
		ui.Row().Style(s.Gap(k.Px(8)), s.Padding(k.Px(4), k.Px(8)), s.Align(s.Center)).Children(func() {
			if spin {
				k.Spinner(12, t.MutedForeground)
			}
			k.Text(text, 12, 16).Style(s.TextColor(t.MutedForeground))
		})
	}

	ui.Dynamic(func() {
		q := strings.TrimSpace(a.sidebar.querySig.Get())
		if len([]rune(q)) < searchMinLength {
			note(L("Type a little more to search."), false)
			return
		}
		groups := groupsFn()
		order := orderFn()
		places := workspaceHits(groups, q)
		if len(places) > 0 {
			heading(L("Workspaces"))
			pins := a.pins()
			revealed := a.sidebar.revealedSig.Get()
			nowMs := a.cfg.Now().UnixMilli()
			var manualKeys []string
			manual := order.Workspaces == sessions.SortManual
			if manual {
				for _, x := range groups {
					if !x.Scratch && x.Key != sessions.PinnedSessionsGroupKey {
						manualKeys = append(manualKeys, x.Key)
					}
				}
			}
			for _, g := range places {
				open := !a.foldedWorkspaces().Has(a.prefs, g.Key)
				hdrSlot := &sidebarSlot{
					key:  "search-ws:" + g.Key,
					kind: sbWorkspaceHeader,
					data: ui.NewSignalFunc(sidebarItem{
						key: "search-ws:" + g.Key, kind: sbWorkspaceHeader,
						label: g.Label, tooltip: g.Path, foldKey: g.Key, open: open,
						pinnedWS: pins.Workspaces[g.Key], manual: manual, manualKeys: manualKeys,
						group: g, busyList: g.Sessions,
					}, sameSidebarItem),
				}
				ui.Column().Key(g.Key).Role(ui.RoleGroup).Label(g.Label).Style(s.MarginBottom(k.Px(12))).Children(func() {
					a.renderWorkspaceHeaderSlot(hdrSlot, busyFn)
					if !open {
						return
					}
					visible, hidden := sessions.VisibleSessions(g.Sessions, revealed[g.Key], nowMs, pins.Sessions, order)
					ui.Column().Style(s.Gap(1)).Children(func() {
						for _, x := range visible {
							sl := &sidebarSlot{
								key:  "search-s:" + x.SessionID,
								kind: sbSession,
								data: ui.NewSignalFunc(sidebarItem{
									key: "search-s:" + x.SessionID, kind: sbSession,
									session: x, flat: false, pinned: pins.Sessions[x.SessionID],
								}, sameSidebarItem),
							}
							a.renderSessionSlot(sl, selectedSel, renamingSel)
						}
					})
					if hidden > 0 {
						olderSlot := &sidebarSlot{
							key:  "search-older:" + g.Key,
							kind: sbShowOlder,
							data: ui.NewSignalFunc(sidebarItem{
								key: "search-older:" + g.Key, kind: sbShowOlder,
								foldKey: g.Key, hidden: hidden, flat: false,
							}, sameSidebarItem),
						}
						a.renderShowOlderSlot(olderSlot)
					}
				})
			}
		}

		snap := st.snapSig.Get()
		failed := snap.err != "" && snap.query == q
		searching := snap.query == "" || (len(snap.hits) == 0 && snap.pending)
		if len(places) > 0 && (failed || searching || len(snap.hits) > 0) {
			heading(L("Sessions"))
		}
		switch {
		case failed:
			k.Text(snap.err, 12, 16).Style(s.TextColor(t.DestructiveForeground), s.Padding(k.Px(4), k.Px(8)))
			return
		case searching:
			note(L("Searching…"), true)
			return
		case len(snap.hits) == 0:
			if len(places) == 0 {
				note(L("No sessions or workspaces match."), false)
			}
			return
		}
		ui.Column().Role(ui.RoleGroup).Label(L("Search results")).Style(s.Gap(1)).Children(func() {
			for _, h := range snap.hits {
				hit := h
				isSel := func() bool { return selectedSel.Is(hit.sessionID) }
				b := ui.ButtonBase().Key(hit.sessionID).Label(hit.title).Tooltip(hit.title).
					OnClick(func() { a.Go(Route{Name: "session", SessionID: hit.sessionID}) }).
					BaseStyle(
						s.Direction(s.Vertical),
						s.Align(s.Stretch),
						s.Justify(s.Start),
						s.Gap(k.Px(2)),
						s.Padding(k.Px(6), k.Px(8)),
						s.Radius(k.Px(10)),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(t.SidebarAccent.Alpha(0.6))),
					).
					Style(s.When(isSel, s.Background(t.SidebarAccent)))
				b.Children(func() {
					ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
						k.Text(hit.title, 13, 19.5).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1))
						if hit.updatedAt > 0 {
							kit.TextOf(k, func() string {
								return relativeTime(time.Unix(hit.updatedAt, 0), a.now())
							}, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"))
						}
					})
					if len(hit.snippet) > 0 {
						spans := make([]ui.Span, len(hit.snippet))
						for i, r := range hit.snippet {
							spans[i] = ui.Span{Text: r.text}
							if r.match {
								spans[i].Style = s.Of(s.TextBackground(t.Highlight), s.TextColor(t.Foreground))
							}
						}
						ui.Spans(spans).Style(
							s.FontSize(k.Px(11)),
							s.FixedLineHeight(k.Px(16)),
							s.TextColor(t.MutedForeground),
							s.MaxLines(2),
						)
					}
				})
			}
		})
	})
}

// copySessionDetails puts the lines of Copy session details on the clipboard
// with the transcript file the Daemon wrote, which the Gateway locates.
// A Session whose file it cannot locate is copied without one.
func (a *App) copySessionDetails(sum sessions.Summary) {
	go func() {
		file := ""
		if a.cfg.Gateway != nil {
			file, _ = a.cfg.Gateway.SessionFile(a.ctx, sum.SessionID)
		}
		details := sessionfile.Details(sum.SessionID, sum.Title, sum.Cwd, file)
		a.post(func() { a.copyToClipboard(details) })
	}()
}
