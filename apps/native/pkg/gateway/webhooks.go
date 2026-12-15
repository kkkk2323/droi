package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	// WebhookPrefix is the inbound HTTP webhook path prefix: /webhooks/<id>.
	// Authenticated by each Automation's own webhook secret, not the Pairing Token.
	WebhookPrefix = "/webhooks/"
	// AutomationRotateSecretPath rotates an Automation's webhook secret, to a
	// POST with AutomationIDQuery; answers AutomationWebhookSecret.
	AutomationRotateSecretPath = "/automations/webhook-secret"

	// maxWebhookBody bounds one inbound webhook payload (4 MiB).
	maxWebhookBody = 4 << 20
)

// WebhookDelivery is the JSON answer to an inbound /webhooks/<id> POST.
type WebhookDelivery struct {
	Status       string `json:"status"`
	RunID        string `json:"runId,omitempty"`
	EventKey     string `json:"eventKey,omitempty"`
	EventSummary string `json:"eventSummary,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// AutomationWebhookSecret is AutomationRotateSecretPath's answer.
type AutomationWebhookSecret struct {
	WebhookSecret string `json:"webhookSecret"`
}

// WebhookAutomations is an optional extension of Automations for Host
// implementations that accept inbound webhooks.
type WebhookAutomations interface {
	DeliverWebhook(ctx context.Context, id string, headers http.Header, body []byte) (WebhookDelivery, int, error)
	RotateWebhookSecret(ctx context.Context, id string) (string, error)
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
	delivery, status, err := wa.DeliverWebhook(ctx, id, r.Header, body)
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
