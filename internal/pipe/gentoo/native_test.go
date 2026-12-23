package gentoo

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/arran4/gentoo-overlay-publisher/localoverlay"
	"github.com/arran4/gentoo-overlay-publisher/overlay"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

// TestNativeGentooFixture renders and reconciles a real GoReleaser archive
// through the same adapter that publishes packages, for the pinned stage3 job.
func TestNativeGentooFixture(t *testing.T) {
	root := os.Getenv("GORELEASER_GENTOO_NATIVE_ROOT")
	if root == "" {
		t.Skip("native Gentoo job supplies its fixture output directory")
	}
	ctx := context.Wrap(t.Context(), config.Project{ProjectName: "publisher-smoke"})
	ctx.Version = "1.0.0"
	ctx.Git.CurrentTag = "v1.0.0"
	name := "publisher-smoke_1.0.0_linux_amd64.tar.gz"
	ctx.Artifacts.Add(&artifact.Artifact{Name: name, Path: filepath.Join(root, "distfiles", name), Goos: "linux", Goarch: "amd64", Type: artifact.UploadableArchive, Extra: artifact.Extras{
		artifact.ExtraID: "default", artifact.ExtraFormat: "tar.gz", artifact.ExtraBinaries: []string{"publisher-smoke"}, artifact.ExtraFiles: []string{"README", "publisher-smoke.1"},
	}})
	layer, err := policyconfig.ParseGoReleaserStanza("fixture", []byte(`gentoo_overlays:
- name: publisher-smoke
  license: MIT
  homepage: https://example.invalid
  dodoc: [README]
  doman: [{src: publisher-smoke.1, use: [man]}]
  useflags: [{flag: man, description: Install the manual page}]
  meta_cache: true
`))
	if err != nil {
		t.Fatal(err)
	}
	targets, err := policyconfig.Resolve(policyconfig.Context{ProjectName: "publisher-smoke", Version: "1.0.0", GentooVersion: "1.0.0", Tag: "v1.0.0"}, layer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := candidate(ctx, targets[0], "https://example.invalid/releases/{{ .Tag }}/{{ .ArtifactName }}", fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	checkout := localoverlay.Checkout{Directory: filepath.Join(root, "overlay"), Base: "fixture"}
	snapshot, err := checkout.Read(targets[0])
	if err != nil {
		t.Fatal(err)
	}
	plan, err := overlay.Plan(targets[0], snapshot, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkout.Apply(ctx, targets[0], plan); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(checkout.Directory, "app-misc/publisher-smoke-bin/publisher-smoke-bin-1.0.0.ebuild")); err != nil {
		t.Fatal(err)
	}
}
