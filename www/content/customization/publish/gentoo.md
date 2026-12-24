---
title: "Gentoo overlays"
weight: 135
---

GoReleaser can prepare a binary package for an existing Gentoo overlay from its
Linux release archives, then publish the ebuild, Manifest and package auxiliary
data in a single Git commit. The [Gentoo Overlay Publisher] library supplies
the Gentoo package policy, rendering and retention calculations.

```yaml {filename=".goreleaser.yaml"}
gentoo_overlays:
  - name: myproject
    category: app-misc
    description: My command line application
    homepage: https://example.org/myproject
    license: MIT
    ids: [default]
    dodoc: [README.md, LICENSE]
    doman:
      - src: myproject.1
        use: [man]
    useflags:
      - flag: man
        description: Install the manual page
    keep_versions: 2
    version_retention_strategy: keep_latest
    repository:
      owner: myorg
      name: overlay
      pull_request:
        enabled: true
```

This creates an `app-misc/myproject-bin` package, installing its binary to
`/usr/bin` and including the manual page when the `man` USE flag is enabled.
Choose the archive IDs and ensure the listed files are present in the applicable
Linux archives. The package name defaults to the project name, the category to
`app-misc`, and keywords to the architectures actually represented by those
archives.

The same [shared configuration reference][config] describes install
operations, archive selection, auxiliary files, metadata and version retention.
Set `keep_versions: 0` or omit it to disable automatic retirement. With positive
retention, specify whether to keep the latest versions or preserve prereleases.
Existing unowned files and unresolved source references are not silently removed.

Use the normal repository credentials and commit author settings, as for other
GoReleaser publishing destinations. GitHub and GitLab support pull requests
(or merge requests); direct publication also supports Gitea and explicitly
configured Git over SSH. Set `repository.token` only when the existing release
credential cannot access the overlay. When opening a pull request, GoReleaser
uses the configured base repository and branch, and the target branch defaults
to a per-release branch. A divergent target is not rewritten: update it against
the current base before rerunning the publication. Existing
`commit_author.use_github_app_token` uses GitHub's API-authored commit identity.

With `skip_upload: true`, only the local previews under `dist/gentoo/` are
generated. `skip_upload: auto` also skips publication for prereleases.
These previews are not automatically uploaded as release assets. The overlay
publication reconciles its complete package state at the verified checkout
before committing; this is when the existing Manifest and retention are applied.
Use `--skip=gentoo` to skip the Gentoo stage entirely.

[Gentoo Overlay Publisher]: https://github.com/arran4/gentoo-overlay-publisher
[config]: https://github.com/arran4/gentoo-overlay-publisher/blob/v0.0.5/docs/configuration.md
