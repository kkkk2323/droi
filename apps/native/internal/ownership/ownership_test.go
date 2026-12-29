package ownership

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

func TestRepoNormalizationAndMatching(t *testing.T) {
	githubPR, n, ok := ParsePRURL("https://github.com/Example/Monorepo/pull/12/checks?tab=1")
	if !ok || n != 12 {
		t.Fatalf("ParsePRURL = (%+v, %d, %v)", githubPR, n, ok)
	}
	if githubPR.Platform != "github" || githubPR.NativeKey != "example/monorepo" ||
		githubPR.URLSlug != "github.com/example/monorepo" || githubPR.Host != "github.com" {
		t.Fatalf("unexpected GitHub repo: %+v", githubPR)
	}

	codeupPR, n, ok := ParsePRURL("https://codeup.example.com/team/web/change/42")
	if !ok || n != 42 {
		t.Fatalf("ParsePRURL codeup = (%+v, %d, %v)", codeupPR, n, ok)
	}
	if codeupPR.Platform != "codeup" || codeupPR.NativeKey != "" || codeupPR.URLSlug != "codeup.example.com/team/web" {
		t.Fatalf("unexpected Codeup repo: %+v", codeupPR)
	}

	for _, raw := range []string{
		"https://gitlab.example.com/group/sub/proj/-/merge_requests/7",
		"https://gitlab.example.com/group/sub/proj/merge_requests/8",
	} {
		ref, num, ok := ParsePRURL(raw)
		if !ok || num == 0 || ref.Platform != "gitlab" || ref.URLSlug != "gitlab.example.com/group/sub/proj" {
			t.Errorf("ParsePRURL(%q) = (%+v, %d, %v)", raw, ref, num, ok)
		}
	}

	for _, raw := range []string{
		"https://github.com/Example/Monorepo.git",
		"https://github.com/example/monorepo/",
		"git@github.com:Example/Monorepo.git",
		"ssh://git@github.com/example/monorepo.git",
	} {
		ref, ok := RepoFromRemote(raw)
		if !ok || ref.URLSlug != "github.com/example/monorepo" {
			t.Errorf("RepoFromRemote(%q) = (%+v, %v)", raw, ref, ok)
		}
	}

	githubRemote, _ := RepoFromRemote("git@github.com:example/monorepo.git")
	ev, ok := EventRepo(automations.WebhookEvent{
		Platform: "github", Repo: "Example/Monorepo",
		RepoURL: "https://github.com/example/monorepo",
		URL:     "https://github.com/example/monorepo/pull/12",
	})
	if !ok || ev.NativeKey != "example/monorepo" || ev.URLSlug != "github.com/example/monorepo" {
		t.Fatalf("EventRepo github = (%+v, %v)", ev, ok)
	}
	if !Matches(ev, githubRemote) || !Matches(ev, githubPR) {
		t.Fatalf("github event %+v does not match remote %+v or PR %+v", ev, githubRemote, githubPR)
	}

	codeupEv, ok := EventRepo(automations.WebhookEvent{
		Platform: "codeup", Repo: "123456",
		RepoURL: "https://codeup.example.com/team/web.git",
		URL:     "https://codeup.example.com/team/web/change/42",
	})
	if !ok || codeupEv.NativeKey != "123456" || codeupEv.URLSlug != "codeup.example.com/team/web" {
		t.Fatalf("EventRepo codeup = (%+v, %v)", codeupEv, ok)
	}
	codeupRemote, _ := RepoFromRemote("https://codeup.example.com/team/web.git")
	if !Matches(codeupEv, codeupRemote) || !Matches(codeupEv, codeupPR) {
		t.Fatalf("codeup event %+v does not match remote or PR", codeupEv)
	}

	if _, ok := EventRepo(automations.WebhookEvent{Platform: "github", RepoName: "monorepo"}); ok {
		t.Fatal("RepoName alone produced a repository identity")
	}
	if Matches(RepoRef{NativeKey: "monorepo"}, RepoRef{URLSlug: "github.com/example/monorepo"}) {
		t.Fatal("bare repository name matched a URL slug")
	}
	if Matches(RepoRef{URLSlug: "github.com/other/monorepo"}, RepoRef{URLSlug: "github.com/example/monorepo"}) {
		t.Fatal("different repository paths matched")
	}
	if Matches(RepoRef{URLSlug: "github.example.com/example/monorepo"}, RepoRef{URLSlug: "github.com/example/monorepo"}) {
		t.Fatal("different hosts matched")
	}
	if Matches(RepoRef{Platform: "github", NativeKey: "example/monorepo"}, RepoRef{Platform: "gitlab", NativeKey: "example/monorepo"}) {
		t.Fatal("different platforms matched on native key")
	}
	if Matches(RepoRef{Host: "github.com"}, RepoRef{Host: "github.com"}) {
		t.Fatal("host alone matched")
	}
}

func TestExtractPRLinksIgnoresCodeAndDeduplicates(t *testing.T) {
	text := "See https://github.com/Example/Monorepo/pull/12. Again https://github.com/example/monorepo/pull/12#discussion_r1\n" +
		"inline \x60https://github.com/example/monorepo/pull/99\x60\n" +
		"\x60\x60\x60\nhttps://github.com/example/monorepo/pull/100\n\x60\x60\x60\n" +
		"https://codeup.example.com/team/web/change/42"
	links := ExtractPRLinks(text)
	if len(links) != 2 {
		t.Fatalf("ExtractPRLinks = %+v, want 2", links)
	}
	if links[0].Number != 12 || links[0].Repo.NativeKey != "example/monorepo" {
		t.Fatalf("first link = %+v", links[0])
	}
	if links[1].Number != 42 || links[1].Repo.URLSlug != "codeup.example.com/team/web" {
		t.Fatalf("second link = %+v", links[1])
	}
}

func TestStorePersistsAndPreservesFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "ownership.json")
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	store := Open(path, func() time.Time { return now }, nil)
	entry := Entry{
		Repo:     RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"},
		PRNumber: 7, URL: "https://github.com/example/monorepo/pull/7",
		WorkstreamID: "ws-a", AgentSessionID: "ses-a", TaskID: "pr-task-1", Source: SourceTask,
	}
	if !store.Record(entry) {
		t.Fatal("first Record = false")
	}
	if store.Record(entry) {
		t.Fatal("duplicate Record = true")
	}
	now = now.Add(2 * time.Minute)
	if !store.RecordOwned(Entry{
		Repo: entry.Repo, PRNumber: 7, WorkstreamID: "ws-a", AgentSessionID: "ses-a",
		Source: SourceBranch, SourceBranch: "feat/pay",
	}) {
		t.Fatal("RecordOwned = false")
	}
	entries := store.Entries()
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[0]
	if got.TaskID != "pr-task-1" || got.URL != entry.URL || got.Source != SourceTask || got.SourceBranch != "feat/pay" {
		t.Fatalf("refresh lost fields: %+v", got)
	}
	if got.UpdatedAt != now.Format(time.RFC3339) {
		t.Fatalf("UpdatedAt = %q, want %q", got.UpdatedAt, now.Format(time.RFC3339))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var disk diskFile
	if err := json.Unmarshal(b, &disk); err != nil || disk.Version != 1 || len(disk.PRs) != 1 {
		t.Fatalf("ownership.json = %s (err=%v)", b, err)
	}
	reloaded := Open(path, nil, nil)
	if len(reloaded.Entries()) != 1 || reloaded.Entries()[0].PRNumber != 7 {
		t.Fatalf("reloaded entries = %+v", reloaded.Entries())
	}
	if err := os.WriteFile(path, []byte("{bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	logged := ""
	corrupt := Open(path, nil, func(s string) { logged = s })
	if len(corrupt.Entries()) != 0 || logged == "" {
		t.Fatalf("corrupt cache: entries=%+v logged=%q", corrupt.Entries(), logged)
	}
	if store.Record(Entry{Repo: RepoRef{}, PRNumber: 1, WorkstreamID: "ws"}) ||
		store.Record(Entry{Repo: entry.Repo, PRNumber: 0, WorkstreamID: "ws"}) ||
		store.Record(Entry{Repo: entry.Repo, PRNumber: 1, WorkstreamID: ""}) {
		t.Fatal("invalid entry was recorded")
	}
}

func TestTrimEntriesCapsGlobalAndPerWorkstream(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	at := func(sec int) string { return base.Add(time.Duration(sec) * time.Second).Format(time.RFC3339) }
	makeEntry := func(ws string, n, sec int) Entry {
		return Entry{Repo: RepoRef{NativeKey: "example/monorepo"}, PRNumber: n, WorkstreamID: ws, UpdatedAt: at(sec)}
	}

	var perWS []Entry
	for i := 1; i <= 205; i++ {
		perWS = append(perWS, makeEntry("ws-a", i, i))
	}
	perWS = append(perWS, makeEntry("ws-b", 1, 0), makeEntry("ws-b", 2, 1), makeEntry("ws-b", 3, 2))
	trimmed := trimEntries(perWS)
	counts := map[string]int{}
	for _, e := range trimmed {
		counts[e.WorkstreamID]++
	}
	if counts["ws-a"] != MaxPerWorkstream || counts["ws-b"] != 3 {
		t.Fatalf("per-workstream counts = %+v, want ws-a=%d ws-b=3", counts, MaxPerWorkstream)
	}
	foundOldest, foundNewest := false, false
	for _, e := range trimmed {
		if e.WorkstreamID == "ws-b" {
			continue
		}
		if e.PRNumber <= 5 {
			foundOldest = true
		}
		if e.PRNumber == 205 {
			foundNewest = true
		}
	}
	if foundOldest || !foundNewest {
		t.Fatalf("per-workstream eviction kept oldest=%v newest=%v", foundOldest, foundNewest)
	}

	var global []Entry
	for i := 0; i < MaxEntries+8; i++ {
		global = append(global, makeEntry("ws-"+string(rune('a'+i%6)), i+1, i))
	}
	trimmed = trimEntries(global)
	if len(trimmed) != MaxEntries {
		t.Fatalf("global len = %d, want %d", len(trimmed), MaxEntries)
	}
	for _, e := range trimmed {
		if e.UpdatedAt < at(8) {
			t.Fatalf("global eviction kept an old entry: %+v", e)
		}
	}
}

func TestMatchesRejectsCrossHostAndCrossPlatform(t *testing.T) {
	enterprise := RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.example.com/example/monorepo", Host: "github.example.com"}
	public := RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"}
	gitlab := RepoRef{URLSlug: "gitlab.example.com/example/monorepo", Host: "gitlab.example.com"}
	if Matches(enterprise, public) {
		t.Fatal("enterprise and public GitHub matched on NativeKey")
	}
	if Matches(public, gitlab) {
		t.Fatal("public GitHub matched a GitLab host with the same path")
	}
	if Matches(RepoRef{Platform: "github", NativeKey: "example/monorepo"}, gitlab) {
		t.Fatal("GitHub NativeKey without a host bridged to a GitLab URLSlug")
	}
	if Matches(RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "github.com"}, gitlab) {
		t.Fatal("GitHub NativeKey bridged across hosts")
	}
	if Matches(RepoRef{Platform: "github", NativeKey: "example/monorepo"}, RepoRef{Platform: "gitlab", URLSlug: "gitlab.example.com/example/monorepo"}) {
		t.Fatal("GitHub NativeKey bridged to a GitLab platform ref")
	}
	if !Matches(public, RepoRef{URLSlug: "github.com/example/monorepo", Host: "github.com"}) {
		t.Fatal("same-host GitHub remote should match")
	}
}

func TestStoreRecordDoesNotDowngradeSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ownership.json")
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	store := Open(path, func() time.Time { return now }, nil)
	repo := RepoRef{Platform: "github", NativeKey: "example/monorepo", URLSlug: "github.com/example/monorepo", Host: "github.com"}
	task := Entry{
		Repo: repo, PRNumber: 9, URL: "https://github.com/example/monorepo/pull/9",
		WorkstreamID: "ws-a", AgentSessionID: "ses-a", TaskID: "pr-task-9", Source: SourceTask,
	}
	if !store.Record(task) {
		t.Fatal("task Record = false")
	}
	now = now.Add(time.Minute)
	report := Entry{
		Repo: repo, PRNumber: 9, URL: task.URL,
		WorkstreamID: "ws-a", AgentSessionID: "ses-a", Source: SourceReport,
	}
	if store.Record(report) {
		t.Fatal("lower-priority report changed the task entry")
	}
	entries := store.Entries()
	if len(entries) != 1 || entries[0].Source != SourceTask || entries[0].TaskID != "pr-task-9" {
		t.Fatalf("report downgraded task entry: %+v", entries)
	}
	now = now.Add(time.Minute)
	if !store.RecordOwned(Entry{
		Repo: repo, PRNumber: 9, WorkstreamID: "ws-a", AgentSessionID: "ses-a",
		Source: SourceBranch, SourceBranch: "feat/pay",
	}) {
		t.Fatal("RecordOwned refresh = false")
	}
	entries = store.Entries()
	if entries[0].Source != SourceTask || entries[0].TaskID != "pr-task-9" || entries[0].UpdatedAt != now.Format(time.RFC3339) {
		t.Fatalf("RecordOwned downgraded source or failed refresh: %+v", entries[0])
	}
	if entries[0].SourceBranch != "feat/pay" {
		t.Fatalf("RecordOwned did not fill source branch: %+v", entries[0])
	}

	// A stronger Task source upgrades an existing report record.
	reportOnly := Entry{
		Repo: RepoRef{Platform: "github", NativeKey: "example/monorepo"}, PRNumber: 10,
		WorkstreamID: "ws-a", AgentSessionID: "ses-a", Source: SourceReport,
	}
	if !store.Record(reportOnly) {
		t.Fatal("report-only Record = false")
	}
	taskUpgrade := reportOnly
	taskUpgrade.Source, taskUpgrade.TaskID = SourceTask, "pr-task-10"
	if !store.Record(taskUpgrade) {
		t.Fatal("task upgrade Record = false")
	}
	var upgraded Entry
	for _, e := range store.Entries() {
		if e.PRNumber == 10 {
			upgraded = e
		}
	}
	if upgraded.Source != SourceTask || upgraded.TaskID != "pr-task-10" {
		t.Fatalf("task did not upgrade report: %+v", upgraded)
	}
}

func TestRenameReplacesExistingFile(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rename(from, to); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(to)
	if err != nil || string(b) != "new" {
		t.Fatalf("renamed file = %q err=%v", b, err)
	}
}
