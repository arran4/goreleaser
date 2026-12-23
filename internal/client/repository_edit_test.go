package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goreleaser/goreleaser/v2/internal/git"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestEditRepositoryLocal(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{})
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git.Run(ctx, append([]string{"-C", dir}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	run(root, "init", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	run(root, "clone", remote, seed)
	run(seed, "config", "user.name", "Fixture")
	run(seed, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(seed, "old"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", "--all")
	run(seed, "commit", "-m", "seed")
	run(seed, "push", "origin", "main")
	base := checkoutRemote{URL: remote, Branch: "main"}
	target := checkoutRemote{URL: remote, Branch: "release-1"}
	author := config.CommitAuthor{Name: "Fixture", Email: "fixture@example.invalid"}
	create := func(dir, revision string) ([]string, error) {
		if err := os.Remove(filepath.Join(dir, "old")); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "new"), []byte("new"), 0644); err != nil {
			return nil, err
		}
		return []string{"new", "old"}, nil
	}
	changed, _, err := editRepository(ctx, base, target, author, "update", nil, create, nil)
	if err != nil || !changed {
		t.Fatalf("checked edit failed: %v", err)
	}
	if tree := run(remote, "ls-tree", "--name-only", "release-1"); tree != "new" {
		t.Fatalf("unexpected edited tree: %s", tree)
	}
	if tree := run(remote, "ls-tree", "--name-only", "main"); tree != "old" {
		t.Fatalf("base changed: %s", tree)
	}
	changed, _, err = editRepository(ctx, base, target, author, "same", nil, func(dir, revision string) ([]string, error) {
		if result, err := os.ReadFile(filepath.Join(dir, "new")); err != nil || string(result) != "new" {
			t.Fatal("wrong existing target checkout")
		}
		return nil, nil
	}, nil)
	if err != nil || changed {
		t.Fatalf("no-op unexpectedly changed destination: %v", err)
	}
	before := run(remote, "rev-parse", "release-1")
	_, _, err = editRepository(ctx, base, target, author, "stale", nil, func(dir, revision string) ([]string, error) {
		if err := os.WriteFile(filepath.Join(seed, "other"), []byte("upstream"), 0644); err != nil {
			return nil, err
		}
		run(seed, "add", "other")
		run(seed, "commit", "-m", "base moved")
		run(seed, "push", "origin", "main")
		if err := os.WriteFile(filepath.Join(dir, "new"), []byte("changed"), 0644); err != nil {
			return nil, err
		}
		return []string{"new"}, nil
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "base changed") {
		t.Fatalf("stale base not rejected: %v", err)
	}
	if after := run(remote, "rev-parse", "release-1"); after != before {
		t.Fatal("stale operation changed target")
	}
	_, _, err = editRepository(ctx, base, target, author, "divergent", nil, func(dir, revision string) ([]string, error) {
		t.Fatal("divergent branch must not be edited")
		return nil, nil
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("divergent branch not rejected: %v", err)
	}
}

func TestEditRepositoryTargetRaceAndFork(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{})
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git.Run(ctx, append([]string{"-C", dir}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	run(root, "init", "--initial-branch=main", seed)
	run(seed, "config", "user.name", "Fixture")
	run(seed, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(seed, "base"), []byte("initial"), 0644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", "base")
	run(seed, "commit", "-m", "initial")
	baseURL := filepath.Join(root, "base.git")
	forkURL := filepath.Join(root, "fork.git")
	run(root, "clone", "--bare", seed, baseURL)
	run(root, "clone", "--bare", seed, forkURL)
	base := checkoutRemote{URL: baseURL, Branch: "main", DefaultBranch: "main"}
	target := checkoutRemote{URL: forkURL, Branch: "review", DefaultBranch: "main"}
	author := config.CommitAuthor{Name: "Fixture", Email: "fixture@example.invalid"}
	changed, present, err := editRepository(ctx, base, target, author, "review", nil, func(dir, revision string) ([]string, error) {
		if err := os.WriteFile(filepath.Join(dir, "pkg"), []byte("package"), 0644); err != nil {
			return nil, err
		}
		return []string{"pkg"}, nil
	}, nil)
	if err != nil || !changed || !present {
		t.Fatalf("fork branch creation failed: %v", err)
	}
	if got := run(baseURL, "ls-tree", "--name-only", "main"); got != "base" {
		t.Fatalf("base changed: %s", got)
	}
	forkBase := run(forkURL, "rev-parse", "review^")
	if forkBase != run(baseURL, "rev-parse", "main") {
		t.Fatal("review did not use the exact base")
	}
	concurrent := filepath.Join(root, "concurrent")
	run(root, "clone", "--branch", "review", forkURL, concurrent)
	run(concurrent, "config", "user.name", "Fixture")
	run(concurrent, "config", "user.email", "fixture@example.invalid")
	_, _, err = editRepository(ctx, base, target, author, "stale", nil, func(dir, revision string) ([]string, error) {
		if err := os.WriteFile(filepath.Join(concurrent, "human"), []byte("concurrent"), 0644); err != nil {
			return nil, err
		}
		run(concurrent, "add", "human")
		run(concurrent, "commit", "-m", "human change")
		run(concurrent, "push", "origin", "review")
		if err := os.WriteFile(filepath.Join(dir, "pkg"), []byte("replacement"), 0644); err != nil {
			return nil, err
		}
		return []string{"pkg"}, nil
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "target changed") {
		t.Fatalf("target race not rejected: %v", err)
	}
	if got := run(forkURL, "show", "review:pkg"); got != "package" {
		t.Fatal("concurrent target changed unexpectedly")
	}
	if got := run(forkURL, "show", "review:human"); got != "concurrent" {
		t.Fatal("concurrent human change was lost")
	}
	// The direct Git publisher can also create a new named branch from the
	// remote's default branch when no existing target is configured.
	direct := checkoutRemote{URL: forkURL, Branch: "new-direct", DefaultBranch: "main"}
	changed, _, err = editRepository(ctx, direct, direct, author, "direct", nil, func(dir, revision string) ([]string, error) {
		if err := os.WriteFile(filepath.Join(dir, "direct"), []byte("direct"), 0644); err != nil {
			return nil, err
		}
		return []string{"direct"}, nil
	}, nil)
	if err != nil || !changed {
		t.Fatalf("named direct branch creation failed: %v", err)
	}
}
