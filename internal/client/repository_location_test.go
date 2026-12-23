package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestRepositoryLocations(t *testing.T) {
	for _, kind := range []context.TokenType{context.TokenTypeGitHub, context.TokenTypeGitLab, context.TokenTypeGitea} {
		t.Run(string(kind), func(t *testing.T) {
			const clone = "https://forge.example.invalid/example/overlay.git"
			h := func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/version") {
					fmt.Fprint(w, `{"version":"17.1.2"}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/user") {
					fmt.Fprint(w, `{"login":"fixture-user"}`)
					return
				}
				fmt.Fprintf(w, `{"default_branch":"main","clone_url":%q,"http_url_to_repo":%q}`, clone, clone)
			}
			var cli Client
			var err error
			ctx := context.Wrap(t.Context(), config.Project{})
			ctx.TokenType = kind
			switch kind {
			case context.TokenTypeGitHub:
				cli, _ = githubTestClient(t, h)
			case context.TokenTypeGitLab:
				srv := httptest.NewServer(http.HandlerFunc(h))
				defer srv.Close()
				ctx.Config.GitLabURLs.API = srv.URL
				cli, err = newGitLab(ctx, "test-token")
				ctx.Config.GitLabURLs.API = "https://forge.example.invalid/api/v4"
			case context.TokenTypeGitea:
				srv := httptest.NewServer(http.HandlerFunc(h))
				defer srv.Close()
				ctx.Config.GiteaURLs.API = srv.URL
				cli, err = newGitea(ctx, "test-token")
				ctx.Config.GiteaURLs.API = "https://forge.example.invalid/api/v1"
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind == context.TokenTypeGitHub {
				ctx.Config.GitHubURLs.API = "https://forge.example.invalid/api/v3"
			}
			got, err := repositoryLocation(ctx, cli, Repo{Owner: "example", Name: "overlay", Branch: "review"})
			if err != nil || got.URL != clone || got.Branch != "review" || got.DefaultBranch != "main" {
				t.Fatalf("incorrect remote: %+v / %v", got, err)
			}
			origin, err := repositoryOrigin(ctx)
			if err != nil || origin != "https://forge.example.invalid" {
				t.Fatalf("unexpected provider origin: %s / %v", origin, err)
			}
			if err := checkRepositoryOrigin(origin, got); err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"https://other.example.invalid/example/a.git", "http://forge.example.invalid/example/a.git", "https://user:fake@forge.example.invalid/example/a.git", "https://forge.example.invalid/example/a.git?token=fake"} {
				if err := checkRepositoryOrigin(origin, checkoutRemote{URL: bad}); err == nil {
					t.Fatal("unexpected origin accepted")
				}
			}
			user, err := repositoryGitUsername(ctx, cli, "test-token")
			if err != nil || user == "" {
				t.Fatalf("missing Git username: %v", err)
			}
			for _, env := range repositoryAuthEnv(origin, user, "test-token") {
				if strings.Contains(env, "test-token") {
					t.Fatal("token in plain text auth environment")
				}
			}
		})
	}
}
