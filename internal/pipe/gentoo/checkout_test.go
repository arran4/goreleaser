package gentoo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/goreleaser/goreleaser/v2/internal/git"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestApplyCandidateExactGitCheckout(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{ProjectName: "header"})
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		result, err := git.Run(ctx, append([]string{"-C", dir}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(result)
	}
	run("init", "--quiet")
	run("config", "user.name", "Fixture")
	run("config", "user.email", "fixture@example.invalid")
	if err := os.MkdirAll(filepath.Join(dir, "metadata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata/layout.conf"), []byte("thin-manifests = true\nmanifest-hashes = BLAKE2B SHA512\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("untouched\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "--all")
	run("commit", "-m", "initial")
	base := run("rev-parse", "HEAD")
	layer, err := policyconfig.ParseGoReleaserStanza("producer", []byte("gentoo_overlays:\n- name: header\n  category: app-text\n  license: MIT\n  dodoc: [README.md]\n  keep_versions: 1\n  version_retention_strategy: keep_latest\n"))
	if err != nil {
		t.Fatal(err)
	}
	policies, err := policyconfig.Resolve(policyconfig.Context{ProjectName: "header", Tag: "v1.2.3", Version: "1.2.3", GentooVersion: "1.2.3"}, layer)
	if err != nil {
		t.Fatal(err)
	}
	ctx.Version = "1.2.3"
	ctx.Git.CurrentTag = "v1.2.3"
	ctx.Artifacts.Add(testArchive(t, true, 62))
	cand, err := candidate(ctx, policies[0], "https://github.com/example/header/releases/download/{{ .Tag }}/{{ .ArtifactName }}", fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyCandidate(ctx, dir, strings.Repeat("0", 40), policies[0], cand); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := applyCandidate(ctx, dir, base, policies[0], cand); err == nil {
		t.Fatal("dirty checkout accepted")
	}
	run("checkout", "--", "unrelated.txt")
	plan, err := applyCandidate(ctx, dir, base, policies[0], cand)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Edits) < 2 {
		t.Fatal("missing package edits")
	}
	run("add", "--all")
	run("commit", "-m", "first package")
	current := run("rev-parse", "HEAD")
	if _, err := applyCandidate(ctx, dir, base, policies[0], cand); err == nil {
		t.Fatal("stale revision accepted after commit")
	}
	repeat, err := applyCandidate(ctx, dir, current, policies[0], cand)
	if err != nil || len(repeat.Edits) != 0 {
		t.Fatalf("repeat should have no edits: %v", err)
	}
	if status := run("status", "--porcelain"); status != "" {
		t.Fatalf("idempotent apply left changes: %s", status)
	}
	if want := run("show", "HEAD:unrelated.txt"); want != "untouched" {
		t.Fatalf("unrelated file changed")
	}
	ctx2 := context.Wrap(t.Context(), config.Project{ProjectName: "header"})
	ctx2.Version = "1.2.4"
	ctx2.Git.CurrentTag = "v1.2.4"
	a := testArchive(t, true, 62)
	a.Name = strings.ReplaceAll(a.Name, "1.2.3", "1.2.4")
	ctx2.Artifacts.Add(a)
	next, err := candidate(ctx2, policies[0], "https://github.com/example/header/releases/download/{{ .Tag }}/{{ .ArtifactName }}", fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := applyCandidate(ctx2, dir, current, policies[0], next)
	if err != nil {
		t.Fatal(err)
	}
	deleted := false
	for _, edit := range updated.Edits {
		if edit.Path == "app-text/header-bin/header-bin-1.2.3.ebuild" && edit.Delete {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("retention did not plan retirement of the superseded ebuild")
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "app-text/header-bin/Manifest"))
	if err != nil || strings.Contains(string(manifest), "1.2.3") || !strings.Contains(string(manifest), "1.2.4") {
		t.Fatalf("unexpected retained Manifest: %s / %v", manifest, err)
	}
}
