package client

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/go-github/v91/github"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

// commitAppPackage is the small API-only exception to native Git publication:
// an installation token asks GitHub to supply the commit's identity. The
// checked local package plan and staged paths are still the same as for Git.
func (c *githubClient) commitAppPackage(ctx *context.Context, repo Repo, message, dir, revision, targetRevision string, paths []string, checkRefs func() error) error {
	if targetRevision != "" && targetRevision != revision {
		return errors.New("publication commit must extend the verified target head")
	}
	parent, _, err := githubDo(ctx, func() (*github.Commit, *github.Response, error) {
		return c.client.Git.GetCommit(ctx, repo.Owner, repo.Name, revision)
	})
	if err != nil {
		return err
	}
	if parent.GetSHA() != revision {
		return errors.New("provider returned an unexpected commit")
	}
	entries := make([]*github.TreeEntry, 0, len(paths))
	for _, path := range paths {
		entry := &github.TreeEntry{Path: new(path), Type: new("blob"), Mode: new("100644")}
		filename := filepath.Join(dir, filepath.FromSlash(path))
		info, err := os.Lstat(filename)
		if errors.Is(err, fs.ErrNotExist) {
			// A nil SHA removes the staged path in GitHub's tree API.
			entries = append(entries, entry)
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("verified package path is no longer a regular file")
		}
		content, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		blob, _, err := githubDo(ctx, func() (*github.Blob, *github.Response, error) {
			return c.client.Git.CreateBlob(ctx, repo.Owner, repo.Name, github.Blob{Content: new(base64.StdEncoding.EncodeToString(content)), Encoding: new("base64")})
		})
		if err != nil {
			return err
		}
		if blob == nil || blob.GetSHA() == "" {
			return errors.New("provider did not return a valid blob reference")
		}
		entry.SHA = blob.SHA
		entries = append(entries, entry)
	}
	tree, _, err := githubDo(ctx, func() (*github.Tree, *github.Response, error) {
		return c.client.Git.CreateTree(ctx, repo.Owner, repo.Name, parent.GetTree().GetSHA(), entries)
	})
	if err != nil {
		return err
	}
	if tree == nil || tree.GetSHA() == "" {
		return errors.New("provider did not return a valid tree reference")
	}
	commit, _, err := githubDo(ctx, func() (*github.Commit, *github.Response, error) {
		return c.client.Git.CreateCommit(ctx, repo.Owner, repo.Name, github.Commit{
			Message: &message, Tree: tree, Parents: []*github.Commit{parent},
		}, nil)
	})
	if err != nil {
		return err
	}
	if commit == nil || commit.GetSHA() == "" {
		return errors.New("provider did not return a valid commit reference")
	}
	if err := checkRefs(); err != nil {
		return err
	}
	ref := "refs/heads/" + repo.Branch
	if targetRevision == "" {
		_, _, err = githubDo(ctx, func() (*github.Reference, *github.Response, error) {
			return c.client.Git.CreateRef(ctx, repo.Owner, repo.Name, github.CreateRef{Ref: ref, SHA: commit.GetSHA()})
		})
	} else {
		_, _, err = githubDo(ctx, func() (*github.Reference, *github.Response, error) {
			return c.client.Git.UpdateRef(ctx, repo.Owner, repo.Name, ref, github.UpdateRef{SHA: commit.GetSHA(), Force: new(false)})
		})
	}
	return err
}
