package automations

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/webhook"
)

func TestRecentBodiesStoreKeepsNewestThousand(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	a, err := s.Save(Automation{Name: "Webhook", Prompt: "Go.", TriggerMode: TriggerModeWebhook, WebhookProvider: WebhookProviderGeneric})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(time.Second)
	list := make([]RecentBody, 0, MaxRecentBodies+5)
	for i := range MaxRecentBodies + 5 {
		list = append(list, RecentBody{Hash: fmt.Sprintf("hash-%04d", i), At: base.Add(time.Duration(i) * time.Second)})
	}
	if err := s.SaveRecentBodies(a.ID, list); err != nil {
		t.Fatal(err)
	}
	got, err := s.RecentBodies(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxRecentBodies {
		t.Fatalf("got %d recent bodies, want %d", len(got), MaxRecentBodies)
	}
	if got[0].Hash != "hash-0005" || got[len(got)-1].Hash != "hash-1004" {
		t.Fatalf("kept range %q..%q", got[0].Hash, got[len(got)-1].Hash)
	}
}

type testWebhookProvider struct {
	name, label string
	verify      func(string, webhook.Request) (string, bool)
	parse       func(string, webhook.Request) (webhook.Event, bool, string, error)
}

func (p testWebhookProvider) Name() string  { return p.name }
func (p testWebhookProvider) Label() string { return p.label }
func (p testWebhookProvider) Verify(secret string, req webhook.Request) (string, bool) {
	if p.verify != nil {
		return p.verify(secret, req)
	}
	return p.name, req.Headers.Get("X-Secret") == secret
}
func (p testWebhookProvider) Parse(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
	if p.parse != nil {
		return p.parse(platform, req)
	}
	return webhook.Event{Platform: platform, EventType: "alert", Summary: "test alert", RawPayload: string(req.Body)}, true, "", nil
}

func TestRegisterWebhookProviderValidatesNamesAndOrder(t *testing.T) {
	t.Cleanup(ResetWebhookProvidersForTest)
	ResetWebhookProvidersForTest()
	if err := RegisterWebhookProvider(nil); err == nil {
		t.Fatal("nil provider accepted")
	}
	for _, p := range []webhook.Provider{
		testWebhookProvider{name: "", label: "Empty"},
		testWebhookProvider{name: "Bad_Name", label: "Bad"},
		testWebhookProvider{name: "UPPER", label: "Upper"},
		testWebhookProvider{name: "has space", label: "Space"},
	} {
		if err := RegisterWebhookProvider(p); err == nil {
			t.Fatalf("invalid provider %q accepted", p.Name())
		}
	}
	for _, reserved := range []string{WebhookProviderGit, WebhookProviderGitHub, WebhookProviderCodeup, WebhookProviderGeneric} {
		if err := RegisterWebhookProvider(testWebhookProvider{name: reserved, label: reserved}); !errors.Is(err, ErrWebhookProviderReserved) {
			t.Fatalf("reserved %q: %v", reserved, err)
		}
	}
	if err := RegisterWebhookProvider(testWebhookProvider{name: "z-alerts", label: "Z Alerts"}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWebhookProvider(testWebhookProvider{name: "a-alerts", label: "A Alerts"}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWebhookProvider(testWebhookProvider{name: "z-alerts", label: "Dup"}); err == nil {
		t.Fatal("duplicate provider accepted")
	}
	if p, ok := LookupWebhookProvider("a-alerts"); !ok || p.Name() != "a-alerts" {
		t.Fatalf("lookup = %v %v", p, ok)
	}
	if !ValidWebhookProvider("a-alerts") || ValidWebhookProvider("missing") {
		t.Fatal("ValidWebhookProvider wrong")
	}
	if label, ok := WebhookProviderLabel("a-alerts"); !ok || label != "A Alerts" {
		t.Fatalf("label = %q %v", label, ok)
	}
	if _, ok := WebhookProviderLabel("missing"); ok {
		t.Fatal("unknown label ok")
	}
	names := WebhookProviderNames()
	want := []string{WebhookProviderGit, WebhookProviderGitHub, WebhookProviderCodeup, WebhookProviderGeneric, "a-alerts", "z-alerts"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("names = %v, want %v", names, want)
	}
}

func TestWebhookProviderValidationAndUnknownDelivery(t *testing.T) {
	t.Cleanup(ResetWebhookProvidersForTest)
	ResetWebhookProvidersForTest()
	if err := RegisterWebhookProvider(testWebhookProvider{name: "custom-alerts", label: "Custom Alerts"}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(Automation{Name: "Custom", Prompt: "Go.", TriggerMode: TriggerModeWebhook, WebhookProvider: "custom-alerts"}); err != nil {
		t.Fatalf("custom provider refused: %v", err)
	}
	err := Validate(Automation{Name: "Unknown", Prompt: "Go.", TriggerMode: TriggerModeWebhook, WebhookProvider: "gone"})
	if err == nil || !strings.Contains(err.Error(), "custom-alerts") {
		t.Fatalf("unknown provider Validate = %v", err)
	}
	if _, ok, err := VerifyWebhookChecked("gone", "secret", http.Header{}, nil, []byte(`{}`)); !errors.Is(err, ErrUnknownWebhookProvider) || ok {
		t.Fatalf("unknown Verify = ok=%v err=%v", ok, err)
	}
	if _, _, _, err := ParseWebhookEventFor("gone", "gone", http.Header{}, nil, []byte(`{}`)); !errors.Is(err, ErrUnknownWebhookProvider) {
		t.Fatalf("unknown Parse = %v", err)
	}
}

func TestWebhookProviderPanicsAreRecovered(t *testing.T) {
	t.Cleanup(ResetWebhookProvidersForTest)
	ResetWebhookProvidersForTest()
	if err := RegisterWebhookProvider(testWebhookProvider{
		name: "panic-verify", label: "Panic Verify",
		verify: func(string, webhook.Request) (string, bool) { panic("boom") },
	}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWebhookProvider(testWebhookProvider{
		name: "panic-parse", label: "Panic Parse",
		parse: func(string, webhook.Request) (webhook.Event, bool, string, error) { panic("boom") },
	}); err != nil {
		t.Fatal(err)
	}
	webhookProviders.mu.Lock()
	webhookProviders.providers["panic-label"] = panicLabelProvider{}
	webhookProviders.mu.Unlock()
	if _, ok := WebhookProviderLabel("panic-label"); ok {
		t.Fatal("panicking label reported ok")
	}
	if _, ok, err := VerifyWebhookChecked("panic-verify", "secret", http.Header{}, nil, []byte(`{}`)); !errors.Is(err, ErrWebhookProviderFailed) || ok {
		t.Fatalf("panic Verify = ok=%v err=%v", ok, err)
	}
	if _, ok := VerifyWebhook("panic-verify", "secret", http.Header{}, nil, []byte(`{}`)); ok {
		t.Fatal("panic Verify returned ok")
	}
	if _, _, _, err := ParseWebhookEventFor("panic-parse", "panic-parse", http.Header{}, nil, []byte(`{}`)); !errors.Is(err, ErrWebhookProviderFailed) {
		t.Fatalf("panic Parse = %v", err)
	}
	if _, _, _, err := ParseWebhookEventFor("panic-verify", "panic-verify", http.Header{}, nil, []byte(`{}`)); err != nil {
		t.Fatalf("normal provider refused: %v", err)
	}
}

type panicLabelProvider struct{}

func (panicLabelProvider) Name() string                                  { return "panic-label" }
func (panicLabelProvider) Label() string                                 { panic("label") }
func (panicLabelProvider) Verify(string, webhook.Request) (string, bool) { return "", false }
func (panicLabelProvider) Parse(string, webhook.Request) (webhook.Event, bool, string, error) {
	return webhook.Event{}, false, "", nil
}

func TestExtensionProviderVerifyParseNormalizesAndWraps(t *testing.T) {
	t.Cleanup(ResetWebhookProvidersForTest)
	ResetWebhookProvidersForTest()
	longSummary := "line one\n" + strings.Repeat("x", 300)
	longKey := strings.Repeat("k", 300)
	if err := RegisterWebhookProvider(testWebhookProvider{
		name: "custom-alerts", label: "Custom Alerts",
		verify: func(secret string, req webhook.Request) (string, bool) {
			return "custom-alerts", secret == "s3cret" && req.Headers.Get("X-Signature") == "ok" && req.Query.Get("q") == "1"
		},
		parse: func(platform string, req webhook.Request) (webhook.Event, bool, string, error) {
			return webhook.Event{
				Platform: platform, EventType: "alert\nType", Action: "fired",
				Title: "Disk\nfull", Summary: longSummary, EventKey: longKey,
				RawPayload: string(req.Body),
			}, true, "", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	h.Set("X-Signature", "ok")
	platform, ok, err := VerifyWebhookChecked("custom-alerts", "s3cret", h, url.Values{"q": {"1"}}, []byte(`{"status":"firing"}`))
	if err != nil || !ok || platform != "custom-alerts" {
		t.Fatalf("Verify = %q %v %v", platform, ok, err)
	}
	ev, relevant, _, err := ParseWebhookEventFor("custom-alerts", platform, h, url.Values{"q": {"1"}}, []byte(`{"status":"firing"}`))
	if err != nil || !relevant {
		t.Fatalf("Parse = %+v %v %v", ev, relevant, err)
	}
	if ev.Platform != "custom-alerts" || ev.EventType != "alert Type" || ev.Title != "Disk full" {
		t.Fatalf("normalized event %+v", ev)
	}
	if strings.Contains(ev.Summary, "\n") || len(ev.Summary) > 200 || len(ev.EventKey) > 200 {
		t.Fatalf("summary/key not normalized: %q %q", ev.Summary, ev.EventKey)
	}
	header := ev.PromptHeader()
	if !strings.Contains(header, EventWarning) || !strings.Contains(header, "<droi-event-data>") || !strings.Contains(header, "Disk full") {
		t.Fatalf("PromptHeader = %q", header)
	}
}
