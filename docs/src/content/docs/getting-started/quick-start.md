---
title: Quick start
description: Get the image, write the environment file, and run Panopticon with Docker Compose.
---

This page gets Panopticon running on one host with local accounts and, optionally, MQTT. There is no config file: a few startup variables go in `.env`, and everything else (OIDC, probes, channels) is set afterwards in Settings. See the [Admin guide](../../admin-guide/configuration/).

## Prerequisites

- Docker with the Compose plugin
- The image `ghcr.io/giovi321/panopticon`, or the repository to build it yourself
- Optional: an MQTT broker with [server-status](https://giovi321.github.io/server-status/) agents publishing to it

## 1. Get the image

Pull the published image and tag it with the name the bundled `compose.yaml` uses:

```sh
docker pull ghcr.io/giovi321/panopticon:main
docker tag ghcr.io/giovi321/panopticon:main panopticon:latest
```

To pin a version, pull a `sha-<short>` tag or a release tag such as `v0.1.0`, or reference the digest in your own Compose file. You still need the repository for `deploy/compose.yaml` and `deploy/.env.example` in the next step. To build the image yourself instead, Docker is all you need: Node and Go run inside the build stages.

```sh
git clone https://github.com/giovi321/panopticon.git
cd panopticon
docker build --build-arg VERSION=local -t panopticon:latest .
```

## 2. Create the install directory

```sh
sudo mkdir -p /opt/panopticon/data
sudo chown "$USER" /opt/panopticon
cp deploy/compose.yaml deploy/.env.example /opt/panopticon/
cd /opt/panopticon
mv .env.example .env
sudo chown 65532:65532 data
```

The container runs as the distroless `nonroot` user, uid 65532, with a read-only root file system. `data/` holds the SQLite database and must be writable by that uid.

## 3. Hash a password for a break-glass user (optional)

A break-glass user is an administrator set by an environment variable. It works for scripts, is never locked and is the way in when every other account is lost. Skip this step and the matching line below if you want local accounts only.

```sh
docker run --rm -i panopticon:latest hash-password
```

Type a password of at least 12 characters and press Enter. The command prints an argon2id hash.

## 4. Edit the environment file

Edit `.env` next to `compose.yaml` and keep it mode 600. It holds the startup variables and the secrets, plus the address Compose publishes the port on:

```sh
# Address and port on the host. Keep it on a private or loopback address.
PANOPTICON_BIND=127.0.0.1:8080
# Seals secrets saved in Settings. Recommended: openssl rand -base64 48, and keep a copy
PANOPTICON_SECRETS_KEY=replace-with-32-or-more-random-characters
# Optional: the break-glass user admin1 with the hash from step 3. Single quotes, or Compose expands the $ signs.
PANOPTICON_BASIC_USER_ADMIN1='$argon2id$v=19$m=65536,t=3,p=4$replace$with-the-hash-from-step-3'
```

```sh
chmod 600 .env
```

The image already sets `PANOPTICON_LISTEN=:8080` and `PANOPTICON_DATABASE=/data/panopticon.db`. Panopticon refuses to start with sign-in off on a non-loopback address. The full list of variables is in [Configuration](../../admin-guide/configuration/#startup-environment).

## 5. Check the compose file

The bundled `compose.yaml` mounts `./data` and has no config mount: nothing else needs writing. Probes, channels, the vault and the rest are set in Settings after the first sign-in.

## 6. Start it

The bundled `compose.yaml` also mounts `./vault` for issue notes. If you do not use vault notes yet, create the directory anyway so the mount works:

```sh
mkdir -p vault && sudo chown 65532:65532 vault
docker compose up -d
docker compose logs -f panopticon
```

A healthy start logs `state loaded`, then `listening`. The MQTT broker is set in the web UI: after you sign in, add it in Settings > Integrations > Add integration > MQTT broker (see [MQTT broker](../../integrations/mqtt-broker/)). Once it is connected, server-status hosts appear within a minute.

With no administrator yet, the log also holds a setup token (`no administrator: open /auth/setup and enter setup token ...`). Open `http://127.0.0.1:8080`, paste the token on the first-run page and create the administrator. When a break-glass user is set, there is no setup page: sign in with that user. Continue with [First sign-in](../first-sign-in/).

## Put it behind a reverse proxy

Panopticon serves plain HTTP. To reach it from other machines, keep `PANOPTICON_BIND` on a private address and put a TLS reverse proxy in front of it, reachable from your LAN or VPN only. Set `public_url` in Settings > General to the proxy address (for example `https://panopticon.example.com`) so links in messages and notes point to it. Set `auth.trusted_proxies` in Settings > Sign-in to the proxy's address, or every client looks like the proxy and shares one failure limit. No authentication is needed at the proxy: Panopticon signs people in itself.
