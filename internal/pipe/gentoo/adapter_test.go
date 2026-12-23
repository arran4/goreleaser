package gentoo

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	stdctx "context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/arran4/gentoo-overlay-publisher/localoverlay"
	"github.com/arran4/gentoo-overlay-publisher/overlay"
	"github.com/goreleaser/goreleaser/v2/internal/artifact"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func testArchive(t *testing.T, includeDoc bool, machine uint16) *artifact.Artifact {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	elf := make([]byte, 64)
	copy(elf, "\x7fELF")
	elf[4], elf[5], elf[6] = 2, 1, 1
	binary.LittleEndian.PutUint16(elf[16:], 2)
	binary.LittleEndian.PutUint16(elf[18:], machine)
	write := func(name string, mode int64, data []byte) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	write("release/header", 0755, elf)
	if includeDoc {
		write("release/README.md", 0644, []byte("documentation"))
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	name := "header_1.2.3_linux_amd64.tar.gz"
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return &artifact.Artifact{Name: name, Path: path, Goos: "linux", Goarch: "amd64", Type: artifact.UploadableArchive,
		Extra: artifact.Extras{artifact.ExtraID: "default", artifact.ExtraFormat: "tar.gz", artifact.ExtraWrappedIn: "release", artifact.ExtraBinaries: []string{"header"}, artifact.ExtraFiles: []string{"README.md"}}}
}

func TestSharedCandidate(t *testing.T) {
	layer, err := policyconfig.ParseGoReleaserStanza("producer", []byte(`gentoo_overlays:
- name: header
  category: app-text
  description: Example release adapter
  license: MIT
  homepage: https://example.org/header
  dodoc: [README.md]
  keep_versions: 1
  version_retention_strategy: keep_latest
`))
	if err != nil {
		t.Fatal(err)
	}
	policies, err := policyconfig.Resolve(policyconfig.Context{ProjectName: "header", Tag: "v1.2.3", Version: "1.2.3", GentooVersion: "1.2.3"}, layer)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		doc     bool
		machine uint16
		fail    bool
	}{
		{"verified", true, 62, false},
		{"wrong ELF", true, 183, true},
		{"missing doc", false, 62, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Wrap(stdctx.Background(), config.Project{ProjectName: "header"})
			ctx.Version = "1.2.3"
			ctx.Git.CurrentTag = "v1.2.3"
			ctx.Artifacts.Add(testArchive(t, tc.doc, tc.machine))
			result, err := candidate(ctx, policies[0], "https://github.com/example/header/releases/download/{{ .Tag }}/{{ .ArtifactName }}", fstest.MapFS{})
			if tc.fail {
				if err == nil {
					t.Fatal("malformed archive accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(result.Ebuild), "https://github.com/example/header/releases/download/v1.2.3/header_") || !strings.Contains(string(result.Ebuild), "dodoc") || len(result.Distfiles) != 1 {
				t.Fatalf("unexpected candidate: %+v", result)
			}
			checkout := localoverlay.Checkout{Directory: t.TempDir(), Base: "base"}
			if err := os.MkdirAll(filepath.Join(checkout.Directory, "metadata"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(checkout.Directory, "metadata/layout.conf"), []byte("thin-manifests = true\nmanifest-hashes = BLAKE2B SHA512\n"), 0644); err != nil {
				t.Fatal(err)
			}
			snapshot, err := checkout.Read(policies[0])
			if err != nil {
				t.Fatal(err)
			}
			plan, err := overlay.Plan(policies[0], snapshot, result)
			if err != nil {
				t.Fatal(err)
			}
			if err := plan.Validate(snapshot); err != nil {
				t.Fatal(err)
			}
			if len(plan.Edits) < 2 {
				t.Fatal("expected package and Manifest")
			}
			if err := checkout.Apply(t.Context(), policies[0], plan); err != nil {
				t.Fatal(err)
			}
			newSnapshot, err := checkout.Read(policies[0])
			if err != nil {
				t.Fatal(err)
			}
			repeat, err := overlay.Plan(policies[0], newSnapshot, result)
			if err != nil || len(repeat.Edits) > 0 {
				t.Fatalf("expected idempotent plan: %+v / %v", repeat, err)
			}
		})
	}
}

func TestResolveTargets(t *testing.T) {
	ctx := context.Wrap(t.Context(), config.Project{ProjectName: "header"})
	ctx.Version = "1.2.3"
	ctx.Git.CurrentTag = "v1.2.3"
	ctx.Config.Gentoos = []config.GentooOverlay{{
		GentooOverlay:     policyconfig.GentooOverlay{License: "MIT", MetadataPolicy: policyconfig.MetadataPolicy{Description: "{{ .ProjectName | title }} release"}},
		GentooPublication: config.GentooPublication{Repository: config.RepoRef{Owner: "example", Name: "overlay", Token: "{{ .Env.OVERLAY_TOKEN }}", PullRequest: config.PullRequest{Enabled: true}}},
	}}
	targets, err := resolveTargets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].policy.PackageName() != "header-bin" ||
		targets[0].policy.Description != "Header release" ||
		targets[0].policy.Repository.Branch != "header-1.2.3" ||
		targets[0].publication.Repository.Token != "{{ .Env.OVERLAY_TOKEN }}" ||
		targets[0].policy.Bindir != "/usr/bin" {
		t.Fatalf("unexpected resolved package and destination")
	}
	ctx.Config.Gentoos = append(ctx.Config.Gentoos, ctx.Config.Gentoos[0])
	if _, err := resolveTargets(ctx); err == nil {
		t.Fatal("duplicate configuration accepted")
	}
}
