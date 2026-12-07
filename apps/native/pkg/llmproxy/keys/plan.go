package keys

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/contentenc"
)

// A key's plan sets the size of its quota: the billing endpoint counts every
// window in percent of the plan's own allowance. Factory names the plan in
// organization.subscription.factoryTier; the monthly Standard tokens of each
// are droid 1.0's: Pro 20M, Plus 100M, Max 200M, Ultra 2B.
const (
	organizationPath = "/api/organization"
	// planTTL is how long a key's plan stands before it is read again.
	planTTL = 6 * time.Hour
	// planUnknownRetry is how long a key whose plan is still unknown waits
	// after a failed lookup before trying again; once a plan is known, a
	// failed refresh keeps it and backs off for orgRetry.
	planUnknownRetry = 30 * time.Second
)

// PlanName is how Factory shows tier; "" for a tier Droi does not know.
func PlanName(tier string) string {
	switch tier {
	case "team", "team_annual":
		return "Pro"
	case "pro_plus":
		return "Plus"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "teams":
		return "Teams"
	case "business":
		return "Business"
	case "enterprise", "payg":
		return "Enterprise"
	}
	return ""
}

// PlanScale is tier's quota in Pro quotas. A tier whose allowance Droi does
// not know, or none, counts as one Pro.
func PlanScale(tier string) float64 {
	switch tier {
	case "pro_plus":
		return 5
	case "max":
		return 10
	case "ultra":
		return 100
	}
	return 1
}

type planLookup struct {
	tier      string
	ok        bool
	retryable bool
	at        time.Time
}

// SeedPlans preloads previously known plans as fallbacks before the first
// lookup completes. A seeded plan still triggers an organization lookup on the
// first probe so upgrades or downgrades are picked up, and keeps the seeded
// plan if that probe fails.
func (r *KeyRotator) SeedPlans(plans map[string]string) {
	if len(plans) == 0 {
		return
	}
	r.orgMu.Lock()
	if r.plans == nil {
		r.plans = make(map[string]planLookup, len(plans))
	}
	for k, tier := range plans {
		if k == "" || tier == "" {
			continue
		}
		if cur, ok := r.plans[k]; !ok || cur.tier == "" {
			r.plans[k] = planLookup{tier: tier}
		}
	}
	r.orgMu.Unlock()
}

// SetOnPlan registers a callback run when a key's plan is read and differs
// from its previous value.
func (r *KeyRotator) SetOnPlan(fn func(key, tier string)) {
	r.orgMu.Lock()
	r.onPlan = fn
	r.orgMu.Unlock()
}

// SetOnPlanError registers a callback run when reading a key's plan fails.
func (r *KeyRotator) SetOnPlanError(fn func(maskedKey string, status int, detail string)) {
	r.orgMu.Lock()
	r.onPlanError = fn
	r.orgMu.Unlock()
}

// clearFailedOrgLookups drops failure backoffs for whoami and organization
// lookups so a manual refresh retries them at once while keeping any fallback
// plan already known.
func (r *KeyRotator) clearFailedOrgLookups() {
	r.orgMu.Lock()
	for k, v := range r.orgIDs {
		if v.id == "" {
			delete(r.orgIDs, k)
		}
	}
	for k, v := range r.plans {
		if !v.ok {
			v.at = time.Time{}
			r.plans[k] = v
		}
	}
	r.orgMu.Unlock()
}

// plan is key's tier, read once per planTTL, or retried sooner when no tier is
// known yet; a failed read keeps the tier read before.
func (r *KeyRotator) plan(ctx context.Context, key, ua, version, org string) string {
	now := r.nowTime()
	r.orgMu.Lock()
	got, seen := r.plans[key]
	r.orgMu.Unlock()
	retryWait := orgRetry
	if got.tier == "" {
		retryWait = planUnknownRetry
	}
	if seen && !got.at.IsZero() && (got.ok && now.Sub(got.at) < planTTL || !got.ok && now.Sub(got.at) < retryWait) {
		return got.tier
	}
	tier, ok, status, detail, retryable := r.fetchPlan(ctx, key, ua, version, org)
	if !ok {
		tier = got.tier
	}
	r.orgMu.Lock()
	if r.plans == nil {
		r.plans = make(map[string]planLookup)
	}
	r.plans[key] = planLookup{tier: tier, ok: ok, retryable: !ok && retryable, at: now}
	onPlan := r.onPlan
	onErr := r.onPlanError
	r.orgMu.Unlock()
	if ok && onPlan != nil && tier != got.tier {
		onPlan(key, tier)
	}
	if !ok && onErr != nil {
		onErr(MaskKey(key), status, detail)
	}
	return tier
}

// refreshMissingPlans retries organization lookups for keys whose usage read
// succeeded while their plan lookup failed transiently, without re-polling the
// billing endpoint.
func (r *KeyRotator) refreshMissingPlans(ctx context.Context) {
	if r.usageRefreshDisabled.Load() {
		return
	}
	now := r.nowTime()
	r.mu.RLock()
	var missing []string
	for _, k := range r.keys {
		if u := r.usages[k]; u != nil && u.Error == "" && u.Plan == "" {
			missing = append(missing, k)
		}
	}
	r.mu.RUnlock()
	if len(missing) == 0 {
		return
	}

	r.orgMu.Lock()
	var due []string
	for _, k := range missing {
		got, ok := r.plans[k]
		if ok && !got.ok && got.tier == "" && got.retryable && (got.at.IsZero() || now.Sub(got.at) >= planUnknownRetry) {
			due = append(due, k)
			if org, ok := r.orgIDs[k]; ok && org.id == "" && now.Sub(org.at) >= planUnknownRetry {
				delete(r.orgIDs, k)
			}
		}
	}
	r.orgMu.Unlock()
	if len(due) == 0 {
		return
	}

	ua, version := r.clientHeaders()
	var updated bool
	var snapshots []UsageSnapshot
	var logTo UsageLineWriter
	for _, key := range due {
		tier := r.plan(ctx, key, ua, version, r.orgID(ctx, key, ua))
		if tier == "" {
			continue
		}
		r.mu.Lock()
		if cur := r.usages[key]; cur != nil && cur.Error == "" && cur.Plan != tier {
			u := *cur
			u.Plan = tier
			r.usages[key] = &u
			updated = true
			if r.usageLog != nil && (u.StandardLimits != nil || u.CoreLimits != nil) {
				logTo = r.usageLog
				idx := 0
				for i, k := range r.keys {
					if k == key {
						idx = i + 1
						break
					}
				}
				snapshots = append(snapshots, UsageSnapshot{
					Time:     r.nowTime(),
					Index:    idx,
					Key:      MaskKey(key),
					Plan:     tier,
					Standard: u.StandardLimits,
					Core:     u.CoreLimits,
				})
			}
		}
		r.mu.Unlock()
	}
	writeSnapshots(logTo, snapshots)
	if updated {
		r.reselectActiveKey()
	}
}

func isRetryablePlanStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// fetchPlan asks the organization on the billing endpoint's host, with the
// headers droid sends.
func (r *KeyRotator) fetchPlan(ctx context.Context, key, ua, version, org string) (tier string, ok bool, status int, detail string, retryable bool) {
	u, err := url.Parse(r.cfg.UsageAPIURL)
	if err != nil || u.Host == "" {
		return "", false, 0, "invalid usage URL", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.Scheme+"://"+u.Host+organizationPath, nil)
	if err != nil {
		return "", false, 0, err.Error(), false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if version != "" {
		req.Header.Set("X-Client-Version", version)
	}
	req.Header.Set("X-Factory-Client", factoryClientCLI)
	if org != "" {
		req.Header.Set("X-Factory-Org-Id", org)
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", contentenc.AcceptEncoding)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", false, 0, err.Error(), true
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false, resp.StatusCode, fmt.Sprintf("GET %s: HTTP %d", organizationPath, resp.StatusCode), isRetryablePlanStatus(resp.StatusCode)
	}
	body, closer, ok := contentenc.Decode(resp.Header.Get("Content-Encoding"), resp.Body)
	if closer != nil {
		defer closer.Close()
	}
	if !ok {
		return "", false, resp.StatusCode, "failed to decode response body", true
	}
	var v struct {
		Organization *struct {
			Subscription *struct {
				FactoryTier string `json:"factoryTier"`
			} `json:"subscription"`
		} `json:"organization"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&v); err != nil {
		return "", false, resp.StatusCode, err.Error(), true
	}
	if v.Organization == nil {
		return "", false, resp.StatusCode, "missing organization field", false
	}
	if v.Organization.Subscription == nil {
		return "", true, resp.StatusCode, "", false
	}
	return v.Organization.Subscription.FactoryTier, true, resp.StatusCode, "", false
}
