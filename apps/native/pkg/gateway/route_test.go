package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAutomationAndWorkstreamRouteJSON(t *testing.T) {
	a := Automation{
		ID: "router", Name: "Monorepo router", TriggerMode: "webhook", TargetMode: "route",
		Route: &RouteConfig{
			Repo:             RepoRefView{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
			LifecycleMode:    "wake",
			MissingOwnerMode: "drop",
			Fallback: []RouteFallbackRule{{
				ID: "r1", BranchPrefix: "feature/", Labels: []string{"bug"},
				TitleRegex: "^fix: ", PathPrefixes: []string{"src/"}, WorkstreamID: "ws-1", Mode: "wake",
			}},
		},
	}
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var got Automation
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.TargetMode != "route" || got.Route == nil || got.Route.Repo.URLSlug != "github.com/example/monorepo" ||
		got.Route.LifecycleMode != "wake" || got.Route.MissingOwnerMode != "drop" ||
		len(got.Route.Fallback) != 1 || got.Route.Fallback[0].ID != "r1" || got.Route.Fallback[0].TitleRegex != "^fix: " {
		t.Fatalf("automation round trip = %+v", got)
	}
	if !strings.Contains(string(b), "\"targetMode\":\"route\"") || !strings.Contains(string(b), "\"repo\"") {
		t.Fatalf("automation JSON = %s", b)
	}

	w := Workstream{
		ID: "ws-1", Title: "Payments", Workspace: "/home/example/repo", Agents: []WorkstreamAgent{},
		Repositories: []RepoRefView{{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"}},
	}
	wb, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	var gotW Workstream
	if err := json.Unmarshal(wb, &gotW); err != nil {
		t.Fatal(err)
	}
	if len(gotW.Repositories) != 1 || gotW.Repositories[0].URLSlug != "github.com/example/monorepo" || gotW.Repositories[0].Host != "github.com" {
		t.Fatalf("workstream repositories = %+v", gotW.Repositories)
	}
	repoJSON, _ := json.Marshal(gotW.Repositories)
	if strings.Contains(string(repoJSON), "/home/example/repo") {
		t.Fatalf("repositories leak local path: %s", repoJSON)
	}
}
