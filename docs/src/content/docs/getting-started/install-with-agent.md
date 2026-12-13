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
- An MQTT broker the host can reach (for host metrics). Without one, Panopticon still starts but shows no hosts. The broker is added in Settings > Integrations after the first sign-in, not in the config file
- server-status v1.5.0 or later on every host to monitor, with its `panopticon:` section enabled, so the manifests fill the map and the storage layout is published. Installing the agents is a separate task: see the server-status documentation
- Shell access to the target host, and a user who may run `docker`

## Questions to ask the user first

Ask all of them in one message and wait for the answers.

1. MQTT broker URL (for example `tcp://192.0.2.10:1883`), username and password. Empty if no broker yet. These go into Settings > Integrations after the first sign-in (see "First steps for the user"), not into `panopticon.yaml`
2. Public URL behind a reverse proxy with TLS (for example `https://panopticon.example.net`), or LAN-only on a private address and port?
3. Sign-in: local accounts (the default; the first administrator is created at first sign-in with the setup token from the log, or with `panopticon user add`) or OIDC (issuer URL, client id, client secret, redirect URL, allowed groups). An environment user (a user name and a password hash in `.env`) can be added as a way in when everything else fails. If the install sits behind a reverse proxy, also ask for the proxy's address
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

   Edit `panopticon.yaml`: set the `auth` block (leave it out for local accounts; add `oidc` for OIDC; add `basic` only for an environment user; set `trusted_proxies` to the reverse proxy's address when there is one), `public_url` when there is a reverse proxy, and `vault.issues_dir` when the user gave a vault folder. Every secret in the file is a variable name ending in `_env`, never a value

3. Only when the user wants an environment user: create a password hash. Use a password of at least 12 characters. Generate it for the user, show it once, and tell them to store it:

   ```bash
   docker run --rm -i ghcr.io/giovi321/panopticon:main hash-password
   ```

   Skip this step for local accounts only

4. Write `.env` and set mode 600. Replace the placeholders with real values; generate the secrets key with `openssl rand -hex 32`. It is recommended: it seals secrets saved in Settings, such as the OIDC client secret. Tell the user to keep a copy, because stored secrets cannot be read without it. A hash line is needed only for an environment user, and single quotes around it keep Compose from expanding the `$` signs:

   ```bash
   PANOPTICON_BIND=127.0.0.1:8080
   PANOPTICON_SECRETS_KEY=replace-with-32-or-more-random-characters
   PANOPTICON_HASH_ALEX='$2a$12$replace-with-your-hash'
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

   A healthy start logs `state loaded`, then `listening` with the auth mode. With local accounts and no administrator yet, it also logs `no administrator: open /auth/setup and enter setup token <token>`. Give that token to the user, who pastes it on the setup page. Do not paste the token anywhere else

## Verify

- `curl -fsS http://127.0.0.1:8080/api/health` answers 200. The container's own health status in `docker compose ps` uses the same endpoint
- Open the console at the bind address (or the public URL) and sign in. With local accounts the first visit shows the setup page: the user enters the setup token from the log and chooses the administrator's name and password (12 to 256 characters). With a reverse proxy in front, check that `auth.trusted_proxies` holds the proxy's address
- With an MQTT broker added in Settings > Integrations, server-status hosts appear on the Map within a minute. If none appear, use Test connection on the broker (it says whether the login was accepted and whether an agent message arrived), check the broker's last error in the Integrations list, and check that the agents publish under the broker's base topic

## First steps for the user

- Map: hosts that publish a manifest appear on their own. Hand-made nodes and dependencies can be added on the Map screen, or loaded from a map file
- Rules: the default rules are seeded at first start (CPU, memory, filesystem, disk health and others). Review them on the Rules screen before adding channels
- MQTT broker: Settings > Integrations > Add integration > MQTT broker. Enter the address, user name and password; the password is stored sealed when `PANOPTICON_SECRETS_KEY` is set. Without that key, put the password in an `env:PANOPTICON_INT_MQTT_PASSWORD` variable in `.env` (restart once) and reference it in the field
- Channels (MQTT, webhook, Telegram) and the other integrations (Home Assistant, Proxmox, UniFi) are added in Settings once the base install works

## Upgrade

Pin the image instead of `main`: use a release tag such as `v0.1.0`, a `sha-<short>` tag, or the digest (`ghcr.io/giovi321/panopticon@sha256:...`) in `compose.yaml`. To upgrade, change the tag or digest, then `docker compose pull && docker compose up -d`. Migrations run at start. Back up first: stop the service and copy the `data` folder, because some migrations cannot be rolled back. See the Upgrades page of the documentation.

## Never do this

- Do not expose Panopticon to the internet without auth and TLS. Do not set `auth.mode: none` on any address except loopback
- Do not commit `.env`, `data/` or `panopticon.yaml` with real values to a repository
- Do not put a secret value in `panopticon.yaml`; use the `*_env` keys
- Do not print the password, hash or secrets key back into chat logs beyond the one-time display above
- Do not paste the setup token anywhere but the setup page, and do not store it
- Do not run the container as root or add capabilities

Documentation: <https://giovi321.github.io/panopticon/>
