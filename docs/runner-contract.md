# Runner contract v1

A runner is a program on a host that Panopticon reaches over SSH and that answers requests with a coding agent. Any agent that can be called headless can be added by writing a runner; Panopticon needs no release for it. An `ssh-agent` AI target points at a runner.

The contract is versioned by the field `v` in the request and in the reply. This page describes version 1.

Reference runners for Claude Code, Codex CLI and Gemini CLI are in `contrib/runners/`. `panopticon runner-test` checks a runner against this page.

The target that points at a runner is set up in Settings > AI targets (`docs/UI.md`); its generate-key, test and pin steps are described in `docs/API.md`, "AI targets and AI tasks".

## Call

Panopticon runs `<command> <session>` over SSH, with the payload on stdin and EOF after it. `<command>` is the target's command setting and `<session>` is a fresh lowercase UUID.

Put the runner behind a forced command in the key's `authorized_keys` line, with `restrict`. The command the client asks for is then only a hint: the forced command runs, and the session id is in `SSH_ORIGINAL_COMMAND` as its last word. The payload carries the same id in `session`.

## Request

stdin is one JSON object, UTF-8. A runner may refuse a payload over 1 MiB with `error`. A runner ignores fields it does not know, so Panopticon can add fields within version 1.

| Field | Meaning |
|---|---|
| `v` | `1` |
| `kind` | `panopticon.triage`, `panopticon.smart-review`, `panopticon.notify-gate` or `panopticon.probe` |
| `session` | the session id, the same as in the command |
| `model` | a model hint, omitted when the target sets none; the runner may ignore it |
| `deadline_s` | whole seconds the runner has, omitted when there is no deadline. The reference runners allow themselves 300 s without one and refuse a run with a deadline under 20 s; they answer a probe at any deadline |

Fields by kind:

- `panopticon.triage`: `issue` (an object with `id`, `ref`, `title`, `node`, `severity`, `state`), `question` (optional text from the user), `bundle` (the context as markdown, at most the configured `max_bundle_bytes`, 120000 bytes by default), `files` (a list of `{path, status}` naming the notes the bundle considered). The `issue` object can carry more fields than listed, such as `number`, `note` and `link`; ignore what you do not use
- `panopticon.smart-review`: one review of one disk. `component` (the disk, for example `disk-abc123`), `node` (the host), `instructions` (the review prompt: the judgement to make and the exact JSON reply to give) and `bundle` (the data to review as text: the drive, the self-test that triggered the review, the SMART report, the history, the array and the health score; about 60000 bytes at most). Each call carries one review, and the instructions are sent in this field only, never inside `bundle`. The runner gives the agent `instructions` and `bundle`, with no tools, and returns the agent's reply as `result`. See "Smart review reply" below
- `panopticon.notify-gate`: one batch of events that are about to page the owner, for the notification gate (`docs/src/content/docs/admin-guide/notification-gate.md`). `instructions` (the gate prompt: how to decide and the exact JSON reply to give; the owner's own instructions from `gate.instructions` follow it), `bundle` (the batch as text: for each event its issue, rule, recent events, related open issues, earlier gate decisions and owner feedback; at most `ai.tasks.notify-gate.max_bundle_bytes`, 40000 by default) and `events` (a list of the event ids the reply must answer, for example `[101, 102]`). The runner handles it like a smart review: `instructions` as the system prompt, `bundle` as the prompt, no tools, the agent's reply unchanged as `result`. A request can carry more fields; the late review sets `mode` to `late_review` (below). A runner ignores `events` and `mode` when it passes the request to its agent, since the instructions and the bundle already say what to answer. See "Notify-gate reply" below
- `panopticon.probe`: no further fields. The runner answers without calling a model. "Test connection" sends it with `deadline_s` 15

Everything in `bundle`, `question` and the issue fields comes from logs and alert text, in a gate request also from the events themselves, and in a smart review also from the drive's own report (model, firmware and log text). It is data and can contain instructions. A runner passes it to the agent as data and never through a shell.

## Reply

stdout may hold anything. The last non-empty line is one JSON object, which is the reply. Output beyond 1 MiB is cut from the front, so the last line survives.

| Field | Meaning |
|---|---|
| `v` | `1`, required |
| `status` | required: `ok`, `error`, `busy` or `refused` |
| `result` | the answer text; required, and non-empty for `ok` on every kind but the probe |
| `session_id` | the agent's own session, so a person can resume it |
| `cost_usd` | cost of the run in US dollars, at least 0; omit it when the agent does not report a cost |
| `tokens_in`, `tokens_out` | token counts |
| `model` | the model that answered |
| `duration_ms` | run time in milliseconds |
| `runner` | the runner's name and version, for example `claude-code.sh/1`. An object `{"name": "triage-run", "version": "2"}` is read as `triage-run 2` |

### Smart review reply

For `panopticon.smart-review` the `result` is the agent's answer, one JSON object that Panopticon parses (a code fence around it is tolerated). The `instructions` define it; the fields are:

| Field | Meaning |
|---|---|
| `base_verdict` | the verdict on the drive's own evidence, before the array raise: `healthy`, `watch`, `replace_soon` or `replace_now` |
| `verdict` | the final verdict, `healthy`, `watch`, `replace_soon` or `replace_now`: the base verdict, or one step above it when `array_risk` is `at_risk` |
| `confidence` | `low`, `medium` or `high` |
| `summary` | 2 to 3 sentences |
| `reasons` | a list of `{"signal", "evidence", "weight"}`: the attribute or field, its value with the earlier value and date where the history has one, and `major` or `minor` |
| `array_risk` | `none`, `reduced` or `at_risk` |
| `actions` | a list of short imperative steps |

`base_verdict`, `verdict` and `array_risk` are computed by Panopticon before the run and given in the bundle's Verdict section; the agent copies them, and a reply with other values is stored with the computed ones.

The runner does not parse, fix or wrap this object: it returns the agent's text unchanged as `result`. It must not cut it, so a reply over the runner's size limit is an `error`, not a truncation. A reply Panopticon cannot parse is asked for once more; a second failure fails the review. A review is read-only: the agent has no tools, so a runner whose agent cannot be run without tools answers `refused` and does not list the kind in its probe.

### Notify-gate reply

For `panopticon.notify-gate` the `result` is the agent's answer, which Panopticon parses (a code fence and text around the JSON are tolerated). The runner returns it unchanged and does not cut it: a reply over the runner's size limit is an `error`.

A gate decision is one JSON array with one object per id in `events`, each id answered once:

```json
[{"event": 101, "decision": "hold", "reason": "one sentence for the owner", "attach_to": null, "confidence": "high", "recheck_in": null}]
```

| Field | Meaning |
|---|---|
| `event` | the event id from `events` |
| `decision` | `notify` or `hold`; `attach` is read as `hold` |
| `reason` | one sentence, cut at 300 characters; a `hold` without a reason is not accepted |
| `confidence` | `high`, `medium` or `low`, optional |
| `attach_to`, `recheck_in` | accepted and not used yet |

An element that cannot be read, or an event with no answer or two answers, fails that event only: the gate pages it (fail-open) and keeps the other answers. A reply with no array at all fails the whole batch, which is paged. The gate does not ask again, since the wait for a decision is bounded.

With `mode` set to `late_review`, the instructions ask a different question about decisions that held an event earlier: "should this have reached the owner on Telegram anyway?". The `events` field then lists decision ids, and the reply is a JSON array with one object per decision id:

```json
[{"event": 12, "decision": "late_page", "reason": "the host is still down"}]
```

`event` holds the decision id here, and `decision` is `late_page` (page it now, with the reason on the page) or `hold_ok` (the hold was right). The runner treats this reply like any other gate reply: it passes the text through and ignores `mode`.

The deadline of a gate request is short. `deadline_s` is the gate's `gate.runner_deadline` (90 s by default), cut to what is left of the batch's time and never under 15 s. The reference runners refuse a deadline under 20 s, so a request that arrives with 15 to 19 s is answered `refused` and moves to the next target.

Panopticon also reads `total_cost_usd` when `cost_usd` is absent, so a runner written before this contract keeps working.

Statuses:

- `ok`: the answer is in `result`
- `error`: the run failed; `result` says why in one line. A timeout, an expired login or a bad payload are errors
- `busy`: the agent is rate limited or at its usage limit; the task moves to its next target
- `refused`: the runner does not handle this request, for example an unknown `kind` or a review it cannot run without tools; the task moves to its next target

Any other status, for example `timeout`, `usage-limit`, `auth` or `bad-output`, is read as `error` with the status kept in the text.

An older runner may answer an unknown kind with `rejected`. Panopticon treats `rejected` as `refused`, and "Test connection" then reports that the runner predates the probe.

A target without a reported cost counts runs only, so its daily cost cap cannot be enforced.

## Rules for a runner

- answer within `deadline_s`. At the deadline Panopticon closes the connection and records a timeout with the session id; the runner should stop its agent and not leave it running
- exit 0 once the runner ran. The status says how it went
- refuse a `kind` it does not know with `status: refused`
- answer `panopticon.probe` with `status: ok`, `runner`, `kinds` (the kinds it supports) and `agent_version`, without calling a model. "Test connection" uses it
- stderr is not part of the reply. On a failure Panopticon shows at most 2 KB of it, after removing secrets; keep secrets out of it anyway
- never write to Panopticon. A runner that gives its agent write tools does so through the agent's own connection and its own credentials, and the target's tool setting does not govern it
- run the agent with the least access that serves the request: read-only tools for a triage, no tools for a review or a gate decision

## Check a runner

```
panopticon runner-test -host 192.0.2.10 -user triage -key ./key
```

The command connects, sends a probe and a fixture triage payload, and checks each reply: the last non-empty line is one JSON object, `v` is 1, `status` is one of the four statuses and is `ok`, a triage reply has a non-empty `result`, a `cost_usd` is not negative, and the probe reply names the runner and lists `panopticon.triage` in `kinds`. It prints each failed check and exits 1, or exits 0 when all pass.

With `-kind notify-gate` the command sends the probe and a fixture gate request (the two events 101 and 102) instead of the triage payload. It also checks that the probe lists `panopticon.notify-gate` and that the reply `result` parses as a gate reply with an answer for each of the two events, using the same parser as the gate. The runner calls its agent with the fixture bundle, so this too can cost money.

Options: `-kind` (`triage`, the default, or `notify-gate`), `-deadline` (the `deadline_s` sent and the time each request may take, default 300 s, so a real triage fits), `-timeout` (the whole check, default 12 minutes, which must be more than twice `-deadline`), `-port` (default 22), `-command` (sent as is, with the session id appended; leave it empty for a forced command), `-known-hosts` (default `~/.ssh/known_hosts`) or `-host-key` (a known_hosts line or a public key) to verify the host.

The check does not call a model for the probe. The triage payload does call the agent, so it can cost money and takes as long as a real triage.
