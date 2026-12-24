package gentoo

import (
	"fmt"
	"slices"
	"strings"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/arran4/gentoo-overlay-publisher/version"
	"github.com/goreleaser/goreleaser/v2/internal/client"
	"github.com/goreleaser/goreleaser/v2/internal/tmpl"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

type target struct {
	policy      policyconfig.Resolved
	publication config.GentooPublication
}

// resolveTargets expands GoReleaser's package and repository templates at its
// own boundary, before handing the credential-free policy to the shared library.
func resolveTargets(ctx *context.Context) ([]target, error) {
	var result []target
	ids := map[string]bool{}
	destinations := map[string]bool{}
	for _, cfg := range ctx.Config.Gentoos {
		p := cfg.GentooOverlay
		pv, err := version.FromRelease(ctx.Version, p.VersionRepresentation)
		if err != nil {
			return nil, err
		}
		t := tmpl.New(ctx).WithExtraFields(tmpl.Fields{
			"GentooVersion": pv.String(), "Version": pv.String(), "Name": p.Name, "Category": p.Category,
		})
		if err := t.ApplyAll(&p.Name, &p.Category, &p.OverlayPath, &p.Homepage, &p.Description,
			&p.BugsTo, &p.License, &p.LongDescription, &p.Upstream.BugsTo, &p.Upstream.Doc); err != nil {
			return nil, err
		}
		p.Upstream.RemoteIDs = slices.Clone(p.Upstream.RemoteIDs)
		for i := range p.Upstream.RemoteIDs {
			if err := t.ApplyAll(&p.Upstream.RemoteIDs[i].ID, &p.Upstream.RemoteIDs[i].Type); err != nil {
				return nil, err
			}
		}
		pub := cfg.GentooPublication
		pub.Repository, err = client.TemplateRef(t.Apply, pub.Repository)
		if err != nil {
			return nil, err
		}
		repo := pub.Repository
		p.Repository = policyconfig.Repository{
			Owner: repo.Owner, Name: repo.Name, Branch: repo.Branch,
			Git: policyconfig.GitRepository{URL: repo.Git.URL},
			PullRequest: policyconfig.PullRequest{
				Enabled: &repo.PullRequest.Enabled,
				Base:    policyconfig.PullRequestBase{Owner: repo.PullRequest.Base.Owner, Name: repo.PullRequest.Base.Name, Branch: repo.PullRequest.Base.Branch},
				Draft:   &repo.PullRequest.Draft,
			},
		}
		layer, err := policyconfig.FromTyped("GoReleaser", p)
		if err != nil {
			return nil, err
		}
		resolved, err := policyconfig.Resolve(policyconfig.Context{ProjectName: ctx.Config.ProjectName, Tag: ctx.Git.CurrentTag, Version: ctx.Version, GentooVersion: pv.String()}, layer)
		if err != nil {
			return nil, err
		}
		packagePolicy := resolved[0]
		if ids[packagePolicy.ID] {
			return nil, fmt.Errorf("duplicate Gentoo configuration ID %q", packagePolicy.ID)
		}
		ids[packagePolicy.ID] = true
		key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", strings.ToLower(repo.Owner), strings.ToLower(repo.Name), repo.Branch, repo.Git.URL, packagePolicy.PackageDir())
		if destinations[key] {
			return nil, fmt.Errorf("multiple Gentoo configurations select %s in the same repository", packagePolicy.PackageDir())
		}
		destinations[key] = true
		result = append(result, target{policy: packagePolicy, publication: pub})
	}
	return result, nil
}
