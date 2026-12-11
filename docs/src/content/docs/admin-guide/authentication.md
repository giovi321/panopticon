---
title: Authentication
description: Basic auth, OIDC with authentik as the example, sessions, and which endpoints stay open.
---

Panopticon signs people in itself. No authentication is needed at the reverse proxy. Two methods exist, and both can be on at once:

| Method | For | How |
|---|---|---|
| Basic | Scripts, and a way in when the identity provider is down | `Authorization: Basic`, checked against bcrypt hashes on every request |
| OIDC | The browser | Authorization code flow with PKCE, then a signed session cookie |

With both on, the browser is sent to the identity provider and scripts keep using basic auth.

## What stays open

| Path | Why |
|---|---|
| `GET /api/health` | An external watchdog reads it |
| `POST /api/ingest` | Checks its own per-sender bearer tokens |
| `/auth/login`, `/auth/callback`, `/auth/logout` | The OIDC flow |

Everything else answers `401` without credentials. A browser request for a page is redirected to `/auth/login` when OIDC is on, or gets a basic auth prompt when only basic auth is on.

## Basic auth

1. Hash a password of at least 12 characters:

   ```sh
   docker run --rm -i panopticon:latest hash-password
   ```

2. Put the hash in `.env`, in single quotes:

   ```sh
   PANOPTICON_HASH_ADMIN='$2a$12$...'
   ```

3. Name the variable in the config:

   ```yaml
   auth:
     basic:
       users:
         - name: admin
           password_hash_env: PANOPTICON_HASH_ADMIN
   ```

A wrong user name costs the same time as a wrong password, so names cannot be probed. Failed attempts are logged with the user name and remote address. There is no lockout or rate limit, so keep the service off the public internet.

## OIDC with authentik

Any OIDC provider works. These steps use authentik.

### In authentik

1. **Applications > Providers > Create > OAuth2/OpenID Provider**
   - Name: `panopticon`
   - Client type: Confidential
   - Redirect URI: `https://panopticon.example.com/auth/callback` (strict)
   - Scopes: keep the default `openid`, `profile` and `email` mappings. authentik's `profile` mapping carries the `groups` claim
2. Note the client id and client secret
3. **Applications > Applications > Create**, name `panopticon`, slug `panopticon`, provider `panopticon`
4. Create a group, for example `monitoring-users`, and add the people who may sign in. Optionally bind the group to the application under **Policy / Group / User Bindings** so authentik also refuses others

The issuer URL is `https://auth.example.com/application/o/panopticon/`, with the application slug and a trailing slash.

### In Panopticon

`.env`:

```sh
PANOPTICON_OIDC_SECRET=client-secret-from-authentik
PANOPTICON_SESSION_KEY=output-of-openssl-rand-base64-48
```

`panopticon.yaml`:

```yaml
public_url: https://panopticon.example.com

auth:
  session_key_env: PANOPTICON_SESSION_KEY
  session_ttl: 12h
  basic:
    users:
      - name: admin
        password_hash_env: PANOPTICON_HASH_ADMIN
  oidc:
    issuer: https://auth.example.com/application/o/panopticon/
    client_id: panopticon
    client_secret_env: PANOPTICON_OIDC_SECRET
    redirect_url: https://panopticon.example.com/auth/callback
    allowed_groups: [monitoring-users]
```

Restart the container. The log line `listening` shows `auth=basic+oidc`.

### How a sign-in works

1. The browser asks for a page without a session and is redirected to `/auth/login?next=<page>`
2. Panopticon sends it to the provider with a PKCE challenge, a state value and a nonce, kept in a short-lived cookie
3. The provider sends it back to `/auth/callback`. Panopticon checks the state, exchanges the code, verifies the ID token and its nonce, and reads `preferred_username`, `email` and `groups`
4. When `allowed_groups` is set and none of the user's groups is in it, the answer is `403`
5. Otherwise Panopticon sets the session cookie `panopticon_session`, signed with the session key, valid for `session_ttl`, and redirects to the page

Cookies are `HttpOnly` and `SameSite=Lax`, and `Secure` when the redirect URL is `https`. `/auth/logout` clears the session.

The provider is contacted lazily, so Panopticon starts even when the provider is down; basic auth is the way in until it is back.

## No auth

`auth.mode: none` switches auth off. Panopticon refuses it unless the listen address is loopback (`127.0.0.1`, `::1` or `localhost`). Running without `-config` uses this mode on `127.0.0.1:8080`, which is meant for local development and `-demo`.

## Who am I

`GET /api/me` returns the signed-in user, the method (`basic`, `oidc` or `none`) and, for OIDC, the groups.
