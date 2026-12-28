package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"
)

type fakeWebhookAutomations struct {
	fakeAutomations
	gotID      string
	gotBody    string
	gotToken   string
	gotQuery   string
	nextSecret string
	deliveries int
}

func (f *fakeWebhookAutomations) DeliverWebhook(_ context.Context, id string, headers http.Header, query url.Values, body []byte) (WebhookDelivery, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deliveries++
	f.gotID = id
	f.gotBody = string(body)
	f.gotToken = headers.Get("X-Codeup-Token")
	f.gotQuery = ""
	if q, ok := query["secret"]; ok && len(q) > 0 {
		f.gotQuery = q[0]
	}
	if f.gotToken == "limited" {
		return WebhookDelivery{}, http.StatusTooManyRequests, http.ErrNoCookie
	}
	if f.gotToken != "secret-ok" && f.gotQuery != "secret-ok" {
		return WebhookDelivery{}, http.StatusUnauthorized, http.ErrNoCookie
	}
	return WebhookDelivery{Status: "dispatched", DeliveryID: "d_9", RunID: "run-9", EventKey: "codeup:1!2@abc"}, http.StatusAccepted, nil
}

func (f *fakeWebhookAutomations) RotateWebhookSecret(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.find(id); err != nil {
		return "", err
	}
	return f.nextSecret, nil
}

func newWebhookGateway(t *testing.T, au *fakeWebhookAutomations) *Gateway {
	t.Helper()
	gw, err := Start(Options{
		Port:         0,
		PairingToken: func() string { return "pair-tok" },
		Automations:  au,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = gw.Close() })
	return gw
}

func TestGatewayWebhookRouteAndRotateSecret(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{
			list:   []Automation{{ID: "pr-review", Name: "PR Review", TriggerMode: "webhook"}},
			paused: map[string]bool{},
		},
		nextSecret: "whsec_rotated_123",
	}
	gw := newWebhookGateway(t, au)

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
	if deliv.Status != "dispatched" || deliv.DeliveryID != "d_9" || deliv.RunID != "run-9" || au.gotID != "pr-review" {
		t.Fatalf("unexpected delivery: %+v (gotID=%q)", deliv, au.gotID)
	}

	// ?secret= reaches the Host as the query's secret.
	reqQuery, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review?secret=secret-ok", bytes.NewBufferString(`{"hello":3}`))
	respQuery, err := http.DefaultClient.Do(reqQuery)
	if err != nil {
		t.Fatal(err)
	}
	_ = respQuery.Body.Close()
	if respQuery.StatusCode != http.StatusAccepted || au.gotQuery != "secret-ok" {
		t.Fatalf("?secret= webhook = %d, host saw query %q", respQuery.StatusCode, au.gotQuery)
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

func TestGatewayWebhookPostAuthLimitKeepsRetryAfter(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{list: []Automation{{ID: "pr-review", TriggerMode: "webhook"}}, paused: map[string]bool{}},
	}
	gw := newWebhookGateway(t, au)
	req, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review", bytes.NewBufferString(`{}`))
	req.Header.Set("X-Codeup-Token", "limited")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("post-auth 429 = %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestGatewayWebhookBodyLimit(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{list: []Automation{{ID: "pr-review", TriggerMode: "webhook"}}, paused: map[string]bool{}},
	}
	gw := newWebhookGateway(t, au)
	big := bytes.NewBuffer(make([]byte, maxWebhookBody+1))
	req, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review", big)
	req.Header.Set("X-Codeup-Token", "secret-ok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body = %d, want 413", resp.StatusCode)
	}
}

func TestGatewayWebhookPreAuthLimitRunsBeforeTheBody(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{list: []Automation{{ID: "pr-review", TriggerMode: "webhook"}}, paused: map[string]bool{}},
	}
	gw := newWebhookGateway(t, au)
	url := gw.URL() + "/webhooks/pr-review"
	for i := 0; i < webhookPerIDPerMinute; i++ {
		req, _ := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(`{}`))
		req.Header.Set("X-Codeup-Token", "wrong")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("request %d = %d, want 401", i, resp.StatusCode)
		}
	}
	// The next request is refused before its oversize body is read: 429, not 413.
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewBuffer(make([]byte, maxWebhookBody+1)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("over the per-id limit = %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if au.deliveries != webhookPerIDPerMinute {
		t.Fatalf("host saw %d deliveries, want %d", au.deliveries, webhookPerIDPerMinute)
	}
}

func TestGatewayWebhookPreAuthLimitIsGlobalToo(t *testing.T) {
	au := &fakeWebhookAutomations{
		fakeAutomations: fakeAutomations{list: []Automation{{ID: "pr-review", TriggerMode: "webhook"}}, paused: map[string]bool{}},
	}
	gw := newWebhookGateway(t, au)
	for i := 0; i < webhookGlobalPerMinute; i++ {
		req, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/id-"+strconv.Itoa(i), bytes.NewBufferString(`{}`))
		req.Header.Set("X-Codeup-Token", "wrong")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("request %d = %d, want 401", i, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, gw.URL()+"/webhooks/pr-review", bytes.NewBufferString(`{}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over the global limit = %d, want 429", resp.StatusCode)
	}
}

func TestGatewayWebhookPreAuthRateMapIsBounded(t *testing.T) {
	gw := &Gateway{}
	now := time.Now()
	for minute := 0; minute < 5; minute++ {
		for i := 0; i < webhookGlobalPerMinute; i++ {
			id := "id-" + strconv.Itoa(minute) + "-" + strconv.Itoa(i)
			if !gw.allowWebhookRate(id, now) {
				t.Fatalf("minute %d request %d refused", minute, i)
			}
		}
		gw.webhookRateMu.Lock()
		n := len(gw.webhookRate)
		gw.webhookRateMu.Unlock()
		if n > maxWebhookRateIDs {
			t.Fatalf("minute %d tracks %d ids, want at most %d", minute, n, maxWebhookRateIDs)
		}
		now = now.Add(time.Minute)
	}
	// A flood of new ids past the cap never grows the map past its bound,
	// and one id's own minute limit still holds.
	fresh := now
	for i := 0; i < webhookGlobalPerMinute; i++ {
		if !gw.allowWebhookRate("flood-"+strconv.Itoa(i), fresh) {
			t.Fatalf("flood request %d refused", i)
		}
	}
	gw.webhookRateMu.Lock()
	n := len(gw.webhookRate)
	gw.webhookRateMu.Unlock()
	if n > maxWebhookRateIDs {
		t.Fatalf("after the flood %d ids are tracked, want at most %d", n, maxWebhookRateIDs)
	}
	hotNow := fresh.Add(time.Minute)
	for i := 0; i < webhookPerIDPerMinute; i++ {
		if !gw.allowWebhookRate("hot", hotNow) {
			t.Fatalf("hot request %d refused", i)
		}
	}
	if gw.allowWebhookRate("hot", hotNow) {
		t.Fatal("an id over its per-minute limit was allowed")
	}
}
