---
title: Authentication
description: The sign-in page, local accounts, roles, lockouts, sessions, OIDC with authentik as the example, the command line, and which endpoints stay open.
---

Panopticon signs people in itself. No authentication is needed at the reverse proxy. It offers four modes, set by `auth.mode` (environment `PANOPTICON_AUTH_MODE`, or Settings > Sign-in):

| Mode | Who signs in | How |
|---|---|---|
| `local` | People with a Panopticon account | A username and password on the sign-in page |
| `oidc` | People known to an identity provider | Authorization code flow with PKCE |
| `both` | Either | The sign-in page offers the form and a "Sign in with ..." button |
| `none` | Nobody: sign-in is off | Allowed only on a loopback listen address |

Without `PANOPTICON_AUTH_MODE` in the environment and without a mode stored in the database, the mode is `local`. Only `PANOPTICON_AUTH_MODE=none` switches sign-in off. Demo mode (`-demo`) keeps it off.

Whatever the mode, scripts can send HTTP basic credentials of a break-glass user (below) or a bearer token where one is accepted: MCP tokens on `/mcp`, and ingest sender tokens on the maintenance switch, `/metrics` and the integration push.

## What stays open

| Path | Why |
|---|---|
| `GET /api/health` | An external watchdog reads it |
| `POST /api/ingest` | Checks its own per-sender bearer tokens |
| `/auth/sign-in`, `/auth/setup`, `/auth/change-password`, `/auth/login`, `/auth/callback`, `/auth/logout` | The sign-in pages and the OIDC flow |

Everything else answers `401` without credentials. A browser request for a page is redirected to the sign-in page, or straight to the provider in mode `oidc`.

## The sign-in page

The sign-in page is served by Panopticon itself, loads nothing from another site and works with JavaScript off. It asks for a username and a password. In mode `both` it also shows the provider button. In mode `oidc` the browser goes straight to the provider; open `/auth/sign-in?local=1` to get the form instead, which is how an environment user signs in while the provider is down.

Every failure gives the same message, "Wrong username or password", after the same time, whether the name is unknown, the account is disabled or locked, or the password is wrong. A page served over plain HTTP from a non-loopback address warns that the password crosses the network in clear.

## First run

With sign-in on, and no administrator, no break-glass user and no provider configured, the sign-in page sends you to `/auth/setup`. At start Panopticon writes one log line:

```
no administrator: open /auth/setup and enter setup token <token>
```

Open the setup page, paste the token, choose a username and a password and press "Create administrator". The token is random, lives in memory, works once and expires after an hour; restart Panopticon to get a new one. Do not paste it anywhere else.

When an OIDC provider or a break-glass user is set, setup does not open. Create the first local administrator with the command line instead:

```sh
docker compose exec panopticon panopticon user add alex --admin
```

## Local accounts

Accounts live in the database and are managed in Settings > Accounts (administrators only) or with the command line.

- A password has 12 to 256 characters, is not the username and is not on the embedded list of about 10,000 common passwords
- Passwords are stored as argon2id hashes (64 MiB, 3 passes, 4 lanes); at most two checks run at once. A hash with older parameters, and any bcrypt hash, is upgraded at the next successful sign-in
- "Add user" takes a username, a role and a password, typed or generated. A generated password has 20 characters, is shown once and must be changed at the first sign-in
- Reset password makes a new generated password, shown once, and ends the person's sessions
- Disable, enable, unlock, sign out everywhere and delete are on the row menu. Delete keeps the audit rows
- Usernames are matched without regard to case

### Roles

| Role | Can |
|---|---|
| `admin` | Everything |
| `viewer` | Read every screen that is not an administrator screen (status, map, issues, rules, maintenance, channels, storage, dashboards, history); change their own password, end their own sessions and save their own table preferences. No snooze, ignore or ask-the-agent, no edits, no dry runs or tests, no export, no sign-in or account settings, no secrets |

Break-glass users are administrators.

### Lockouts

- Five wrong passwords within 15 minutes lock the account for 15 minutes. Each further failure adds 15 minutes, up to one hour from now
- Twenty failures within 15 minutes from one address block that address for 15 minutes. A blocked address gets `429` at once, without a password check
- Break-glass users are never locked. They are the way back in
- Unlock a person in Settings > Accounts, with `panopticon user enable <name>` or with `panopticon user passwd <name>`

Behind a reverse proxy every request arrives from the proxy's address, so without `auth.trusted_proxies` twenty failures by anyone block everyone for 15 minutes. Panopticon believes `X-Forwarded-For` and `X-Forwarded-Proto` only from the addresses in `auth.trusted_proxies` (a list of addresses and networks, empty by default). Set it to the proxy's address in Settings > Sign-in (`192.0.2.10`, for example).

Settings shows a warning to administrators when forwarded headers arrive from one address and the list is empty.

### Sessions

Signing in creates a server-side session. The cookie `panopticon_session` (`__Host-panopticon_session` when `Secure`) holds a random 32-byte id; only its SHA-256 is stored. It is `HttpOnly` and `SameSite=Lax`. It is `Secure`, with the `__Host-` name, only when the request shows TLS: the connection is HTTPS, or `X-Forwarded-Proto` says `https`. A request over plain HTTP gets the plain cookie, whatever the OIDC redirect URL is, so the break-glass sign-in at a LAN address keeps working.

| Key | Default | Meaning |
|---|---|---|
| `auth.session_ttl` | `12h` | A session ends after this long without use. A provider session also ends this long after sign-in, used or not |
| `auth.session_max` | `720h` (30 days) | A session ends this long after sign-in, used or not |

A person sees and ends their own sessions in Settings > Your account, and can sign out everywhere. Changing your own password ends your other sessions. A sign-in that started before a password change or reset never leaves a session behind it. Wrong current passwords on the change form count toward the account lock like wrong sign-in passwords. Disabling, demoting or deleting a person, and resetting their password, ends all their sessions.

A session belongs to a name and a sign-in method together. A provider user may carry the name of a break-glass user (probably the same person), but the two never share sessions: neither lists, ends or acts through the other's, and an action on one account (disable, delete, reset, sign out everywhere) leaves the other's sessions alone. A session whose method the current mode refuses (a provider session in mode `local`, a form session in mode `oidc`) is rejected at once, whatever ended or did not end it when the mode changed. Provider sessions also end when the issuer, the client id, `allowed_groups` or `admin_groups` change, whether saved in Settings or changed in the environment before a start. A provider session also ends `auth.session_ttl` (12 h) after sign-in, used or not, and the person signs in at the provider again, which reads the groups again; a person removed from a group at the provider keeps access for that long at most. Rotating the hash of a break-glass user in the environment ends that user's sessions at the next start. Changing the client secret, the redirect URL or the button label does not end them. Ended sessions are deleted after `storage.retention.sessions_days` (7), sign-in events after `storage.retention.auth_events_days` (365).

Earlier versions signed the cookie with `PANOPTICON_SESSION_KEY`. That variable and `auth.session_key_env` are ignored now, with one log line, and people sign in once more after the upgrade.

## Break-glass users

A break-glass user is set by one environment variable: `PANOPTICON_BASIC_USER_<NAME>=<hash>`. The user name is `<NAME>` lower-cased, so `PANOPTICON_BASIC_USER_ADMIN1` is the user `admin1`. The hash is an argon2id hash from `panopticon hash-password`; a bcrypt hash (`$2a$`, `$2b$` or `$2y$`) is still accepted, so a hash made by an earlier version keeps working.

Break-glass users are administrators, are never locked, cannot be edited on screen (their row says "Change it in the environment") and work for scripts with HTTP basic, which counts failures per address and writes them to the sign-in events (below). They also sign in at the form in every mode, so they are the way in when the provider is down or every local account is lost. Keep at least one.

```sh
docker run --rm -i ghcr.io/giovi321/panopticon:main hash-password
```

Put the hash in `.env` in single quotes, or Compose expands the `$` signs: `PANOPTICON_BASIC_USER_ADMIN1='$argon2id$v=19$m=65536,t=3,p=4$...'`. The name cannot hold a colon. A user name that a break-glass user holds cannot be created as a local account.

A variable whose suffix is not a valid name, or whose value is not an argon2id or bcrypt hash, stops the start with a log line naming the variable. The value is never logged.

Earlier versions listed these users under `auth.basic.users` in `panopticon.yaml`, each naming a variable with a hash. The one-time import logs, per entry, the new variable to set (see [Upgrades](../upgrades/#the-config-file-is-gone)); it does not copy hashes.

Database accounts do not work with HTTP basic. A script uses a break-glass user, or a bearer token where the route accepts one.

HTTP basic is rate limited like the form. A failed attempt counts against the client address and writes a sign-in event; twenty failures within 15 minutes block the address for 15 minutes, and a blocked address gets `401` without a password check, even with the right password. An environment user is never locked, so another address still works, and a successful request does not count. A `401` carries `WWW-Authenticate: Basic` for scripts only: a request that a browser marks with `Sec-Fetch-Site` or `Sec-Fetch-Mode` gets no challenge, so the browser's own password prompt does not open over the console when a session ends.

## Sign-in settings

Settings > Sign-in (administrators only) shows the mode, the provider values, `session_ttl`, `session_max` and `trusted_proxies`, each with its source. Precedence, highest first: the environment, the database, the default. A value set by the environment is read only on screen.

| Key | Fixed environment variable |
|---|---|
| `auth.mode` | `PANOPTICON_AUTH_MODE` |
| `auth.oidc.issuer` | `PANOPTICON_OIDC_ISSUER` |
| `auth.oidc.client_id` | `PANOPTICON_OIDC_CLIENT_ID` |
| `auth.oidc.client_secret_env` | `PANOPTICON_OIDC_CLIENT_SECRET`, or a secret stored sealed in Settings |

The client secret is stored sealed in the database when `PANOPTICON_SECRETS_KEY` is set; the settings screen then says "Secrets are encrypted with PANOPTICON_SECRETS_KEY". Without that key the field offers a variable only. Setting a key is recommended for every install (`openssl rand -hex 32`); back it up from Settings > Data and retention.

Switching between `local`, `oidc` and `both` takes effect at once. Switching sign-in on or off (`none` against the others) is read at start: set `PANOPTICON_AUTH_MODE` in the environment and restart.

A save that changes the mode or the provider asks for your current password. An OIDC administrator is asked to sign in again at the provider when the last sign-in is more than 15 minutes old. The API takes the password in the header `X-Current-Password`; a reverse proxy must not log it.

### Switching safely

The page refuses a change that could lock everyone out:

- Switching to `oidc` or `both`, or changing the provider values, needs a passed "Test sign-in" for those exact values. The test opens the provider in a new tab, signs you in there without creating a session, and shows your username, groups, whether `allowed_groups` lets you in and the role you would get. A test by another administrator does not count. When you signed in through the provider yourself, the test must be your own sign-in and must give you the administrator role
- Switching to `oidc` or `local` needs a break-glass user or an enabled administrator with a password. For `oidc` that is the way back when the provider is down; an administrator who signs in through the provider does not count
- The last administrator who can sign in under the current mode cannot be disabled, deleted or demoted
- Switching to `local` ends OIDC sessions, and switching to `oidc` ends local ones. Break-glass sessions stay

If the provider is down and nobody can sign in with it, use a break-glass user at `/auth/sign-in?local=1`, or on the server:

```sh
docker compose exec panopticon panopticon auth mode local
```

It stores `auth.mode: local`, ends provider sessions, and a running Panopticon applies it within 5 seconds. A mode set in the environment still wins; the command says so. A Settings page that was open before the command and saves within a second of it can write the old mode back.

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

Either fill in Settings > Sign-in and run the test, or set the provider in the environment. `.env`:

```sh
PANOPTICON_AUTH_MODE=both
PANOPTICON_OIDC_ISSUER=https://auth.example.com/application/o/panopticon/
PANOPTICON_OIDC_CLIENT_ID=panopticon
PANOPTICON_OIDC_CLIENT_SECRET=client-secret-from-authentik
```

The redirect URL (`https://panopticon.example.com/auth/callback`), the button label (`authentik`), `allowed_groups` (`monitoring-users`), `admin_groups` (`monitoring-admins`) and `trusted_proxies` (the reverse proxy's address) are saved in Settings > Sign-in, and `public_url` in Settings > General. Keep a break-glass user (`PANOPTICON_BASIC_USER_<NAME>`) in `.env`.

Restart the container. The `listening` log line names the methods.

### Roles from groups

When `allowed_groups` is set and none of the person's groups is in it, the answer is `403`. Everyone who passes is an administrator, unless `admin_groups` is set: then only members of those groups are administrators and the others are viewers. The role is read again from the groups at every sign-in, so changing it on screen for an OIDC person lasts only until their next sign-in. A provider user whose name matches a local account (any case) is refused.

### How a sign-in works

1. The browser asks for a page without a session and is sent to `/auth/login?next=<page>`
2. Panopticon sends it to the provider with a PKCE challenge, a state value and a nonce; the whole flow (state, nonce, PKCE verifier and the page to return to) is kept in a sealed browser-session cookie, and the server stores nothing
3. The provider sends it back to `/auth/callback`. Panopticon checks the state against the cookie, exchanges the code, verifies the ID token and its nonce, and reads `preferred_username`, `email` and `groups`. A restart in the middle of a flow does not matter, and Panopticon sets no time limit: the identity provider's login and authorization-code lifetimes decide how long a sign-in may take. When the cookie is missing, altered or belongs to another sign-in (a second tab started its own), the callback starts one new sign-in on its own; a second failure in a row shows "Sign-in could not be completed, start again"
4. Panopticon creates the session and redirects to the page

`GET /auth/logout` shows a one-button page and does not sign out, so a link on another site cannot end a session. The button posts to `/auth/logout`, which ends the session and clears the cookie.

The provider is contacted lazily, so Panopticon starts even when the provider is down.

## Cross-site requests

Every mutating request is checked: one that a browser marks as cross-site (`Sec-Fetch-Site`, or an `Origin` that does not match the host or `public_url`) gets `403`. A request with neither header, such as a script with basic auth, passes. A request with a body under `/api/` must send `Content-Type: application/json`, else `415`. Requests without a body, bearer-authenticated requests, the ingest webhook, the integration push and the YAML import are exempt from that rule.

## The command line

The commands open the database named by `PANOPTICON_DATABASE` (default `panopticon.db`), or by `-database <path>`, so run them where that variable and the data folder are, for example with `docker compose exec panopticon`. A running Panopticon sees the change at once. Every change is written to the sign-in events with the actor `cli`.

| Command | Does |
|---|---|
| `panopticon user add <name> [--admin\|--viewer]` | Creates a local account; the password is read from standard input, or prompted |
| `panopticon user passwd <name>` | Sets a new password, clears the failure count and lock, ends the person's sessions |
| `panopticon user enable <name>` | Enables the account and clears a lock |
| `panopticon user disable <name>` | Disables the account and ends its sessions |
| `panopticon user list` | Lists accounts with role, source, state and last sign-in |
| `panopticon auth mode local` | Reopens the sign-in form, as above |

## No auth

`PANOPTICON_AUTH_MODE=none` switches sign-in off. Panopticon refuses it unless the listen address is loopback (`127.0.0.1`, `::1` or `localhost`). Set `PANOPTICON_AUTH_MODE=none` for it; only the environment switches sign-in off. It is meant for local development and `-demo`. The secrets key export is not offered without sign-in.

## Who am I

`GET /api/me` returns the signed-in user, the method, the role, the mode and, for OIDC, the groups. See the [API reference](https://github.com/giovi321/panopticon/blob/main/docs/API.md#session-and-sign-in).
