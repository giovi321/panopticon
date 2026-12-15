# Front end
FROM node:24-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

# Server with the front end embedded
FROM golang:1 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
# VERSION is the short form shown in the UI; COMMIT the full hash and
# BUILD_DATE the UTC build time (RFC 3339), shown in Settings, About.
ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}" \
      -o /out/panopticon ./cmd/panopticon

# Runtime
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/panopticon /panopticon
EXPOSE 8080
VOLUME /data
# Startup values come from the environment; every other setting lives in the
# database. -config names an old config file to import once: a path that does
# not exist is not an error.
ENV PANOPTICON_LISTEN=:8080 PANOPTICON_DATABASE=/data/panopticon.db
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["/panopticon", "health"]
ENTRYPOINT ["/panopticon"]
CMD ["-config", "/config/panopticon.yaml"]
