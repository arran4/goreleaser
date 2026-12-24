// Package gentoo adapts GoReleaser artifacts to the shared Gentoo package planner.
package gentoo

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/caarlos0/log"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/arran4/gentoo-overlay-publisher/ebuild/auxiliary"
	"github.com/arran4/gentoo-overlay-publisher/ebuild/render"
	"github.com/arran4/gentoo-overlay-publisher/manifest"
	"github.com/arran4/gentoo-overlay-publisher/overlay"
	"github.com/arran4/gentoo-overlay-publisher/release"
	"github.com/arran4/gentoo-overlay-publisher/release/archive"
	"github.com/arran4/gentoo-overlay-publisher/version"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/internal/tmpl"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func localArchive(art *artifact.Artifact, uri string) (release.Archive, error) {
	info, err := os.Lstat(art.Path)
	if err != nil {
		return release.Archive{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > archive.MaxSize {
		return release.Archive{}, fmt.Errorf("invalid regular archive size for %s", art.Name)
	}
	f, err := os.Open(art.Path)
	if err != nil {
		return release.Archive{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return release.Archive{}, err
	}
	sum := sha256.Sum256(data)
	return archive.InspectBytes(data, archive.Options{
		ID: cmp.Or(art.ID(), "default"), Name: art.Name, URL: uri,
		Architecture: art.Goarch, Variant: cmp.Or(art.Goarm, art.Goamd64, art.Goarm64, art.Go386, art.Gomips, art.Goppc64, art.Goriscv64),
		Format: art.Format(), Wrapper: artifact.ExtraOr(*art, artifact.ExtraWrappedIn, ""),
		Size: info.Size(), Digest: fmt.Sprintf("sha256:%x", sum),
		BinaryPaths:   artifact.ExtraOr(*art, artifact.ExtraBinaries, []string{}),
		ExpectedFiles: artifact.ExtraOr(*art, artifact.ExtraFiles, []string{}),
	})
}

// candidate generates a package from local release artifacts. Publication is
// separate; these hashes describe local bytes rather than verified remote assets.
func candidate(ctx *context.Context, policy policyconfig.Resolved, uriTemplate string, source fs.FS) (overlay.Candidate, error) {
	pv, err := version.FromRelease(ctx.Version, policy.VersionRepresentation)
	if err != nil {
		return overlay.Candidate{}, err
	}
	verified := release.Release{Identity: release.Identity{Tag: ctx.Git.CurrentTag, Version: ctx.Version, Commit: ctx.Git.FullCommit}}
	for _, art := range ctx.Artifacts.Filter(artifact.And(artifact.ByGoos("linux"), artifact.ByType(artifact.UploadableArchive), artifact.OnlyReplacingUnibins)).List() {
		if len(policy.IDs) > 0 && !slices.Contains(policy.IDs, cmp.Or(art.ID(), "default")) {
			continue
		}
		uri, err := tmpl.New(ctx).WithArtifact(art).Apply(uriTemplate)
		if err != nil {
			return overlay.Candidate{}, err
		}
		checked, err := localArchive(art, uri)
		if err != nil {
			return overlay.Candidate{}, fmt.Errorf("archive %s: %w", art.Name, err)
		}
		verified.Archives = append(verified.Archives, checked)
	}
	aux, err := auxiliary.Read(source, policy.Files, auxiliary.Variables{ProjectName: ctx.Config.ProjectName, Name: policy.Name, Category: policy.Category, Tag: ctx.Git.CurrentTag, Version: ctx.Version})
	if err != nil {
		return overlay.Candidate{}, err
	}
	rendered, err := render.Generate(policy, verified, pv.String(), aux)
	if err != nil {
		return overlay.Candidate{}, err
	}
	for _, warning := range rendered.Warnings {
		log.WithField("package", policy.PackageDir()).Warn(warning)
	}
	result := overlay.Candidate{Version: pv.String(), Ebuild: []byte(rendered.Ebuild), Auxiliary: rendered.Auxiliary, MetaCache: []byte(rendered.MetaCache)}
	for _, name := range slices.Sorted(maps.Keys(rendered.Distfiles)) {
		a := rendered.Distfiles[name]
		result.Distfiles = append(result.Distfiles, manifest.ManifestRecord{Type: "DIST", Name: name, Size: a.Size, Hashes: a.Hashes})
	}
	return result, nil
}
