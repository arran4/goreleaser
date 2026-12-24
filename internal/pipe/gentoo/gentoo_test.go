package gentoo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/internal/client"
	"github.com/goreleaser/goreleaser/v2/internal/git"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestGentooPreview(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{ProjectName: "header", Dist: t.TempDir(), Gentoos: []config.GentooOverlay{{
		License: "MIT", Category: "app-text", Dodoc: []policyconfig.InstallItem{{Src: "README.md"}}, SkipUpload: "true",
	}}})
	ctx.Version = "1.2.3"
	ctx.Git.CurrentTag = "v1.2.3"
	ctx.Artifacts.Add(testArchive(t, true, 62))
	p := Pipe{}
	if err := p.Default(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.run(ctx, client.NewMock(), fstest.MapFS{}); err != nil {
		t.Fatal(err)
	}
	results := ctx.Artifacts.Filter(artifact.ByType(artifact.GentooEbuild)).List()
	if len(results) != 1 || results[0].Name != "header-bin-1.2.3.ebuild" {
		t.Fatalf("invalid local preview: %v", results)
	}
	content, err := os.ReadFile(results[0].Path)
	if err != nil || !strings.Contains(string(content), "dodoc") || !strings.Contains(string(content), "https://dummyhost/download/v1.2.3/") {
		t.Fatalf("invalid recipe: %s / %v", content, err)
	}
	for _, typ := range artifact.ReleaseUploadableTypes() {
		if typ == artifact.GentooEbuild || typ == artifact.GentooFile {
			t.Fatal("local preview unexpectedly included as a release asset")
		}
	}
}

func TestGentooPublishLocal(t *testing.T) {
	root := t.TempDir()
	// Reproduce a Windows-style user Git configuration on every OS.
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	if err := os.WriteFile(filepath.Join(root, ".gitconfig"), []byte("[core]\n\tautocrlf = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(root, "seed")
	remote := filepath.Join(root, "overlay.git")
	key := filepath.Join(root, "fixture-key-path")
	// Explicit Git mode uses the existing key-path configuration; this dummy
	// path is never used for authentication, since Git sees a local repository.
	if err := os.WriteFile(key, []byte("local fixture only"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Wrap(t.Context(), config.Project{
		ProjectName: "header", Dist: filepath.Join(root, "dist"),
		GitHubURLs: config.GitHubURLs{Download: "https://example.invalid"},
		Release:    config.Release{GitHub: config.Repo{Owner: "example", Name: "header"}},
		Gentoos: []config.GentooOverlay{{
			License: "MIT", Category: "app-text", Dodoc: []policyconfig.InstallItem{{Src: "README.md"}},
			Repository: config.RepoRef{Git: config.GitRepoRef{URL: remote, PrivateKey: key}},
		}},
	})
	ctx.TokenType = context.TokenTypeGitHub
	ctx.Token = "test-token"
	ctx.Version = "1.2.3"
	ctx.Git.CurrentTag = "v1.2.3"
	ctx.Artifacts.Add(testArchive(t, true, 62))
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git.Run(ctx, append([]string{"-C", dir}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	run(root, "init", "--initial-branch=main", seed)
	run(seed, "config", "user.name", "Fixture")
	run(seed, "config", "user.email", "fixture@example.invalid")
	if err := os.MkdirAll(filepath.Join(seed, "metadata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "metadata/layout.conf"), []byte("thin-manifests = true\nmanifest-hashes = BLAKE2B SHA512\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", "--all")
	run(seed, "commit", "-m", "initial")
	run(root, "clone", "--bare", seed, remote)
	p := Pipe{}
	if err := p.Default(ctx); err != nil {
		t.Fatal(err)
	}
	// Provider URL templating constructs a URL only; publishing uses the
	// explicit local Git target and cannot contact a hosted provider.
	if err := p.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if ebuild := run(remote, "show", "main:app-text/header-bin/header-bin-1.2.3.ebuild"); !strings.Contains(ebuild, "dodoc") || !strings.Contains(ebuild, "https://example.invalid/example/header/releases/download/v1.2.3/") {
		t.Fatal("published recipe did not use real pipeline")
	}
	if manifest := run(remote, "show", "main:app-text/header-bin/Manifest"); !strings.Contains(manifest, "header_1.2.3_linux_amd64.tar.gz") {
		t.Fatal("published Manifest missing real archive")
	}
	head := run(remote, "rev-parse", "main")
	if err := p.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if got := run(remote, "rev-parse", "main"); got != head {
		t.Fatalf("repeat publication created an unnecessary commit:\n%s", run(remote, "diff", head, got))
	}
}
