---
title: Quick start
description: Get the image, write a minimal config, and run Panopticon with Docker Compose.
---

This page gets Panopticon running on one host with local accounts and, optionally, MQTT. Add OIDC, probes and channels afterwards from the [Admin guide](../../admin-guide/configuration/).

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

To pin a version, pull a `sha-<short>` tag or a release tag such as `v0.1.0`, or reference the digest in your own Compose file. You still need the repository for `deploy/compose.yaml` and `deploy/panopticon.example.yaml` in the next step. To build the image yourself instead, Docker is all you need: Node and Go run inside the build stages.

```sh
git clone https://github.com/giovi321/panopticon.git
cd panopticon
docker build --build-arg VERSION=local -t panopticon:latest .
```

## 2. Create the install directory

```sh
sudo mkdir -p /opt/panopticon/data
sudo chown "$USER" /opt/panopticon
cp deploy/compose.yaml deploy/panopticon.example.yaml /opt/panopticon/
cd /opt/panopticon
mv panopticon.example.yaml panopticon.yaml
sudo chown 65532:65532 data
```

The container runs as the distroless `nonroot` user, uid 65532, with a read-only root file system. `data/` holds the SQLite database and must be writable by that uid.

## 3. Hash a password for an environment user (optional)

An environment user is an administrator that lives in the file, works for scripts and is never locked. It is the way in when every other account is lost. Skip this step and the matching lines below if you want local accounts only.

```sh
docker run --rm -i panopticon:latest hash-password
```

Type a password of at least 12 characters and press Enter. The command prints a bcrypt hash.

## 4. Write the secrets file

Create `.env` next to `compose.yaml`, mode 600. It holds the secrets that `panopticon.yaml` names, plus the address Compose publishes the port on:

```sh
# Address and port on the host. Keep it on a private or loopback address.
PANOPTICON_BIND=127.0.0.1:8080
# Seals secrets saved in Settings. Recommended: openssl rand -hex 32, and keep a copy
PANOPTICON_SECRETS_KEY=replace-with-32-or-more-random-characters
# Optional: bcrypt hash from step 3. Single quotes, or Compose expands the $ signs.
PANOPTICON_HASH_ADMIN1='$2a$12$replace.with.the.hash.from.step.3'
# Only if MQTT is on and the broker needs a password
PANOPTICON_MQTT_PASSWORD=change-me
```

```sh
chmod 600 .env
```

## 5. Write a minimal config

Replace `panopticon.yaml` with this, then adjust:

```yaml
listen: ":8080"
database: /data/panopticon.db

mqtt:
  broker: tcp://192.0.2.10:1883   # leave empty ("") to run without MQTT
  username: panopticon
  password_env: PANOPTICON_MQTT_PASSWORD

# Optional environment user. Leave the auth block out for local accounts only.
auth:
  basic:
    users:
      - name: admin1
        password_hash_env: PANOPTICON_HASH_ADMIN1

probes:
  from_map: true
```

Every secret is a variable name ending in `_env`, never a value. Panopticon refuses to start when a named variable is empty, and refuses to start with sign-in off on a non-loopback address.

## 6. Start it

The bundled `compose.yaml` also mounts `./vault` for issue notes. If you do not use vault notes yet, create the directory anyway so the mount works:

```sh
mkdir -p vault && sudo chown 65532:65532 vault
docker compose up -d
docker compose logs -f panopticon
```

A healthy start logs `state loaded`, then `listening`. With MQTT configured, server-status hosts appear within a minute.

With no administrator yet, the log also holds a setup token (`no administrator: open /auth/setup and enter setup token ...`). Open `http://127.0.0.1:8080`, paste the token on the first-run page and create the administrator. When the config declares an environment user, there is no setup page: sign in with that user. Continue with [First sign-in](../first-sign-in/).

## Put it behind a reverse proxy

Panopticon serves plain HTTP. To reach it from other machines, keep `PANOPTICON_BIND` on a private address and put a TLS reverse proxy in front of it, reachable from your LAN or VPN only. Set `public_url` to the proxy address (for example `https://panopticon.example.com`) so links in messages and notes point to it. Set `auth.trusted_proxies` to the proxy's address, or every client looks like the proxy and shares one failure limit. No authentication is needed at the proxy: Panopticon signs people in itself.
