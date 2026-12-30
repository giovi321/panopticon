---
title: CI
description: The workflows, their permissions, and pinned actions.
---

CI runs on GitHub Actions, on GitHub-hosted `ubuntu-latest` runners. Build steps run in containers, so the runner needs no language toolchains. Both workflows default to `contents: read`; a job asks for more only where it needs it.

## ci.yml

Runs on every pull request, on pushes to `main`, on `v*` tags, and on demand. It has two jobs.

| Job | Runs on | Permissions | Steps |
|---|---|---|---|
| `build` | every trigger | `contents: read` | `go vet` and `go test`, then `go test -race`, in a `golang:1` container, then the image build (`docker build`, front end included) |
| `publish` | pushes to `main` and `v*` tags, after `build` passes | `contents: read`, `packages: write` | Build the image again, push `ghcr.io/giovi321/panopticon` as `sha-<short>` and `main` (or the release tag), write the image digest to the run summary |

Pull requests never reach `publish`, so code from a fork never runs with write access. The workflows do not use `pull_request_target`. A branch protection or ruleset should require the status check `build`.

Containers run as the runner's uid and gid (`--user "$(id -u):$(id -g)"`), so files written into the workspace stay removable.

## docs.yml

Builds this site. On pull requests that touch `docs/**` it only builds, as a check. On pushes to `main` that touch `docs/**` or the workflow, and on demand, it builds and deploys to GitHub Pages.

- Build: `npm ci` and `npm run build` in a `node:22` container, with `contents: read`
- Deploy: a separate job with `pages: write` and `id-token: write`, the only place those permissions are granted. The repository's Pages source must be set to GitHub Actions

## Pinned actions

Third-party actions are pinned to a commit SHA with the version in a comment:

```yaml
- uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
```

To update one, look up the commit of the new tag:

```sh
gh api repos/actions/checkout/git/ref/tags/v7.0.1 --jq .object.sha
```

If the tag is annotated (`.object.type` is `tag`), follow it once more with `gh api repos/<owner>/<repo>/git/tags/<sha>` to reach the commit.

## Working rules

- One pull request per change, branched from `main`, squash merged
- CI must pass before merge
- Commits stage explicit paths, never everything
- Secrets never enter the repository; `.env` files are ignored
