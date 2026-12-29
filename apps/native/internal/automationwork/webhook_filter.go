package automationwork

import (
	"regexp"
	"slices"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

// webhookRegexpLocked compiles a's payloadRegex, caching the result by
// Automation and expression; s.mu is held.
func (s *Scheduler) webhookRegexpLocked(a automations.Automation) (*regexp.Regexp, error) {
	if c, ok := s.regexps[a.ID]; ok && c.expr == a.PayloadRegex {
		return c.re, c.err
	}
	re, err := regexp.Compile(a.PayloadRegex)
	s.regexps[a.ID] = cachedRegexp{expr: a.PayloadRegex, re: re, err: err}
	return re, err
}

// markWebhookRecordedLocked records an admitted or terminally failed event
// for deduplication: seen-events for an EventKey, recent-bodies otherwise.
// s.mu is held.
func (s *Scheduler) markWebhookRecordedLocked(id, eventKey, bodyHash string, hasBody bool) {
	if eventKey != "" {
		s.markSeenLocked(id, eventKey)
		return
	}
	if hasBody && bodyHash != "" {
		s.markRecentBodyLocked(id, bodyHash)
	}
}

func (s *Scheduler) ensureRecentLoadedLocked(id string) []automations.RecentBody {
	if list, ok := s.recentBodies[id]; ok {
		return list
	}
	list, err := s.store.RecentBodies(id)
	if err != nil {
		s.logf("automations: recent bodies of %s: %v", id, err)
	}
	if list == nil {
		list = []automations.RecentBody{}
	}
	s.recentBodies[id] = list
	return list
}

func (s *Scheduler) isRecentBodyLocked(id, hash string) bool {
	now := s.cfg.Now()
	list := s.ensureRecentLoadedLocked(id)
	kept := list[:0]
	for _, b := range list {
		if b.Hash != "" && now.Sub(b.At) <= automations.RecentBodyWindow {
			kept = append(kept, b)
		}
	}
	s.recentBodies[id] = kept
	for _, b := range kept {
		if b.Hash == hash {
			return true
		}
	}
	return false
}

func (s *Scheduler) markRecentBodyLocked(id, hash string) {
	now := s.cfg.Now()
	list := s.ensureRecentLoadedLocked(id)
	kept := list[:0]
	for _, b := range list {
		if b.Hash != "" && now.Sub(b.At) <= automations.RecentBodyWindow {
			kept = append(kept, b)
		}
	}
	kept = append(kept, automations.RecentBody{Hash: hash, At: now})
	slices.SortStableFunc(kept, func(a, b automations.RecentBody) int { return a.At.Compare(b.At) })
	if len(kept) > automations.MaxRecentBodies {
		kept = kept[len(kept)-automations.MaxRecentBodies:]
	}
	s.recentBodies[id] = kept
	if err := s.store.SaveRecentBodies(id, kept); err != nil {
		s.logf("automations: save recent bodies of %s: %v", id, err)
	}
}

func hourKey(t time.Time) int64 { return t.UTC().Truncate(time.Hour).Unix() }

// restoreHourlyCountsLocked seeds each webhook Automation's admission count
// for the current UTC hour from deliveries.jsonl; s.mu is held.
func (s *Scheduler) restoreHourlyCountsLocked() {
	now := s.cfg.Now()
	bucket := hourKey(now)
	list, err := s.store.List()
	if err != nil {
		s.logf("automations: %v", err)
		return
	}
	for _, a := range list {
		if !a.IsWebhook() {
			continue
		}
		ds, err := s.store.Deliveries(a.ID)
		if err != nil {
			s.logf("automations: deliveries of %s: %v", a.ID, err)
			continue
		}
		counts := map[string]int{}
		for _, d := range ds {
			if d.Trigger != automations.TriggerWebhook {
				continue
			}
			if d.Status != automations.DeliveryQueued && d.Status != automations.DeliveryDispatched {
				continue
			}
			if d.At.IsZero() || hourKey(d.At) != bucket {
				continue
			}
			key := a.ID
			if a.IsRoute() {
				if d.RouteWorkstreamID == "" {
					continue
				}
				key = routeQuotaKey(a.ID, d.RouteWorkstreamID)
			}
			counts[key]++
		}
		for key, count := range counts {
			if count > 0 {
				s.hourCounts[key] = hourCount{hour: bucket, count: count}
			}
		}
	}
}

func (s *Scheduler) hourCountLocked(id string, now time.Time) int {
	c := s.hourCounts[id]
	if c.hour != hourKey(now) {
		return 0
	}
	return c.count
}

func (s *Scheduler) incrementHourLocked(id string, now time.Time) {
	bucket := hourKey(now)
	c := s.hourCounts[id]
	if c.hour != bucket {
		c = hourCount{hour: bucket}
	}
	c.count++
	s.hourCounts[id] = c
}

// dayKey is the local natural day of t, as an integer YYYYMMDD.
func dayKey(t time.Time, loc *time.Location) int64 {
	if loc == nil {
		loc = time.Local
	}
	y, m, d := t.In(loc).Date()
	return int64(y*10000 + int(m)*100 + d)
}

// restoreDailyCountsLocked seeds each webhook Automation's admission count
// for the current local day from deliveries.jsonl; s.mu is held.
func (s *Scheduler) restoreDailyCountsLocked() {
	now := s.cfg.Now()
	bucket := dayKey(now, s.cfg.Location)
	list, err := s.store.List()
	if err != nil {
		s.logf("automations: %v", err)
		return
	}
	for _, a := range list {
		if !a.IsWebhook() {
			continue
		}
		ds, err := s.store.Deliveries(a.ID)
		if err != nil {
			s.logf("automations: deliveries of %s: %v", a.ID, err)
			continue
		}
		counts := map[string]int{}
		for _, d := range ds {
			if d.Trigger != automations.TriggerWebhook {
				continue
			}
			if d.Status != automations.DeliveryQueued && d.Status != automations.DeliveryDispatched {
				continue
			}
			if d.At.IsZero() || dayKey(d.At, s.cfg.Location) != bucket {
				continue
			}
			key := a.ID
			if a.IsRoute() {
				if d.RouteWorkstreamID == "" {
					continue
				}
				key = routeQuotaKey(a.ID, d.RouteWorkstreamID)
			}
			counts[key]++
		}
		for key, count := range counts {
			if count > 0 {
				s.dayCounts[key] = dayCount{day: bucket, count: count}
			}
		}
	}
}

func (s *Scheduler) dayCountLocked(id string, now time.Time) int {
	c := s.dayCounts[id]
	if c.day != dayKey(now, s.cfg.Location) {
		return 0
	}
	return c.count
}

func (s *Scheduler) incrementDayLocked(id string, now time.Time) {
	bucket := dayKey(now, s.cfg.Location)
	c := s.dayCounts[id]
	if c.day != bucket {
		c = dayCount{day: bucket}
	}
	c.count++
	s.dayCounts[id] = c
}
