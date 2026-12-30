---
title: Releases
description: How an image is built, tagged and deployed by digest.
---

Every merge to `main` produces an image, and a deployment pins that image by digest.

## From merge to running

1. Merge a pull request to `main`
2. CI builds and pushes `ghcr.io/giovi321/panopticon:sha-<short>` and `:main`. The version inside the binary, shown by `GET /api/health`, is the output of `git describe --tags` (see Version tags below), or `sha-<short>` when the repository has no tag; the full commit and the build time are passed as build arguments and shown in Settings, About (`GET /api/about`)
3. The run log and summary print the digest: `ghcr.io/giovi321/panopticon@sha256:...`
4. Put that digest in the deployment's `compose.yaml` (`image: ghcr.io/giovi321/panopticon@sha256:...`) and apply it on the host
5. Check `GET /api/health` for the new version

A package that is private pulls with a token that has `read:packages`; set the package public in its settings to pull without one.

## Why a digest

A tag such as `main` moves with every merge. A digest names exactly one image, so the deployed version is recorded where the deployment is configured, an upgrade is a one-line change, and the rollback is the previous line.

## Version tags

A pushed tag `vX.Y.Z` builds an image that carries the tag as its version, and CI pushes it as `:vX.Y.Z` next to `:sha-<short>`. Between tags the version is the last tag plus the commits since it.

## Before you merge

- Migrations are forward only. A change that adds one needs a backup step in its deploy notes
- Settings added need defaults, so existing databases keep working
- Update the documentation pages that describe the changed behaviour in the same pull request
