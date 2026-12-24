package gentoo

import (
	"errors"
	"strings"

	policyconfig "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/arran4/gentoo-overlay-publisher/localoverlay"
	"github.com/arran4/gentoo-overlay-publisher/overlay"
	"github.com/goreleaser/goreleaser/v2/internal/git"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

// applyCandidate requires a caller-owned, clean checkout at the exact revision
// obtained from the publication transport. All package reconciliation and
// writes are delegated to the shared library.
func applyCandidate(ctx *context.Context, dir, revision string, policy policyconfig.Resolved, candidate overlay.Candidate) (overlay.ChangeSet, error) {
	head, err := git.Run(ctx, "-C", dir, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != revision || revision == "" {
		return overlay.ChangeSet{}, errors.New("overlay checkout is not at the expected revision")
	}
	status, err := git.Run(ctx, "-C", dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil || status != "" {
		return overlay.ChangeSet{}, errors.New("overlay checkout is not clean")
	}
	checkout := localoverlay.Checkout{Directory: dir, Base: revision}
	snapshot, err := checkout.Read(policy)
	if err != nil {
		return overlay.ChangeSet{}, err
	}
	plan, err := overlay.Plan(policy, snapshot, candidate)
	if err != nil {
		return overlay.ChangeSet{}, err
	}
	if err := checkout.Apply(ctx, policy, plan); err != nil {
		return overlay.ChangeSet{}, err
	}
	return plan, nil
}
