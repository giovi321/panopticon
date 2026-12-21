# Reference runners

Three POSIX sh runners for [runner contract v1](../../docs/runner-contract.md). Each reads the request on stdin, writes the prompt to a temporary file, calls its CLI headless with the model hint and the deadline, and prints the reply line.

| Runner | CLI | Status |
|---|---|---|
| `claude-code.sh` | Claude Code (`claude`) | tested with a stand-in CLI; its flags and output fields follow a Claude Code runner in daily use |
| `codex.sh` | Codex CLI (`codex`) | conformance check only |
| `gemini.sh` | Gemini CLI (`gemini`) | conformance check only |

A triage reply over 100000 bytes is cut and ends with a marker; a review reply over that size is answered with `error`, because it must not be cut.

`claude-code.sh` itself has not run against the real CLI yet; run `panopticon runner-test` after installing it and read one real reply.

"Conformance check only" means the runner passes `panopticon runner-test` and the repository's tests with a stand-in CLI. The CLI flags and output fields `codex.sh` and `gemini.sh` use were written from the CLIs' documentation and have never been run against a real Codex CLI or Gemini CLI. Check them against `codex exec --help` and `gemini --help` for the installed version before use. For Gemini CLI, `-p` is deprecated in newer releases in favour of a positional prompt, and `--output-format json` needs a release from mid-2025 on.

Codex CLI and Gemini CLI report no cost, so their targets count runs only and a daily cost cap cannot be enforced for them. Both can still read files in headless mode, so `codex.sh` and `gemini.sh` answer a smart review with `refused` and do not list it in the probe; give them the triage task only. `claude-code.sh` runs a review with no tools.

The notification gate's kind `panopticon.notify-gate` is handled like a review: `claude-code.sh` runs it with no tools and lists it in the probe; `codex.sh` and `gemini.sh` answer it with `refused` and do not list it. Check it with `panopticon runner-test -kind notify-gate`.

## Requirements on the runner host

- `sh`, `jq`, and coreutils `timeout`
- the CLI installed and logged in as the user that runs the runner
- a user for Panopticon, here `triage`, with no password. The agent can read every file that user can read, including the CLI's own login or token file, and bundle text can carry instructions: keep nothing else secret readable by that user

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
