package client

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/goreleaser/goreleaser/v2/internal/git"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

// RepositoryEditor operates on a clean checkout at its checked revision and
// returns the exact paths changed by the package planner.
type RepositoryEditor func(directory, revision string) ([]string, error)

type repositoryCommitter func(directory, revision, targetRevision string, paths []string, checkRefs func() error) error

type checkoutRemote struct {
	URL           string
	Branch        string
	DefaultBranch string
}

// editRepository makes one exact-ref, fast-forward-only commit from a checked revision. Both the
// base and target are resolved before editing; an existing divergent review
// branch is never overwritten. Authentication environment is supplied by the
// existing provider client, not by the package planner.
func editRepository(ctx *context.Context, base, target checkoutRemote, author config.CommitAuthor, message string, env []string, edit RepositoryEditor, committer repositoryCommitter) (changed bool, present bool, err error) {
	for _, remote := range []checkoutRemote{base, target} {
		if remote.URL == "" || strings.HasPrefix(remote.URL, "-") {
			return false, false, errors.New("missing overlay repository location")
		}
		if remote.Branch != "" {
			if _, err := git.Run(ctx, "check-ref-format", "refs/heads/"+remote.Branch); err != nil {
				return false, false, errors.New("invalid overlay branch")
			}
		}
	}
	// Keep ordinary system, proxy, trust-store and signing context for Git.
	// Do not give the subprocess unrelated release-provider credentials.
	if len(env) > 0 {
		var inherited []string
		for _, name := range []string{"PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "WINDIR", "COMSPEC", "TMP", "TEMP", "TMPDIR", "LANG", "LC_ALL", "GNUPGHOME", "GPG_TTY", "SSH_AUTH_SOCK", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO"} {
			if value, ok := os.LookupEnv(name); ok {
				inherited = append(inherited, name+"="+value)
			}
		}
		env = append(inherited, env...)
	}
	dir, err := os.MkdirTemp("", "goreleaser-package-edit-")
	if err != nil {
		return false, false, err
	}
	defer os.RemoveAll(dir)
	// Never use another package publisher's cached working tree.
	run := func(args ...string) (string, error) {
		return git.Clean(git.RunWithEnv(ctx, env, append([]string{"-C", dir}, args...)...))
	}
	// Package planning compares exact file bytes. Do not apply a host
	// default such as Windows core.autocrlf to the disposable checkout.
	if _, err = run("clone", "--quiet", "--no-tags", "--config", "core.autocrlf=false", "--config", "core.eol=lf", base.URL, "."); err != nil {
		return false, false, fmt.Errorf("clone overlay base: %w", err)
	}
	if base.Branch == "" {
		branch, err := run("symbolic-ref", "--short", "refs/remotes/origin/HEAD")
		if err != nil || !strings.HasPrefix(branch, "origin/") {
			return false, false, errors.New("could not resolve overlay default branch")
		}
		base.Branch = strings.TrimPrefix(branch, "origin/")
	}
	if target.Branch == "" {
		target.Branch = base.Branch
	}
	baseRef := "refs/heads/" + base.Branch
	targetRef := "refs/heads/" + target.Branch
	remoteHead := func(remote checkoutRemote, ref string) (string, error) {
		out, err := run("ls-remote", "--heads", remote.URL, ref)
		if err != nil {
			return "", err
		}
		if out == "" {
			return "", nil
		}
		fields := strings.Fields(out)
		if len(fields) != 2 || fields[1] != ref {
			return "", errors.New("unexpected overlay remote reference")
		}
		return fields[0], nil
	}
	baseRevision, err := run("rev-parse", "refs/remotes/origin/"+base.Branch)
	if err != nil && base.URL == target.URL && base.Branch == target.Branch {
		// A direct publication to a new named branch starts at the remote's
		// default branch, just like GoReleaser's existing Git publisher.
		if found, err := remoteHead(base, baseRef); err != nil || found != "" {
			return false, false, errors.New("could not resolve requested overlay branch")
		}
		var defaultBranch string
		defaultBranch, err = run("symbolic-ref", "--short", "refs/remotes/origin/HEAD")
		if err != nil || !strings.HasPrefix(defaultBranch, "origin/") {
			return false, false, errors.New("could not resolve overlay default branch")
		}
		base.Branch = strings.TrimPrefix(defaultBranch, "origin/")
		baseRef = "refs/heads/" + base.Branch
		baseRevision, err = run("rev-parse", "refs/remotes/origin/"+base.Branch)
	}
	if err != nil {
		return false, false, fmt.Errorf("resolve overlay base: %w", err)
	}
	targetRevision, err := remoteHead(target, targetRef)
	if err != nil {
		return false, false, fmt.Errorf("resolve overlay target: %w", err)
	}
	revision := baseRevision
	if targetRevision == "" && target.URL != base.URL {
		if target.DefaultBranch == "" {
			return false, false, errors.New("could not establish target repository history")
		}
		if _, err = run("fetch", "--quiet", "--no-tags", target.URL, "refs/heads/"+target.DefaultBranch); err != nil {
			return false, false, fmt.Errorf("read target repository history: %w", err)
		}
		if _, err = run("merge-base", baseRevision, "FETCH_HEAD"); err != nil {
			return false, false, errors.New("overlay review target does not share history with its base")
		}
	}
	if targetRevision != "" {
		if _, err = run("fetch", "--quiet", "--no-tags", target.URL, targetRef); err != nil {
			return false, false, fmt.Errorf("fetch overlay target: %w", err)
		}
		fetched, err := run("rev-parse", "FETCH_HEAD")
		if err != nil || fetched != targetRevision {
			return false, false, errors.New("overlay target changed while fetching")
		}
		if _, err = run("merge-base", "--is-ancestor", baseRevision, targetRevision); err != nil {
			return false, false, errors.New("overlay target diverged from the current base; refresh it before publishing")
		}
		revision = targetRevision
	}
	if _, err = run("checkout", "--quiet", "--detach", revision); err != nil {
		return false, false, fmt.Errorf("checkout overlay revision: %w", err)
	}
	paths, err := edit(dir, revision)
	if err != nil {
		return false, false, err
	}
	if len(paths) == 0 {
		return false, targetRevision != "", nil
	}
	for _, p := range paths {
		if p == "" || strings.HasPrefix(p, "-") || strings.HasPrefix(p, "/") {
			return false, false, errors.New("invalid package edit path")
		}
	}
	if _, err = run(append([]string{"--literal-pathspecs", "add", "-A", "--"}, paths...)...); err != nil {
		return false, false, fmt.Errorf("stage package changes: %w", err)
	}
	// Check that precisely the planner's declared paths are staged.
	out, err := git.RunWithEnv(ctx, env, "-C", dir, "diff", "--cached", "--name-only", "--no-renames", "-z")
	if err != nil {
		return false, false, err
	}
	got := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	paths = slices.Clone(paths)
	slices.Sort(paths)
	slices.Sort(got)
	if !slices.Equal(paths, got) {
		return false, false, errors.New("staged paths differ from the verified package edits")
	}
	checkRefs := func() error {
		currentBase, err := remoteHead(base, baseRef)
		if err != nil || currentBase != baseRevision {
			return errors.New("overlay base changed; rerun publication")
		}
		currentTarget, err := remoteHead(target, targetRef)
		if err != nil || currentTarget != targetRevision {
			return errors.New("overlay target changed; rerun publication")
		}
		return nil
	}
	if committer != nil {
		if err := committer(dir, revision, targetRevision, paths, checkRefs); err != nil {
			return false, false, err
		}
		return true, true, nil
	}
	if err := runGitCmdWith(ctx, dir, env, commitConfigFlags(author), "commit", "-m", message); err != nil {
		return false, false, err
	}
	if err := checkRefs(); err != nil {
		return false, false, err
	}
	// Match the shared publisher's exact-ref CAS: for an existing branch,
	// require a direct child of the verified head, so the lease can never
	// authorize rewritten history. An empty lease permits creation only.
	if targetRevision != "" {
		parent, err := run("rev-parse", "HEAD^")
		if err != nil || parent != targetRevision {
			return false, false, errors.New("publication commit does not extend the verified target head")
		}
	}
	if _, err = run("push", "--force-with-lease="+targetRef+":"+targetRevision, target.URL, "HEAD:"+targetRef); err != nil {
		return false, false, fmt.Errorf("push checked overlay commit: %w", err)
	}
	return true, true, nil
}
