package gentoo

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/internal/client"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestGentooPreview(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{ProjectName: "header", Dist: t.TempDir(), Gentoos: []config.GentooOverlay{{
		GentooOverlay:     policyconfig.GentooOverlay{License: "MIT", Category: "app-text", InstallPolicy: policyconfig.InstallPolicy{Dodoc: []policyconfig.InstallItem{{Src: "README.md"}}}},
		GentooPublication: config.GentooPublication{SkipUpload: "true"},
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
