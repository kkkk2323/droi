package keys

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A key's plan comes from its organization, read once in a while, not with
// every usage read; a failed read keeps the plan read before.
func TestAKeysPlanIsReadFromItsOrganization(t *testing.T) {
	var asked atomic.Int32
	var down atomic.Bool
	r := addKeyTestRotator(t, func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == organizationPath:
			asked.Add(1)
			if down.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			tier := "team_annual"
			if strings.Contains(req.Header.Get("Authorization"), "fk-max") {
				tier = "max"
			}
			w.Write([]byte(`{"organization":{"subscription":{"factoryTier":"` + tier + `"}}}`))
		case req.URL.Path == whoamiPath:
			w.Write([]byte(`{"orgId":"org-1"}`))
		default:
			w.Write([]byte(addKeyUsageBody))
		}
	}, "fk-pro-1234567890", "fk-max-1234567890")
	now := time.Now()
	r.SetClockForTest(func() time.Time { return now })
	r.FetchAllUsages(context.Background())
	states := r.Snapshot()
	if states[0].Plan != "team_annual" || states[1].Plan != "max" || asked.Load() != 2 {
		t.Fatalf("plans %q %q, asked %d", states[0].Plan, states[1].Plan, asked.Load())
	}
	r.FetchAllUsages(context.Background())
	if asked.Load() != 2 {
		t.Fatalf("asked again before planTTL: %d", asked.Load())
	}
	now = now.Add(planTTL + time.Minute)
	down.Store(true)
	r.FetchAllUsages(context.Background())
	if asked.Load() != 4 || r.Snapshot()[1].Plan != "max" {
		t.Fatalf("a failed read: asked %d, plan %q", asked.Load(), r.Snapshot()[1].Plan)
	}
}

func TestPlanNamesAndScales(t *testing.T) {
	for tier, want := range map[string]struct {
		name  string
		scale float64
	}{"team": {"Pro", 1}, "team_annual": {"Pro", 1}, "pro_plus": {"Plus", 5}, "max": {"Max", 10}, "ultra": {"Ultra", 100}, "": {"", 1}, "something": {"", 1}} {
		if PlanName(tier) != want.name || PlanScale(tier) != want.scale {
			t.Errorf("%q: %q %v", tier, PlanName(tier), PlanScale(tier))
		}
	}
}

// A day's openings are counted in Pro months: a Max key's month is worth ten,
// so after it nothing else opens that day, though it opens as the day's
// first.
func TestOpeningCountsABiggerPlanAsSeveralKeys(t *testing.T) {
	now := time.Date(2026, 10, 16, 10, 0, 0, 0, time.Local)
	r := openingRotator(t, now)
	r.usages["never"].Plan = "max"
	r.SetScheduledOpening(true)
	if key, ok := r.ClaimNextOpening(); !ok || key != "never" {
		t.Fatalf("claim = %s %v", key, ok)
	}
	if key, ok := r.ClaimNextOpening(); ok {
		t.Fatalf("opened %s after a Max key's month", key)
	}
	if st := r.OpeningStatus(); st.OpenedToday != 10 {
		t.Fatalf("status = %+v", st)
	}
}

func TestUnknownPlanRetriesSoonerAndReportsFailure(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	var billingHits, orgHits atomic.Int32
	r := addKeyTestRotator(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case organizationPath:
			orgHits.Add(1)
			if down.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Write([]byte(`{"organization":{"subscription":{"factoryTier":"max"}}}`))
		case whoamiPath:
			w.Write([]byte(`{"orgId":"org-1"}`))
		default:
			billingHits.Add(1)
			w.Write([]byte(addKeyUsageBody))
		}
	}, "fk-max-1234567890")

	var mu sync.Mutex
	var gotPlans []string
	var errStatuses []int
	r.SetOnPlan(func(_, tier string) {
		mu.Lock()
		gotPlans = append(gotPlans, tier)
		mu.Unlock()
	})
	r.SetOnPlanError(func(_ string, status int, _ string) {
		mu.Lock()
		errStatuses = append(errStatuses, status)
		mu.Unlock()
	})
	log := &lineCollector{}
	r.SetUsageLog(log)

	now := time.Date(2026, 12, 3, 17, 20, 50, 0, time.Local)
	r.SetClockForTest(func() time.Time { return now })

	r.FetchAllUsages(context.Background())
	if r.Snapshot()[0].Plan != "" || orgHits.Load() != 1 || billingHits.Load() != 1 {
		t.Fatalf("after initial failure: plan=%q org=%d billing=%d", r.Snapshot()[0].Plan, orgHits.Load(), billingHits.Load())
	}
	if len(errStatuses) != 1 || errStatuses[0] != http.StatusBadGateway {
		t.Fatalf("errStatuses = %v, want [502]", errStatuses)
	}

	// Still inside planUnknownRetry: refreshMissingPlans must not retry yet.
	down.Store(false)
	now = now.Add(planUnknownRetry - time.Second)
	r.refreshMissingPlans(context.Background())
	if orgHits.Load() != 1 {
		t.Fatalf("retried before planUnknownRetry: org=%d", orgHits.Load())
	}

	// Past planUnknownRetry (well before orgRetry): recovers without re-polling billing.
	now = now.Add(time.Second)
	r.refreshMissingPlans(context.Background())
	if got := r.Snapshot()[0].Plan; got != "max" {
		t.Fatalf("plan after retry = %q, want max", got)
	}
	if billingHits.Load() != 1 {
		t.Fatalf("refreshMissingPlans polled billing %d times, want 1", billingHits.Load())
	}
	if len(gotPlans) != 1 || gotPlans[0] != "max" {
		t.Fatalf("onPlan calls = %v, want [max]", gotPlans)
	}
	if len(log.lines) != 2 {
		t.Fatalf("usage log lines = %d, want 2 (initial + plan recovery)", len(log.lines))
	}
	var snap UsageSnapshot
	if err := json.Unmarshal(log.lines[1], &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Plan != "max" {
		t.Fatalf("recovered snapshot plan = %q, want max", snap.Plan)
	}
}

func TestSeededPlanSurvivesStartupFailureAndPicksUpChange(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	var tier atomic.Value
	tier.Store("ultra")
	r := addKeyTestRotator(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case organizationPath:
			if down.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Write([]byte(`{"organization":{"subscription":{"factoryTier":"` + tier.Load().(string) + `"}}}`))
		case whoamiPath:
			w.Write([]byte(`{"orgId":"org-1"}`))
		default:
			w.Write([]byte(addKeyUsageBody))
		}
	}, "fk-max-1234567890")
	r.SeedPlans(map[string]string{"fk-max-1234567890": "max"})

	var saved []string
	r.SetOnPlan(func(_, p string) { saved = append(saved, p) })

	now := time.Date(2026, 12, 3, 17, 20, 50, 0, time.Local)
	r.SetClockForTest(func() time.Time { return now })

	r.FetchAllUsages(context.Background())
	if got := r.Snapshot()[0].Plan; got != "max" {
		t.Fatalf("seeded plan dropped on startup failure: got %q, want max", got)
	}
	if len(saved) != 0 {
		t.Fatalf("onPlan fired on failure: %v", saved)
	}

	down.Store(false)
	now = now.Add(orgRetry + time.Second)
	r.FetchAllUsages(context.Background())
	if got := r.Snapshot()[0].Plan; got != "ultra" {
		t.Fatalf("updated plan = %q, want ultra", got)
	}
	if len(saved) != 1 || saved[0] != "ultra" {
		t.Fatalf("onPlan calls = %v, want [ultra]", saved)
	}
}

func TestRefreshNowRetriesFailedOrgAndPlanLookups(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	var whoamiHits, orgHits atomic.Int32
	r := addKeyTestRotator(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case whoamiPath:
			whoamiHits.Add(1)
			if down.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Write([]byte(`{"orgId":"org-1"}`))
		case organizationPath:
			orgHits.Add(1)
			if down.Load() || req.Header.Get("X-Factory-Org-Id") != "org-1" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Write([]byte(`{"organization":{"subscription":{"factoryTier":"max"}}}`))
		default:
			w.Write([]byte(addKeyUsageBody))
		}
	}, "fk-max-1234567890")

	now := time.Date(2026, 12, 3, 17, 20, 50, 0, time.Local)
	r.SetClockForTest(func() time.Time { return now })

	r.FetchAllUsages(context.Background())
	if r.Snapshot()[0].Plan != "" || whoamiHits.Load() != 1 || orgHits.Load() != 1 {
		t.Fatalf("after initial failure: plan=%q whoami=%d org=%d", r.Snapshot()[0].Plan, whoamiHits.Load(), orgHits.Load())
	}

	down.Store(false)
	now = now.Add(manualRefreshMin)
	r.RefreshNow(context.Background())
	if got := r.Snapshot()[0].Plan; got != "max" {
		t.Fatalf("plan after manual refresh = %q, want max", got)
	}
	if whoamiHits.Load() != 2 || orgHits.Load() != 2 {
		t.Fatalf("expected manual refresh to retry whoami and org: whoami=%d org=%d", whoamiHits.Load(), orgHits.Load())
	}
}
