---
title: Build
description: Building the image, the binary and the front end, and running locally.
---

## Container image

The supported build is the container image. The build host needs Docker and nothing else.

```sh
docker build --build-arg VERSION=dev -t panopticon:dev .
```

The `Dockerfile` has three stages:

| Stage | Base | Does |
|---|---|---|
| `web` | `node:24-bookworm-slim` | `npm ci` and `npm run build` in `web/`, output in `internal/webui/dist` |
| `server` | `golang:1` | `go build` with `CGO_ENABLED=0`, `-trimpath`, version set through `-ldflags -X main.version` |
| runtime | `gcr.io/distroless/static-debian12:nonroot` | The binary only, user `nonroot` (uid 65532), port 8080, `VOLUME /data`, health check `panopticon health` |

## Local development

Local development needs Go and Node.

```sh
make web     # builds the front end into internal/webui/dist
make build   # builds bin/panopticon with the front end embedded
make test    # go vet and go test
make dev     # Vite dev server against a backend on :8080
make image   # docker build with the version from git describe
```

Run the backend with sample data and no auth, on loopback:

```sh
./bin/panopticon -demo
```

Then, in a second terminal, `make dev` and open the address Vite prints. The dev server proxies `/api` to `localhost:8080`.

To run against real data, set the environment (`PANOPTICON_DATABASE=./panopticon.db ./bin/panopticon`). Without any variable, Panopticon listens on `127.0.0.1:8080`; sign-in is off only with `PANOPTICON_AUTH_MODE=none`.

## Front end

`web/` is React with Vite, TypeScript, Tailwind CSS 4 and shadcn/ui components copied into `web/src/components/ui`. Fonts are bundled through Fontsource; nothing is loaded from the network at runtime. The design system is in `DESIGN.md` at the repository root; the screens and components in `docs/UI.md`.

Navigation is a small hash switch with no router library: `#/`, `#/status/<id>`, `#/map`, `#/checks`, `#/storage`, `#/rules`, `#/issues`, `#/maintenance`, `#/gate` and `#/settings/...`, with the detail addresses listed in `docs/UI.md`. The Map screen and its graph libraries (xyflow, elkjs) are loaded only when the tab opens.

## Documentation site

This site lives in `docs/`, beside the design documents, and is built with Astro Starlight. Astro reads only `docs/src`.

```sh
cd docs
npm install
npm run dev      # live preview
npm run build    # static site in docs/dist
```
