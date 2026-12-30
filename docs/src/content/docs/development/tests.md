---
title: Tests
description: What the test suite covers and the rules for time-based tests.
---

```sh
go vet ./...
go test ./...
```

or `make test`. The suite needs no network, broker or database server: SQLite runs in a temporary file, MQTT and HTTP peers are fakes, and the vault is a temporary folder.

To run it without Go installed, use the same container CI uses:

```sh
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD":/src -w /src \
  -e HOME=/tmp -e GOCACHE=/tmp/cache -e GOMODCACHE=/tmp/mod -e GOFLAGS=-buildvcs=false \
  golang:1 sh -c 'mkdir -p internal/webui/dist && go vet ./... && go test -count=1 ./...'
```

`internal/webui/dist` must exist for the embed directive to compile, even when the front end is not built.

## Coverage by package

| Package | Covers |
|---|---|
| `internal/config` | Defaults, validation messages, secrets from the environment |
| `internal/state` | Observations, availability, staleness, retained values |
| `internal/ingest` | server-status topic mapping, discovery configs, the webhook body and tokens |
| `internal/engine` | Conditions, raise and clear with durations, hysteresis, worse, staleness, reminders, decisions, folding and the settle window |
| `internal/topo` | Link validation, loop detection, the dependency import with a fixture file |
| `internal/probe` | Check types (TCP, HTTP with a JSON field, TLS, DNS), `expect_failure`, thresholds, scheduling, map probes, groups |
| `internal/checks` | Check results, uptime, pauses, state changes |
| `internal/smartreview` | SMART review requests, verdicts and derived items |
| `internal/gate` | The notification gate's decisions, holds and burst cap |
| `internal/channels` | Adapters, routing, outbox ordering and backoff |
| `internal/tracker` | Note creation and numbering, appending, read-back of decisions, a note edited between two writes, renames |
| `internal/auth` | Sign-in form and setup, local accounts, lockouts, HTTP basic, OIDC flow, sessions |
| `internal/api` | Endpoints, errors, map and channel APIs |

## Rules for time-based tests

Anything that waits (raise and clear durations, the settle window, reminders, snooze ends, probe thresholds, retries) is tested with a fake clock that the test advances through the wait. A test never disables a wait to check what happens after it, because that would test the verdict and not the waiting.

## Front end

`npm run build` in `web/` type-checks and builds, and `npm test` runs the vitest tests of the front end: the logic in `web/src/lib` and the screens and components rendered to markup. There are no browser tests; UI work is checked in demo mode.
