---
title: Vault sync
description: Keep a two-way copy of your notes folder on the Panopticon host with nextcloudcmd.
---

Panopticon writes issue notes into a local folder and reads your replies from it. For the notes to reach your editor, and your replies to reach Panopticon, that folder has to be a two-way copy of your vault. This page shows one way to do it with `nextcloudcmd`, the Nextcloud desktop client's command-line sync tool, when the vault lives in Nextcloud. Any two-way sync tool works if it writes files the container can read and write.

## Why a two-way WebDAV copy

- Panopticon writes notes, so a read-only copy is not enough
- `nextcloudcmd` is a WebDAV client: it needs a Nextcloud account, not your vault's encryption key, if you use one. A sync that needs the vault key on the monitoring host would unlock every note there
- A dedicated Nextcloud user limited to one shared folder keeps the rest of your files away from the monitoring host

## Set up

### 1. A dedicated Nextcloud user

Create a Nextcloud user, for example `panopticon`, and share with it only the folder that holds your issue notes (and, for future triage, your docs), with edit rights. Do not use an app password of your main account: it would open every file of that account.

### 2. Install nextcloudcmd

On Debian or Ubuntu:

```sh
sudo apt install nextcloud-desktop-cmd
```

### 3. Credentials

The examples use `/opt/panopticon` as the install directory, the folder that holds `compose.yaml`.

Store the user's app password in a `.netrc` file readable only by the user that runs the sync:

```
machine cloud.example.com
login panopticon
password app-password-here
```

```sh
chmod 600 /opt/panopticon/sync-home/.netrc
```

### 4. A sync service and timer

`/etc/systemd/system/panopticon-vault-sync.service`:

```ini
[Unit]
Description=Two-way sync of the notes folder for Panopticon
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
Environment=HOME=/opt/panopticon/sync-home
ExecStart=/usr/bin/nextcloudcmd -n --non-interactive --path /Notes /opt/panopticon/vault https://cloud.example.com
ExecStartPost=/usr/bin/chown -R 65532:65532 /opt/panopticon/vault
```

`/etc/systemd/system/panopticon-vault-sync.timer`:

```ini
[Unit]
Description=Run the Panopticon vault sync every 2 minutes

[Timer]
OnBootSec=1min
OnUnitActiveSec=2min

[Install]
WantedBy=timers.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now panopticon-vault-sync.timer
```

`-n` reads the `.netrc` in `$HOME`. `--path` is the remote folder to sync; adjust it to the folder you shared. The `chown` keeps the files writable by the container's uid.

### 5. Mount it into the container

`compose.yaml` mounts `./vault` at `/vault`. Point `vault.issues_dir` at the issues folder inside it:

```yaml
vault:
  issues_dir: /vault/Issues
```

## Check it

- `GET /api/health` shows `"vault": "ok"`
- `POST /api/channels/vault/test` answers `{"ok": true}`
- Add `snooze 1h` under `## Thread` of a tracked note in your editor. Within the sync interval plus `vault.poll_every`, Panopticon answers with an `applied:` line

## Things to know

- **Freshness.** A reply takes up to the sync interval plus `poll_every` to apply, and Panopticon's lines take up to the sync interval to reach your editor. Measure it once set up
- **Editor conflicts.** Some editors overwrite a file changed on disk while it is open. Panopticon only appends, re-reads before each write, and writes a lost line again on the next read
- **Lock and temporary files** end in `~`. Exclude them from sync if your tool does not already
