package gentoo

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arran4/gentoo-overlay-publisher/overlay"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/internal/client"
	"github.com/goreleaser/goreleaser/v2/internal/commitauthor"
	"github.com/goreleaser/goreleaser/v2/internal/pipe"
	"github.com/goreleaser/goreleaser/v2/internal/skips"
	"github.com/goreleaser/goreleaser/v2/internal/summary"
	"github.com/goreleaser/goreleaser/v2/internal/tmpl"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

type Pipe struct{}

func (Pipe) String() string        { return "Gentoo overlay packages" }
func (Pipe) ContinueOnError() bool { return true }
func (Pipe) Skip(ctx *context.Context) bool {
	return skips.Any(ctx, skips.Gentoo) || len(ctx.Config.Gentoos) == 0
}

func (Pipe) Default(ctx *context.Context) error {
	for i := range ctx.Config.Gentoos {
		cfg := &ctx.Config.Gentoos[i]
		cfg.CommitAuthor = commitauthor.Default(cfg.CommitAuthor)
		if cfg.CommitMessageTemplate == "" {
			cfg.CommitMessageTemplate = "{{ .ProjectName }}: {{ .PreviousTag }} -> {{ .Tag }}"
		}
	}
	return nil
}

func (p Pipe) Run(ctx *context.Context) error {
	cli, err := client.NewReleaseClient(ctx)
	if err != nil {
		return err
	}
	return p.run(ctx, cli, os.DirFS("."))
}

func (p Pipe) run(ctx *context.Context, cli client.ReleaseURLTemplater, source fs.FS) error {
	targets, err := resolveTargets(ctx)
	if err != nil {
		return err
	}
	uri, err := cli.ReleaseURLTemplate(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		skip, err := publicationSkipped(ctx, t)
		if err != nil {
			return err
		}
		if !skip && !skips.Any(ctx, skips.Publish) && !ctx.Snapshot && t.publication.CommitAuthor.UseGitHubAppToken &&
			(ctx.TokenType != context.TokenTypeGitHub || t.publication.Repository.Git.URL != "") {
			return errors.New("gentoo GitHub App commit identity requires the GitHub API provider")
		}
		c, err := candidate(ctx, t.policy, uri, source)
		if err != nil {
			return err
		}
		if err := writePreview(ctx, t, c); err != nil {
			return err
		}
	}
	return nil
}

func writePreview(ctx *context.Context, t target, c overlay.Candidate) error {
	// IDs need not be filesystem paths and destinations can repeat across
	// repositories. Keep per-target local previews in distinct directories.
	sum := sha256.Sum256([]byte(t.policy.ID))
	dir := filepath.Join(ctx.Config.Dist, "gentoo", hex.EncodeToString(sum[:8]))
	pkg := t.policy.PackageDir()
	filename := path.Join(pkg, t.policy.PackageName()+"-"+c.Version+".ebuild")
	write := func(name string, data []byte, typ artifact.Type) error {
		local := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(local, data, 0o644); err != nil {
			return err
		}
		ctx.Artifacts.Add(&artifact.Artifact{Name: path.Base(name), Path: local, Type: typ, Extra: artifact.Extras{artifact.ExtraID: t.policy.ID}})
		return nil
	}
	if err := write(filename, c.Ebuild, artifact.GentooEbuild); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Auxiliary)) {
		if err := write(path.Join(pkg, "files", name), c.Auxiliary[name], artifact.GentooFile); err != nil {
			return err
		}
	}
	return nil
}

func (p Pipe) Publish(ctx *context.Context) error {
	if p.Skip(ctx) {
		return pipe.Skip("Gentoo packages are disabled")
	}
	cli, err := client.New(ctx)
	if err != nil {
		return err
	}
	targets, err := resolveTargets(ctx)
	if err != nil {
		return err
	}
	uri, err := cli.ReleaseURLTemplate(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		pub := t.publication
		skip, err := publicationSkipped(ctx, t)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		c, err := candidate(ctx, t.policy, uri, os.DirFS("."))
		if err != nil {
			return err
		}
		author, err := commitauthor.Get(ctx, pub.CommitAuthor)
		if err != nil {
			return err
		}
		message, err := tmpl.New(ctx).Apply(pub.CommitMessageTemplate)
		if err != nil {
			return err
		}
		changed, review, err := client.EditPackageRepository(ctx, cli, pub.Repository, author, message, func(dir, revision string) ([]string, error) {
			plan, err := applyCandidate(ctx, dir, revision, t.policy, c)
			if err != nil {
				return nil, err
			}
			paths := make([]string, 0, len(plan.Edits))
			for _, e := range plan.Edits {
				paths = append(paths, e.Path)
			}
			return paths, nil
		})
		if err != nil {
			return err
		}
		if review != "" {
			summary.Appendf("Opened Gentoo review for %s: %s", t.policy.PackageDir(), review)
		} else if changed {
			summary.Appendf("Updated Gentoo package %s", t.policy.PackageDir())
		}
	}
	return nil
}

func publicationSkipped(ctx *context.Context, t target) (bool, error) {
	skip, err := tmpl.New(ctx).Apply(t.publication.SkipUpload)
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(skip) {
	case "true":
		return true, nil
	case "auto":
		return ctx.Semver.Prerelease != "", nil
	case "", "false":
		return false, nil
	default:
		return false, errors.New("gentoo skip_upload must be true, false or auto")
	}
}
