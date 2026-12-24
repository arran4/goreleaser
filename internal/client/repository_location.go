package client

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"

	"code.gitea.io/sdk/gitea"
	"github.com/google/go-github/v93/github"
	"github.com/goreleaser/goreleaser/v2/internal/tmpl"
	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

// repositoryLocation resolves the clone URL through the already authenticated
// provider SDK. Package metadata does not choose a credential destination.
func repositoryLocation(ctx *context.Context, cli Client, repo Repo) (checkoutRemote, error) {
	switch c := cli.(type) {
	case *githubClient:
		p, _, err := githubDo(ctx, func() (*github.Repository, *github.Response, error) {
			return c.client.Repositories.Get(ctx, repo.Owner, repo.Name)
		})
		if err != nil {
			return checkoutRemote{}, err
		}
		return checkoutRemote{URL: p.GetCloneURL(), Branch: cmp.Or(repo.Branch, p.GetDefaultBranch()), DefaultBranch: p.GetDefaultBranch()}, nil
	case *gitlabClient:
		p, _, err := gitlabDo(ctx, func() (*gitlab.Project, *gitlab.Response, error) {
			return c.client.Projects.GetProject(gitlabProjectID(repo), nil)
		})
		if err != nil {
			return checkoutRemote{}, err
		}
		return checkoutRemote{URL: p.HTTPURLToRepo, Branch: cmp.Or(repo.Branch, p.DefaultBranch), DefaultBranch: p.DefaultBranch}, nil
	case *giteaClient:
		p, _, err := giteaDo(ctx, func() (*gitea.Repository, *gitea.Response, error) {
			return c.client.GetRepo(repo.Owner, repo.Name)
		})
		if err != nil {
			return checkoutRemote{}, err
		}
		return checkoutRemote{URL: p.CloneURL, Branch: cmp.Or(repo.Branch, p.DefaultBranch), DefaultBranch: p.DefaultBranch}, nil
	default:
		return checkoutRemote{}, ErrNotImplemented
	}
}

// repositoryOrigin is the trusted provider origin configured by the release
// client, not the clone URL returned by repository metadata.
func repositoryOrigin(ctx *context.Context) (string, error) {
	var raw string
	switch ctx.TokenType {
	case context.TokenTypeGitHub:
		raw = cmp.Or(ctx.Config.GitHubURLs.API, DefaultGitHubDownloadURL)
	case context.TokenTypeGitLab:
		raw = cmp.Or(ctx.Config.GitLabURLs.API, DefaultGitLabDownloadURL)
	case context.TokenTypeGitea:
		raw = ctx.Config.GiteaURLs.API
	default:
		return "", ErrNotImplemented
	}
	raw, err := tmpl.New(ctx).Apply(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("overlay publication requires a trusted HTTPS provider")
	}
	if ctx.TokenType == context.TokenTypeGitHub && u.Host == "api.github.com" {
		u.Host = "github.com"
	}
	return "https://" + u.Host, nil
}

func checkRepositoryOrigin(origin string, remotes ...checkoutRemote) error {
	for _, remote := range remotes {
		u, err := url.Parse(remote.URL)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme+"://"+u.Host != origin || u.Path == "" {
			return errors.New("provider returned an unexpected overlay clone origin")
		}
	}
	return nil
}

func repositoryAuthEnv(origin, user, token string) []string {
	// Scope authorization to the configured HTTPS provider. No credentials
	// enter a remote URL, command arguments, checkout config or debug logs.
	encoded := base64.StdEncoding.EncodeToString([]byte(user + ":" + token))
	return []string{
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=http." + origin + "/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic " + encoded,
		"GIT_CONFIG_KEY_1=http.followRedirects", "GIT_CONFIG_VALUE_1=false",
		"GIT_CONFIG_KEY_2=credential.helper", "GIT_CONFIG_VALUE_2=",
	}
}

func repositoryGitUsername(ctx *context.Context, cli Client, token string) (string, error) {
	switch c := cli.(type) {
	case *githubClient:
		return "x-access-token", nil
	case *gitlabClient:
		if checkUseJobToken(*ctx, token) {
			return "gitlab-ci-token", nil
		}
		return "oauth2", nil
	case *giteaClient:
		user, _, err := giteaDo(ctx, func() (*gitea.User, *gitea.Response, error) { return c.client.GetMyUserInfo() })
		if err != nil {
			return "", err
		}
		if user == nil || user.UserName == "" {
			return "", errors.New("could not resolve Gitea token identity")
		}
		return user.UserName, nil
	default:
		return "", ErrNotImplemented
	}
}

// EditPackageRepository applies one package edit through the existing release
// provider or explicit SSH configuration, and then opens the configured review
// request using GoReleaser's existing provider client.
func EditPackageRepository(ctx *context.Context, cli Client, ref config.RepoRef, author config.CommitAuthor, message string, edit RepositoryEditor) (changed bool, reviewURL string, retErr error) {
	targetRepo := RepoFromRef(ref)
	if ref.Git.URL != "" {
		if author.UseGitHubAppToken {
			return false, "", errors.New("GitHub App commit identity requires the GitHub API provider")
		}
		if ref.PullRequest.Enabled {
			return false, "", errors.New("pull requests require a supported code-hosting provider")
		}
		key, cleanup, err := keyPath(ref.Git.PrivateKey)
		if err != nil {
			return false, "", err
		}
		if cleanup != nil {
			defer func() { retErr = errors.Join(retErr, cleanup()) }()
		}
		cmd, err := tmpl.New(ctx).WithExtraFields(tmpl.Fields{"KeyPath": key}).Apply(cmp.Or(ref.Git.SSHCommand, DefaultGitSSHCommand))
		if err != nil {
			return false, "", err
		}
		remote := checkoutRemote{URL: ref.Git.URL, Branch: ref.Branch}
		changed, _, err := editRepository(ctx, remote, remote, author, message, []string{"GIT_SSH_COMMAND=" + cmd, "GIT_TERMINAL_PROMPT=0"}, edit, nil)
		return changed, "", err
	}
	token := ctx.Token
	var err error
	if ref.Token != "" {
		token, err = tmpl.New(ctx).ApplySingleEnvOnly(ref.Token)
		if err != nil {
			return false, "", err
		}
		cli, err = newWithToken(ctx, token)
		if err != nil {
			return false, "", err
		}
	} else if cli == nil {
		cli, err = New(ctx)
		if err != nil {
			return false, "", err
		}
	}
	baseRepo := targetRepo
	var opener PullRequestOpener
	if ref.PullRequest.Enabled {
		baseRepo.Owner = cmp.Or(ref.PullRequest.Base.Owner, targetRepo.Owner)
		baseRepo.Name = cmp.Or(ref.PullRequest.Base.Name, targetRepo.Name)
		baseRepo.Branch = ref.PullRequest.Base.Branch
		prClient, err := NewIfToken(ctx, cli, ref.PullRequest.Token)
		if err != nil {
			return false, "", err
		}
		var ok bool
		opener, ok = prClient.(PullRequestOpener)
		if !ok {
			return false, "", errors.New("provider does not support opening review requests")
		}
	}
	base, err := repositoryLocation(ctx, cli, baseRepo)
	if err != nil {
		return false, "", fmt.Errorf("resolve base repository: %w", err)
	}
	target, err := repositoryLocation(ctx, cli, targetRepo)
	if err != nil {
		return false, "", fmt.Errorf("resolve target repository: %w", err)
	}
	if ref.PullRequest.Enabled && target.Branch == target.DefaultBranch {
		return false, "", errors.New("review head must not be the target repository default branch")
	}
	origin, err := repositoryOrigin(ctx)
	if err != nil {
		return false, "", err
	}
	if err := checkRepositoryOrigin(origin, base, target); err != nil {
		return false, "", err
	}
	user, err := repositoryGitUsername(ctx, cli, token)
	if err != nil {
		return false, "", err
	}
	var committer repositoryCommitter
	if author.UseGitHubAppToken {
		githubClient, ok := cli.(*githubClient)
		if !ok {
			return false, "", errors.New("GitHub App commit identity requires the GitHub API provider")
		}
		targetRepo.Branch = target.Branch
		committer = func(dir, revision, targetRevision string, paths []string, checkRefs func() error) error {
			return githubClient.commitAppPackage(ctx, targetRepo, message, dir, revision, targetRevision, paths, checkRefs)
		}
	}
	changed, present, err := editRepository(ctx, base, target, author, message, repositoryAuthEnv(origin, user, token), edit, committer)
	if err != nil {
		return false, "", err
	}
	if opener == nil || !present {
		return changed, "", nil
	}
	baseRepo.Branch = base.Branch
	targetRepo.Branch = target.Branch
	prURL, err := opener.OpenPullRequest(ctx, baseRepo, targetRepo, message, ref.PullRequest.Draft)
	return changed, prURL, err
}
