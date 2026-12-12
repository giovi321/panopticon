# Reference runners

Three POSIX sh runners for [runner contract v1](../../docs/runner-contract.md). Each reads the request on stdin, writes the prompt to a temporary file, calls its CLI headless with the model hint and the deadline, and prints the reply line.

| Runner | CLI | Status |
|---|---|---|
| `claude-code.sh` | Claude Code (`claude`) | tested |
| `codex.sh` | Codex CLI (`codex`) | conformance check only |
| `gemini.sh` | Gemini CLI (`gemini`) | conformance check only |

"Conformance check only" means the runner passes `panopticon runner-test` and the repository's tests with a stand-in CLI. It has not been run against a real issue, and the CLI flags it uses may differ between CLI versions. Run `panopticon runner-test` after installing it and read one real reply before relying on it.

Codex CLI and Gemini CLI report no cost, so their targets count runs only and a daily cost cap cannot be enforced for them. A triage through `codex.sh` runs in Codex's read-only sandbox; `codex.sh` cannot run a review without tools, so give it to the triage task only.

## Requirements on the runner host

- `sh`, `jq`, and coreutils `timeout`
- the CLI installed and logged in as the user that runs the runner
- a user for Panopticon, here `triage`, with no password

## Set up

1. Create the user and put the runner where the user cannot edit it:

   ```
   sudo useradd --create-home --shell /bin/sh triage
   sudo install -m 0755 claude-code.sh /usr/local/bin/panopticon-runner
   ```

2. Log the CLI in as `triage` (`sudo -u triage -i`, then the CLI's own login). A long-lived token for the CLI works as well; keep it in a file only `triage` can read and export it in the runner's environment, not in the shell profile.

3. Add the public key of the target to `/home/triage/.ssh/authorized_keys`, on one line. The forced command makes the requested command a hint; `restrict` turns off port forwarding, agent forwarding, a terminal and X11:

   ```
   command="/usr/local/bin/panopticon-runner",restrict ssh-ed25519 AAAA... panopticon
   ```

   The target's `command` setting can stay empty; Panopticon sends the session id as the command and the forced command ignores it.

4. Check the runner from the machine that runs Panopticon:

   ```
   panopticon runner-test -host host1 -user triage -key ./key
   ```

   The command exits 0 when the probe and the fixture triage reply conform.

To run a different CLI path, set `RUNNER_CLI` in the environment of the forced command, for example `command="env RUNNER_CLI=/opt/agent/bin/claude /usr/local/bin/panopticon-runner",restrict ...`.

## Write your own

Any program that follows the contract works: read one JSON object on stdin, print one JSON object as the last line of stdout. Start from one of these scripts and replace the CLI call at its end.
