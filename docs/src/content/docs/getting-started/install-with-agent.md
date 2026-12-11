---
title: Install with a coding agent
description: Give a coding agent this repository's URL and it installs Panopticon for you.
---

Give a coding agent this repository's URL (`https://github.com/giovi321/panopticon`) and ask it to install Panopticon. The agent reads [AGENTS.md](https://github.com/giovi321/panopticon/blob/main/AGENTS.md) in the repository root, which is the text below.

This page is for an AI coding agent that was given this repository's URL and asked to install Panopticon for a user. Panopticon is a monitoring core: it reads host status from an MQTT broker, raises issues from rules, and serves a web console. It runs as one container.

Follow the order below. Do not skip the questions.

## Prerequisites

Check these on the target host and tell the user what is missing:

- Docker with the Compose plugin (`docker compose version`)
- An MQTT broker the host can reach (for host metrics). Without one, Panopticon still starts (`mqtt.broker: ""`) but shows no hosts
- server-status-go v1.5.0 or later on every host to monitor, with its `panopticon:` section enabled, so the manifests fill the map and the storage layout is published. Installing the agents is a separate task: see the server-status-go documentation
- Shell access to the target host, and a user who may run `docker`

## Questions to ask the user first

Ask all of them in one message and wait for the answers.

1. MQTT broker URL (for example `tcp://192.0.2.10:1883`), username and password. Empty if no broker yet
2. Public URL behind a reverse proxy with TLS (for example `https://panopticon.example.net`), or LAN-only on a private address and port?
3. Auth mode: basic (a user name and a password) or OIDC (issuer URL, client id, client secret, redirect URL, allowed groups). Basic can be added next to OIDC as a fallback
4. Install folder (default `/opt/panopticon`)
5. Vault folder path, if issue notes should be written as Markdown files (for example an Obsidian vault). Empty keeps the default empty `./vault` folder
6. Is automatic triage wanted (a coding agent that reads an issue and posts a diagnosis)? If yes, point the user to the Triage section of the documentation and set it up after the base install works. Do not configure it now

## Install

1. Create the folder and the data directories. The container runs as uid 65532:

   ```bash
   sudo mkdir -p <folder>/data <folder>/vault
   cd <folder>
   sudo chown 65532:65532 data vault
   ```

2. Fetch the example config and use it as the base:

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/giovi321/panopticon/main/deploy/panopticon.example.yaml
   mv panopticon.example.yaml panopticon.yaml
   ```

   Edit `panopticon.yaml`: set `mqtt.broker` and `mqtt.username`, the `auth` block (remove `oidc` when basic only, remove `basic` when OIDC only), `public_url` when there is a reverse proxy, and `vault.issues_dir` when the user gave a vault folder. Every secret in the file is a variable name ending in `_env`, never a value

3. Create a password hash. Use a password of at least 12 characters. Generate it for the user, show it once, and tell them to store it:

   ```bash
   docker run --rm -i ghcr.io/giovi321/panopticon:main hash-password
   ```

4. Write `.env` and set mode 600. Single quotes around the hash keep Compose from expanding the `$` signs. Replace the placeholders with real values; generate the session key with `openssl rand -hex 32`:

   ```bash
   PANOPTICON_BIND=127.0.0.1:8080
   PANOPTICON_HASH_ALEX='$2a$12$replace-with-your-hash'
   PANOPTICON_SESSION_KEY=replace-with-32-or-more-random-characters
   PANOPTICON_MQTT_PASSWORD=replace-me
   ```

   ```bash
   chmod 600 .env
   ```

   The variable names must match the `*_env` keys in `panopticon.yaml`. For OIDC add the client secret variable the config names. Panopticon refuses to start when a named variable is empty

5. Write `compose.yaml`:

   ```yaml
   services:
     panopticon:
       image: ghcr.io/giovi321/panopticon:main
       container_name: panopticon
       restart: unless-stopped
       env_file: .env
       ports:
         - "${PANOPTICON_BIND:-127.0.0.1:8080}:8080"
       volumes:
         - ./panopticon.yaml:/config/panopticon.yaml:ro
         - ./data:/data
         - ./vault:/vault
       read_only: true
       cap_drop: [ALL]
       security_opt: ["no-new-privileges:true"]
   ```

   `deploy/compose.yaml` in the repository is the author's full file (triage key mounts, integration secrets); use it only if the user needs those

6. Start it and read the log:

   ```bash
   docker compose up -d
   docker compose logs --tail 50 panopticon
   ```

   A healthy start logs `state loaded`, then `listening` with the auth mode

## Verify

- `curl -fsS http://127.0.0.1:8080/api/health` answers 200. The container's own health status in `docker compose ps` uses the same endpoint
- Open the console at the bind address (or the public URL) and sign in
- With MQTT configured, server-status-go hosts appear on the Map within a minute. If none appear, check the broker URL and credentials in the log, and that the agents publish under `mqtt.server_status.base_topic`

## First steps for the user

- Map: hosts that publish a manifest appear on their own. Hand-made nodes and dependencies can be added on the Map screen, or loaded from a map file
- Rules: the default rules are seeded at first start (CPU, memory, filesystem, disk health and others). Review them on the Rules screen before adding channels
- Channels (MQTT, webhook, Telegram) and integrations (Home Assistant, Proxmox, UniFi) are added in Settings once the base install works

## Upgrade

Pin the image instead of `main`: use a release tag such as `v0.1.0`, a `sha-<short>` tag, or the digest (`ghcr.io/giovi321/panopticon@sha256:...`) in `compose.yaml`. To upgrade, change the tag or digest, then `docker compose pull && docker compose up -d`. Migrations run at start. Back up first: stop the service and copy the `data` folder, because some migrations cannot be rolled back. See the Upgrades page of the documentation.

## Never do this

- Do not expose Panopticon to the internet without auth and TLS. Do not set `auth.mode: none` on any address except loopback
- Do not commit `.env`, `data/` or `panopticon.yaml` with real values to a repository
- Do not put a secret value in `panopticon.yaml`; use the `*_env` keys
- Do not print the password, hash or session key back into chat logs beyond the one-time display above
- Do not run the container as root or add capabilities

Documentation: <https://giovi321.github.io/panopticon/>
