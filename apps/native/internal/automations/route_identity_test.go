package automations

import (
	"errors"
	"strings"
	"testing"
)

func TestRouteRepoIdentityRequiresHostBoundary(t *testing.T) {
	base := func() Automation {
		a := validRouteAutomation()
		a.Route.Repo = RepoRef{URLSlug: "github.com/example/monorepo"}
		return a
	}
	t.Run("valid URL normalizes", func(t *testing.T) {
		a := base()
		a.Route.Repo = RepoRef{URLSlug: "https://github.com/Example/Monorepo.git"}
		cleaned := Clean(a)
		if cleaned.Route.Repo.URLSlug != "github.com/example/monorepo" || cleaned.Route.Repo.Host != "github.com" {
			t.Fatalf("normalized repo = %+v", cleaned.Route.Repo)
		}
		if err := Validate(cleaned); err != nil {
			t.Fatalf("valid URL rejected: %v", err)
		}
	})
	t.Run("valid native key with host", func(t *testing.T) {
		a := base()
		a.Route.Repo = RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "github.com"}
		if err := Validate(Clean(a)); err != nil {
			t.Fatalf("native key with host rejected: %v", err)
		}
	})
	t.Run("valid native key URL", func(t *testing.T) {
		a := base()
		a.Route.Repo = RepoRef{Platform: "github", NativeKey: "https://github.com/Example/Monorepo.git"}
		cleaned := Clean(a)
		if cleaned.Route.Repo.URLSlug != "github.com/example/monorepo" || cleaned.Route.Repo.Host != "github.com" || cleaned.Route.Repo.NativeKey != "" {
			t.Fatalf("native URL normalized = %+v", cleaned.Route.Repo)
		}
		if err := Validate(cleaned); err != nil {
			t.Fatalf("native URL rejected: %v", err)
		}
	})
	cases := []struct {
		name string
		repo RepoRef
		want string
	}{
		{"bare owner/repo", RepoRef{URLSlug: "owner/repo"}, "valid host/path"},
		{"URL without path", RepoRef{URLSlug: "https://github.com"}, "valid host/path"},
		{"host only", RepoRef{URLSlug: "github.com"}, "valid host/path"},
		{"empty path segment", RepoRef{URLSlug: "github.com//repo"}, "valid host/path"},
		{"host mismatch URLSlug", RepoRef{URLSlug: "github.com/example/monorepo", Host: "github.enterprise.com"}, "does not match"},
		{"native key without host", RepoRef{Platform: "github", NativeKey: "example/monorepo"}, "needs a host"},
		{"native key bad host", RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "owner"}, "host is not valid"},
		{"native key and URL differ", RepoRef{Platform: "github", NativeKey: "example/other", URLSlug: "github.com/example/monorepo", Host: "github.com"}, "does not match its URL"},
		{"native key scheme", RepoRef{Platform: "github", NativeKey: "https://github.com"}, "native key is not valid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := base()
			a.Route.Repo = tc.repo
			err := Validate(Clean(a))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate(%+v) = %v, want %q", tc.repo, err, tc.want)
			}
		})
	}
}

func TestRouteUniquenessNormalizesNativeKeyAndURLSlugWithHost(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	a := validRouteAutomation()
	a.Name = "Native key router"
	a.Route.Repo = RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "github.com"}
	savedA, err := store.Save(a)
	if err != nil {
		t.Fatalf("save native key router: %v", err)
	}
	b := validRouteAutomation()
	b.Name = "URL slug router"
	b.Route.Repo = RepoRef{Platform: "github", URLSlug: "github.com/example/monorepo", Host: "github.com"}
	var invalidErr *InvalidError
	if _, err := store.Save(b); !errors.As(err, &invalidErr) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("URL slug duplicate = %v", err)
	}
	// The same path on another host is a distinct repository and is allowed.
	c := validRouteAutomation()
	c.Name = "Enterprise router"
	c.Route.Repo = RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "github.enterprise.com"}
	if _, err := store.Save(c); err != nil {
		t.Fatalf("enterprise router: %v", err)
	}
	if !RepoRefsMatch(savedA.Route.Repo, RepoRef{Platform: "github", URLSlug: "github.com/example/monorepo", Host: "github.com"}) {
		t.Fatal("native key with host did not match URL slug with same host")
	}
	if RepoRefsMatch(savedA.Route.Repo, RepoRef{Platform: "github", NativeKey: "example/monorepo", Host: "github.enterprise.com"}) {
		t.Fatal("repositories on different hosts matched")
	}
}
