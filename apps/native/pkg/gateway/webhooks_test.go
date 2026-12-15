package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

type fakeWebhookAutomations struct {
	fakeAutomations
	gotID      string
	gotBody    string
	gotToken   string
	nextSecret string
}

func (f *fakeWebhookAutomations) DeliverWebhook(_ context.Context, id string, headers http.Header, body []byte) (WebhookDelivery, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotID = id
	f.gotBody = string(body)
	f.gotToken = headers.Get("X-Codeup-Token")
	if f.gotToken != "secret-ok" {
		return WebhookDelivery{}, http.StatusUnauthorized, http.ErrNoCookie
	}
	return WebhookDelivery{Status: "accepted", RunID: "run-9", EventKey: "codeup:1!2@abc"}, http.StatusAccepted, nil
}

func (f *fakeWebhookAutomations) RotateWebhookSecret(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.find(id); err != nil {
		return "", err
	}
	return f.nextSecret, nil
}

func TestGatewayWebhookRouteAndRotateSecret(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{
			list:   []Automation{{ID: "pr-review", Name: "PR Review", TriggerMode: "webhook"}},
			paused: map[string]bool{},
		},
		nextSecret: "whsec_rotated_123",
	}
	gw, err := Start(Options{
		Port:         0,
		PairingToken: func() string { return "pair-tok" },
		Automations:  au,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = gw.Close() }()

	// GET on /webhooks/<id> -> 405.
	resp, err := http.Get(gw.URL() + "/webhooks/pr-review")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /webhooks/pr-review = %d, want 405", resp.StatusCode)
	}

	// POST with bad token -> 401 (no Pairing Token required on webhook route).
	reqBad, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review", bytes.NewBufferString(`{"hello":1}`))
	reqBad.Header.Set("X-Codeup-Token", "wrong")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad webhook token = %d, want 401", respBad.StatusCode)
	}

	// POST with valid webhook token -> 202 Accepted.
	reqOK, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review", bytes.NewBufferString(`{"hello":2}`))
	reqOK.Header.Set("X-Codeup-Token", "secret-ok")
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = respOK.Body.Close() }()
	if respOK.StatusCode != http.StatusAccepted {
		t.Fatalf("valid webhook = %d, want 202", respOK.StatusCode)
	}
	var deliv WebhookDelivery
	if err := json.NewDecoder(respOK.Body).Decode(&deliv); err != nil {
		t.Fatal(err)
	}
	if deliv.Status != "accepted" || deliv.RunID != "run-9" || au.gotID != "pr-review" {
		t.Fatalf("unexpected delivery: %+v (gotID=%q)", deliv, au.gotID)
	}

	// Rotate secret through Gateway Client (requires Pairing Token).
	cl, err := NewClient(daemonURL(gw.URL(), "pair-tok"))
	if err != nil {
		t.Fatal(err)
	}
	sec, err := cl.RotateAutomationWebhookSecret(context.Background(), "pr-review")
	if err != nil || sec != "whsec_rotated_123" {
		t.Fatalf("RotateAutomationWebhookSecret = (%q, %v)", sec, err)
	}
}
