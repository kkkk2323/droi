package automations

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validRouteAutomation() Automation {
	return Automation{
		Name: "Monorepo router", Prompt: "", TriggerMode: TriggerModeWebhook,
		WebhookProvider: WebhookProviderGitHub, TargetMode: TargetModeRoute,
		Route: &RouteConfig{
			Repo:             RepoRef{URLSlug: "https://github.com/Example/Monorepo.git"},
			LifecycleMode:    "Wake",
			MissingOwnerMode: "drop",
			Fallback: []RouteFallbackRule{{
				BranchPrefix: " feature/",
				Labels:       []string{"Billing", "billing", " "},
				TitleRegex:   "^fix:",
				PathPrefixes: []string{"./src/", "src/"},
				WorkstreamID: "ws-1",
				Mode:         "Wake",
			}},
		},
	}
}

func TestRouteSaveReadSidecarAndUniqueness(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: dir}
	a := validRouteAutomation()
	a.Route.Repo.URLSlug = "github.com/example/monorepo"
	saved, err := store.Save(a)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || saved.TargetMode != TargetModeRoute || saved.Route == nil {
		t.Fatalf("saved = %+v", saved)
	}
	if saved.Route.Repo.Host != "github.com" || saved.Route.LifecycleMode != "wake" || saved.Route.MissingOwnerMode != "drop" {
		t.Fatalf("route normalized = %+v", saved.Route)
	}
	rule := saved.Route.Fallback[0]
	if rule.ID != "r1" || rule.BranchPrefix != "feature/" || len(rule.Labels) != 1 || rule.Labels[0] != "billing" ||
		len(rule.PathPrefixes) != 1 || rule.PathPrefixes[0] != "src/" || rule.Mode != "wake" {
		t.Fatalf("fallback cleaned = %+v", rule)
	}
	if saved.MaxRunsPerHour != 0 || saved.MaxRunsPerDay != 0 {
		t.Fatalf("router default caps = %d/%d", saved.MaxRunsPerHour, saved.MaxRunsPerDay)
	}

	hb, err := os.ReadFile(filepath.Join(store.Folder(saved.ID), heartbeatFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hb), "targetMode: route") || strings.Contains(string(hb), "ws-1") {
		t.Fatalf("heartbeat = %s", hb)
	}
	rb, err := os.ReadFile(filepath.Join(store.Folder(saved.ID), routeFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rb), "ws-1") || !strings.Contains(string(rb), "github.com/example/monorepo") {
		t.Fatalf("route.json = %s", rb)
	}

	got, err := store.Get(saved.ID)
	if err != nil || got.TargetMode != TargetModeRoute || got.Route == nil || got.Route.Repo.URLSlug != "github.com/example/monorepo" ||
		len(got.Route.Fallback) != 1 || got.Route.Fallback[0].ID != "r1" {
		t.Fatalf("get = (%+v, %v)", got, err)
	}

	// The same repository in another normalized identity cannot have a
	// second router.
	dup := validRouteAutomation()
	dup.Name = "Another router"
	dup.Route.Repo = RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"}
	var invalidErr *InvalidError
	if _, err := store.Save(dup); !errors.As(err, &invalidErr) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate router = %v", err)
	}
	// Updating the same router is allowed.
	saved.Name = "Renamed router"
	updated, err := store.Save(saved)
	if err != nil || updated.Name != "Renamed router" {
		t.Fatalf("update own router = (%+v, %v)", updated, err)
	}
	// A router for a different repo is allowed.
	other := validRouteAutomation()
	other.Name = "Other router"
	other.Route.Repo = RepoRef{Platform: "github", NativeKey: "example/other", URLSlug: "github.com/example/other"}
	if _, err := store.Save(other); err != nil {
		t.Fatalf("other repo router: %v", err)
	}
}

func TestRouteSidecarFailClosedOnMissingOrCorrupt(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: dir}
	a := validRouteAutomation()
	a.Route.Repo.URLSlug = "github.com/example/monorepo"
	saved, err := store.Save(a)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(store.Folder(saved.ID), routeFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(saved.ID); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("corrupt sidecar Get = %v", err)
	}
	list, err := store.List()
	if err != nil || len(list) != 1 || list[0].ID != saved.ID || !strings.Contains(list[0].Invalid, routeFile) {
		t.Fatalf("corrupt sidecar List = %+v %v", list, err)
	}

	if err := os.Remove(filepath.Join(store.Folder(saved.ID), routeFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(saved.ID); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("missing sidecar Get = %v", err)
	}
	list, _ = store.List()
	if len(list) != 1 || !strings.Contains(list[0].Invalid, "missing") {
		t.Fatalf("missing sidecar List = %+v", list)
	}

	// Corrupt JSON that is valid but an invalid route config also fails closed.
	if err := os.WriteFile(filepath.Join(store.Folder(saved.ID), routeFile), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(saved.ID); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("empty route config Get = %v", err)
	}
}

func TestRouteValidationAndCleanRules(t *testing.T) {
	a := validRouteAutomation()
	a.Route.Repo.URLSlug = "github.com/example/monorepo"
	cleaned := Clean(a)
	if err := Validate(cleaned); err != nil {
		t.Fatalf("valid router rejected: %v", err)
	}
	cleaned.Model = "m"
	cleaned.ReasoningEffort = "high"
	cleaned.Autonomy = "low"
	cleaned.WorkingDirectory = "/tmp/work"
	cleaned.MaxConcurrency = 4
	cleaned = Clean(cleaned)
	if cleaned.Model != "" || cleaned.ReasoningEffort != "" || cleaned.Autonomy != "" || cleaned.WorkingDirectory != "" || cleaned.MaxConcurrency != 0 {
		t.Fatalf("route execution fields not cleared: %+v", cleaned)
	}

	cases := []struct {
		name string
		edit func(*Automation)
		want string
	}{
		{"not webhook", func(a *Automation) { a.TriggerMode = "" }, "webhook automation"},
		{"target session", func(a *Automation) { a.TargetSessionID = "sess-1" }, "cannot target a session"},
		{"delivery mode", func(a *Automation) { a.DeliveryMode = DeliveryModeNotice }, "cannot set deliveryMode"},
		{"owned only", func(a *Automation) { a.OwnedOnly = true }, "ownedOnly"},
		{"schedule", func(a *Automation) { a.Schedule = "0 9 * * *" }, "cron schedule"},
		{"missing route", func(a *Automation) { a.Route = nil }, "needs its route configuration"},
		{"empty repo", func(a *Automation) { a.Route.Repo = RepoRef{} }, "needs a repository"},
		{"bad lifecycle", func(a *Automation) { a.Route.LifecycleMode = "shout" }, "lifecycleMode"},
		{"bad missing owner", func(a *Automation) { a.Route.MissingOwnerMode = "nope" }, "missingOwnerMode"},
		{"too many rules", func(a *Automation) {
			rules := make([]RouteFallbackRule, 0, MaxFallbackRules+1)
			for i := 0; i <= MaxFallbackRules; i++ {
				rules = append(rules, RouteFallbackRule{BranchPrefix: "x/", WorkstreamID: "ws-1"})
			}
			a.Route.Fallback = rules
		}, "at most 20"},
		{"empty rule", func(a *Automation) { a.Route.Fallback = []RouteFallbackRule{{WorkstreamID: "ws-1"}} }, "at least one condition"},
		{"bad regex", func(a *Automation) { a.Route.Fallback[0].TitleRegex = "(" }, "not a valid regular expression"},
		{"long regex", func(a *Automation) { a.Route.Fallback[0].TitleRegex = strings.Repeat("a", MaxRouteTitleRegexRunes+1) }, "titleRegex is longer"},
		{"bad rule mode", func(a *Automation) { a.Route.Fallback[0].Mode = "shout" }, "mode"},
		{"bad rule id", func(a *Automation) { a.Route.Fallback[0].ID = "bad id" }, "fallback rule id"},
		{"duplicate rule id", func(a *Automation) {
			a.Route.Fallback[0].ID = "dup"
			a.Route.Fallback = append(a.Route.Fallback, a.Route.Fallback[0])
		}, "duplicated"},
		{"bad target", func(a *Automation) { a.Route.Fallback[0].WorkstreamID = "" }, "needs a Workstream"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := a
			rc := *a.Route
			rc.Fallback = append([]RouteFallbackRule(nil), a.Route.Fallback...)
			x.Route = &rc
			tc.edit(&x)
			err := Validate(Clean(x))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}

	// Route config on a normal automation is refused.
	normal := Automation{Name: "Normal", Prompt: "Do.", Schedule: "0 9 * * *", Route: &RouteConfig{Repo: RepoRef{URLSlug: "github.com/example/monorepo"}}}
	if err := Validate(Clean(normal)); err == nil || !strings.Contains(err.Error(), "only for repository routers") {
		t.Fatalf("route on normal automation = %v", err)
	}
	// Unnamed fallback rules get stable distinct ids around explicit ones.
	clean := Clean(Automation{Name: "R", TriggerMode: TriggerModeWebhook, TargetMode: TargetModeRoute, Route: &RouteConfig{
		Repo: RepoRef{URLSlug: "github.com/example/monorepo"},
		Fallback: []RouteFallbackRule{
			{BranchPrefix: "a/", WorkstreamID: "ws-1"},
			{ID: "r1", BranchPrefix: "b/", WorkstreamID: "ws-1"},
			{BranchPrefix: "c/", WorkstreamID: "ws-1"},
		},
	}})
	if clean.Route.Fallback[0].ID != "r2" || clean.Route.Fallback[1].ID != "r1" || clean.Route.Fallback[2].ID != "r3" {
		t.Fatalf("generated ids = %+v", clean.Route.Fallback)
	}
}

func TestRouteConfigJSONAndFallbackMatching(t *testing.T) {
	rule := RouteFallbackRule{
		ID: "r1", BranchPrefix: "feature/", Labels: []string{"bug", "payments"},
		TitleRegex: "^fix: ", PathPrefixes: []string{"src/"}, WorkstreamID: "ws-1",
	}
	ev := WebhookEvent{
		SourceBranch: "feature/pay", Labels: []string{"Bug"}, Title: "fix: crash",
		ChangedPaths: []string{"./src/main.go"},
	}
	if !rule.Matches(ev) {
		t.Fatal("matching rule did not match")
	}
	for _, mutate := range []func(*WebhookEvent){
		func(e *WebhookEvent) { e.SourceBranch = "bug/pay" },
		func(e *WebhookEvent) { e.Labels = []string{"docs"} },
		func(e *WebhookEvent) { e.Title = "chore: cleanup" },
		func(e *WebhookEvent) { e.ChangedPaths = nil },
		func(e *WebhookEvent) { e.ChangedPaths = []string{"docs/a.md"} },
	} {
		e := ev
		mutate(&e)
		if rule.Matches(e) {
			t.Fatalf("rule matched with condition broken: %+v", e)
		}
	}

	b, err := json.Marshal(validRouteAutomation())
	if err != nil || !strings.Contains(string(b), "\"targetMode\":\"route\"") || !strings.Contains(string(b), "\"fallback\"") {
		t.Fatalf("json = %s %v", b, err)
	}
}
