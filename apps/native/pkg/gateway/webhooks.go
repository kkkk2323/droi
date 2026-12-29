package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// WebhookPrefix is the inbound HTTP webhook path prefix: /webhooks/<id>.
	// Authenticated by each Automation's own webhook secret, not the Pairing Token.
	WebhookPrefix = "/webhooks/"
	// AutomationRotateSecretPath rotates an Automation's webhook secret, to a
	// POST with AutomationIDQuery; answers AutomationWebhookSecret.
	AutomationRotateSecretPath = "/automations/webhook-secret"
	// AutomationDeliveriesPath answers an Automation's delivery records,
	// newest first, to a GET with AutomationIDQuery and an optional limit.
	AutomationDeliveriesPath = "/automations/deliveries"
	// AutomationDeliverPath delivers a target Automation once now, to a POST
	// with AutomationIDQuery; it answers AutomationDelivery.
	AutomationDeliverPath = "/automations/deliver"
	// AutomationTestDeliveryPath sends one test webhook event, to a POST
	// with AutomationIDQuery; it answers AutomationDelivery.
	AutomationTestDeliveryPath = "/automations/test-delivery"
	// AutomationLimitQuery bounds AutomationDeliveriesPath's answer.
	AutomationLimitQuery = "limit"

	// maxWebhookBody bounds one inbound webhook payload (4 MiB).
	maxWebhookBody = 4 << 20
	// webhookPerIDPerMinute and webhookGlobalPerMinute bound unauthenticated
	// webhook requests before their body is read.
	webhookPerIDPerMinute  = 120
	webhookGlobalPerMinute = 600
	// maxWebhookRateIDs bounds the per-id rate buckets kept in memory.
	maxWebhookRateIDs = 1024
)

// WebhookDelivery is the JSON answer to an inbound /webhooks/<id> POST.
// Status is queued, dispatched, filtered, deduped, rate-capped, skipped or
// failed.
type WebhookDelivery struct {
	Status              string `json:"status"`
	DeliveryID          string `json:"deliveryId,omitempty"`
	RunID               string `json:"runId,omitempty"`
	EventKey            string `json:"eventKey,omitempty"`
	EventSummary        string `json:"eventSummary,omitempty"`
	Reason              string `json:"reason,omitempty"`
	RouteOutcome        string `json:"routeOutcome,omitempty"`
	RouteReason         string `json:"routeReason,omitempty"`
	RouteTarget         string `json:"routeTarget,omitempty"`
	RouteWorkstreamID   string `json:"routeWorkstreamId,omitempty"`
	RouteAgentSessionID string `json:"routeAgentSessionId,omitempty"`
}

// AutomationDelivery is one delivery of an Automation: an event sent to an
// existing Session or a new-session run.
type AutomationDelivery struct {
	ID                  string `json:"deliveryId"`
	At                  string `json:"at,omitempty"`
	Trigger             string `json:"trigger,omitempty"`
	Status              string `json:"status"`
	Reason              string `json:"reason,omitempty"`
	EventKey            string `json:"eventKey,omitempty"`
	Summary             string `json:"summary,omitempty"`
	TargetSessionID     string `json:"targetSessionId,omitempty"`
	Mode                string `json:"mode,omitempty"`
	RunID               string `json:"runId,omitempty"`
	SessionID           string `json:"sessionId,omitempty"`
	RouteOutcome        string `json:"routeOutcome,omitempty"`
	RouteReason         string `json:"routeReason,omitempty"`
	RouteTarget         string `json:"routeTarget,omitempty"`
	RouteWorkstreamID   string `json:"routeWorkstreamId,omitempty"`
	RouteAgentSessionID string `json:"routeAgentSessionId,omitempty"`
}

// AutomationWebhookSecret is AutomationRotateSecretPath's answer.
type AutomationWebhookSecret struct {
	WebhookSecret string `json:"webhookSecret"`
}

// WebhookAutomations is an optional extension of Automations for Host
// implementations that accept inbound webhooks and deliver into Sessions.
type WebhookAutomations interface {
	DeliverWebhook(ctx context.Context, id string, headers http.Header, query url.Values, body []byte) (WebhookDelivery, int, error)
	RotateWebhookSecret(ctx context.Context, id string) (string, error)
}

// allowWebhookRate reports whether a webhook request for id may go on to
// read its body: 120 a minute per Automation id and 600 a minute in all,
// counted in memory on the Gateway's clock. Unknown ids count in the total
// bucket too, so a flood of made-up ids is still bounded.
func (g *Gateway) allowWebhookRate(id string, now time.Time) bool {
	g.webhookRateMu.Lock()
	defer g.webhookRateMu.Unlock()
	cutoff := now.Add(-time.Minute)
	prune := func(ts []time.Time) []time.Time {
		keep := ts[:0]
		for _, t := range ts {
			if t.After(cutoff) {
				keep = append(keep, t)
			}
		}
		return keep
	}
	if g.webhookRate == nil {
		g.webhookRate = map[string][]time.Time{}
	}
	g.webhookTotal = prune(g.webhookTotal)
	if len(g.webhookTotal) >= webhookGlobalPerMinute {
		return false
	}
	perID, seen := g.webhookRate[id]
	if seen {
		perID = prune(perID)
	}
	if len(perID) >= webhookPerIDPerMinute {
		g.webhookRate[id] = perID
		return false
	}
	if !seen && len(g.webhookRate) >= maxWebhookRateIDs {
		g.evictWebhookRateLocked(cutoff)
	}
	g.webhookTotal = append(g.webhookTotal, now)
	g.webhookRate[id] = append(perID, now)
	return true
}

// evictWebhookRateLocked keeps the per-id buckets bounded: it drops ids
// whose last hit has expired and, when still full, evicts the least
// recently seen one. g.webhookRateMu is held.
func (g *Gateway) evictWebhookRateLocked(cutoff time.Time) {
	for k, ts := range g.webhookRate {
		if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
			delete(g.webhookRate, k)
		}
	}
	if len(g.webhookRate) < maxWebhookRateIDs {
		return
	}
	oldestKey := ""
	var oldest time.Time
	for k, ts := range g.webhookRate {
		if len(ts) == 0 {
			delete(g.webhookRate, k)
			return
		}
		if oldestKey == "" || ts[len(ts)-1].Before(oldest) {
			oldestKey, oldest = k, ts[len(ts)-1]
		}
	}
	if oldestKey != "" {
		delete(g.webhookRate, oldestKey)
	}
}

func (g *Gateway) answerWebhook(w http.ResponseWriter, r *http.Request, path string) (int, any) {
	if r.Method != http.MethodPost {
		return http.StatusMethodNotAllowed, errorBody{Error: "Method not allowed"}
	}
	wa, ok := g.opts.Automations.(WebhookAutomations)
	if !ok || wa == nil {
		return http.StatusNotFound, errorBody{Error: "Webhooks are not enabled on this host"}
	}
	rawID := strings.TrimPrefix(path, WebhookPrefix)
	if rawID == "" || strings.Contains(rawID, "/") {
		return http.StatusNotFound, errorBody{Error: "Not found"}
	}
	id, err := url.PathUnescape(rawID)
	if err != nil || id == "" || strings.Contains(id, "/") {
		return http.StatusBadRequest, errorBody{Error: "Invalid automation id"}
	}
	// Before the body is read: an unauthenticated flood must not cost a
	// 4 MiB read each time.
	if !g.allowWebhookRate(id, time.Now()) {
		w.Header().Set("Retry-After", "60")
		return http.StatusTooManyRequests, errorBody{Error: "Too many webhook requests"}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return http.StatusRequestEntityTooLarge, errorBody{Error: "Webhook payload is too large"}
		}
		return http.StatusBadRequest, errorBody{Error: "Could not read webhook body"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), automationTimeout)
	defer cancel()
	delivery, status, err := wa.DeliverWebhook(ctx, id, r.Header, r.URL.Query(), body)
	if err != nil {
		if status == 0 {
			switch {
			case errors.Is(err, ErrAutomationNotFound):
				status = http.StatusNotFound
			case errors.Is(err, ErrAutomationsElsewhere):
				status = http.StatusServiceUnavailable
			default:
				status = http.StatusInternalServerError
			}
		}
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "60")
		}
		return status, errorBody{Error: err.Error()}
	}
	if status == 0 {
		status = http.StatusAccepted
	}
	return status, delivery
}

func (g *Gateway) answerRotateWebhookSecret(r *http.Request, q url.Values) (int, any) {
	if g.classify(q.Get(TokenQuery)) == "" {
		return http.StatusUnauthorized, nil
	}
	if r.Method != http.MethodPost {
		return http.StatusMethodNotAllowed, nil
	}
	wa, ok := g.opts.Automations.(WebhookAutomations)
	if !ok || wa == nil {
		return http.StatusNotFound, nil
	}
	id := q.Get(AutomationIDQuery)
	if id == "" {
		return http.StatusBadRequest, errorBody{Error: "No automation given"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), automationTimeout)
	defer cancel()
	secret, err := wa.RotateWebhookSecret(ctx, id)
	if err != nil {
		var refused *RefusedRequest
		switch {
		case errors.As(err, &refused):
			return http.StatusBadRequest, errorBody{Error: err.Error()}
		case errors.Is(err, ErrAutomationNotFound):
			return http.StatusGone, errorBody{Error: err.Error()}
		case errors.Is(err, ErrAutomationsElsewhere):
			return http.StatusServiceUnavailable, errorBody{Error: err.Error()}
		}
		return http.StatusInternalServerError, errorBody{Error: err.Error()}
	}
	return http.StatusOK, AutomationWebhookSecret{WebhookSecret: secret}
}

// RotateAutomationWebhookSecret replaces an Automation's webhook secret and
// returns the new secret.
func (c *Client) RotateAutomationWebhookSecret(ctx context.Context, id string) (string, error) {
	var res AutomationWebhookSecret
	err := c.automationCall(ctx, http.MethodPost, AutomationRotateSecretPath, url.Values{AutomationIDQuery: {id}}, nil, &res)
	return res.WebhookSecret, err
}
