# The MCP service

`cmd/outpost-mcp` lets claude.ai (or any MCP client) reach your machines. Tools so far:
`whoami`, `machines_list`, `sessions_list`, `folders_list`, `github_repos_list`, `github_branches_list` and `session_read` read; `session_start`,
`agent_create`, `agent_profile`, `agent_delete`, `agent_wake`, `agent_schedule`, `session_answer`, `session_send`, `session_stop` and `session_complete` act, and need **Allow steering**.

Access is one setting on the account, under **Preferences → Outpost MCP**: **Allow MCP** (off by default)
and **Allow steering** (off means read-only; turning it on asks to confirm). It covers all the
account's machines, including ones enrolled later. Nothing asks for approval after that: with MCP
off every tool answers with a plain error saying so, and with steering off each acting tool answers
that MCP is read-only.

| Level | Key scopes | The MCP client can |
|---|---|---|
| Allow MCP | `view` | List and read sessions (summaries), list folders and machines. |
| + Allow steering | `view`, `steer`, `terminal` | Also read sessions in full, start sessions in any permission mode, send, answer, stop and complete them, and create, wake and schedule named agents. |

### Steering is as much as a shell

There are two levels and no third. A key that may steer can start a session and answer what it
asks, or send a message to a session the owner left in full access, so it can already have a
session run what it likes: anyone holding the account's MCP key, not only the MCP service's tools.
A separate full-access setting on top of steering (which earlier versions had) drew a line that was
not there, so steering carries it, and is the step Preferences asks to confirm.

The machine checks full access as the `terminal` scope: `session.start` in full access,
`session.configure` into it, `session.fork` of a full-access session and a worktree's setup for one
all need it. The MCP key gets `terminal` with steering. It still reaches nothing else that
`terminal` covers for a browser: on top of its scopes the host holds a delegated key to
`GrantMethods`, so it cannot open a terminal, spawn a process or run a raw CLI (`terminal.open`,
`process.*`, `claude.spawn`, `codex.attach`), and it still has no `files` or `admin`. The MCP
service exposes no terminal tools.

A key granted steering by an earlier version holds no `terminal` scope on disk; a current machine
reads it as holding it, so nothing has to be applied again. A machine whose Outpost is from before
that grants `terminal` only when `mcp.set` carries `fullAccess`, so a browser always sends it equal
to `steer`; until such a machine updates, `session_start` in full access answers that its Outpost is
out of date. `mcp.set`'s answer and `grants.list` report `fullAccess` equal to `steer`, and the
preference `mcpFullAccess` is accepted from an older app and not kept: it reads back as steering does.

`folders_list` is where sessions have worked on each machine, newest first. The MCP key cannot browse
a machine's files, so this is how a client finds a folder; any full path can still be given.

For GitHub, connect the account under **Preferences → Integrations**, then use
`github_repos_list { query? }` to find repositories and `github_branches_list { repo }` to find
source branches. These read-only tools need **Allow MCP**, but no machine connection or steering. The Outpost
server checks the setting too: its GitHub listings answer a client other than the Outpost app
with `403` while **Allow MCP** is off, so a token issued to some other client cannot list
repositories around this service.
`query` is a case-insensitive substring of `owner/name`, at most 100 bytes. Without it, the tool
returns up to 100 recently pushed repositories; with it, up to 50 matches. Discovery uses only
repositories the connected account owns, collaborates on, or accesses through organization
membership. Public repositories with no such relationship are excluded, including from search
and from branch listing by a guessed name. This follows GitHub's authorization for that OAuth
connection; Outpost has no separate organization allowlist. Public repositories within that
account's access remain eligible.

Repository results are `{ repos: [{ fullName, defaultBranch, private, description?, pushedAt }] }`.
Branch results are `{ repo: { ... }, branches: [...] }`, with the default branch first and up to
1000 source branches. The GitHub token never appears in either result.

`session_read` is how a client tells how a session is getting on: its status, what it is waiting on
the person for, and the last few things said, each followed by what was done since. How much it
tells follows the setting. With steering it calls `session.read` on the machine: each step with what
came of it (what a command printed, what a tool answered, a diff) and the agent's thinking. A key
that may steer can have the agent show it all of that anyway. Read-only, it calls
`session.recent`: the messages and one line per step. Neither tells a login link a CLI opened.

A question or a request for permission is an entry of its own, saying what was asked and how it
was answered, and by whom when that was not the person. What a session is waiting on now is in
`waitingOn`, with the tool, command, paths or plan it is about, the options it offers or the
questions it asks, and whether it can be answered as the agent waits (`answerBy`). The tools under
Steering answer one or send a message.

## Steering

**Allow steering** enables these tools.

| Tool | Does |
|---|---|
| `session_answer { machine, session, request, decision, answers, note }` | Answers what the session is waiting on (`request.answer`). `request` is `waitingOn.id`, so an answer never lands on a later request; the machine refuses a decision the request does not offer, and the first answer wins. |
| `session_send { machine, session, text }` | Sends a message (`turn.send`). |
| `session_stop { machine, session }` | Stops the turn under way (`turn.interrupt`). |
| `session_complete { machine, session, reopen? }` | Marks the session complete, as the web app's Complete does (`session.archive` with `archived: true`), or reopens it with `reopen: true`. Completion stops active and background work, cancels queued instructions, and closes the agent process after saving. History and files remain. Reopening starts no process; the next message resumes the conversation. Returns the session as it now stands; `archivedAt` is set while it is complete. A complete session shows in `sessions_list` only with `archived: true`. A named agent's permanent chat, or a session whose worktree is still being set up, is refused with a plain error. |
| `agent_wake { machine, session, at?, message?, cancel?, id? }` | Adds a wake for a named agent at an RFC3339 timestamp, with an optional plain-text `message` of up to 4 KiB, and returns its `id` and time. `cancel: true` with an `id` removes that wake; without one it removes them all. The result's `cancelled` says how many. |
| `agent_schedule { machine, session, action, schedule?, revision? }` | Read (`get`), replace (`set`) or remove (`cancel`) the recurring assignment in a named agent’s chat. The result includes its schedule, revision, next occurrence and the pending `wakes` (`id`, `at`, `message`). |
| `agent_create { machine, name, job, harness, prompt, iconUrl?, requestKey? }` | Creates a named agent with an idle permanent chat. The result includes its machine ID, session ID, chat URL and permission mode. |
| `agent_profile { machine, session, action, prompt?, name?, revision? }` | Read (`get`) a named agent’s profile (name, job, harness, icon, mode, plan, model), its exact standing prompt and its `revision`; replace the prompt (`set` with the complete new `prompt` and the `revision` that `get` returned); or rename it (`rename` with the new `name` and that `revision`). A stale revision is refused; get again and reapply the edit. A rename keeps the session ID, permanent chat, schedule and wakes. Only the prompt and name change; the rest of the profile stays as the owner set it. |
| `agent_delete { machine, session, confirm?, revision? }` | Without `confirm`, deletes nothing and shows the agent (name, job, harness), its schedule and pending wakes, and its `revision`. With `confirm` set to the agent’s exact name and that `revision`, deletes it as the web app’s Delete does: profile, permanent chat, AGENT.md, schedule and pending wakes. Other sessions and worktrees are untouched. A wrong name, or an agent changed since (409), deletes nothing. Through `outpost-local`, only this machine’s agents: deletion is never reachable machine to machine. |
| `session_start { machine, agent, prompt, folder?, github?, name?, permissions?, plan?, branch?, from?, model?, effort? }` | Starts a session (`session.start`). `permissions` defaults to `ask`: nobody is watching a session started from here. Choose a folder or a GitHub repository as described below. |

`session_start` requires `machine`, `agent` (`claude`, `codex` or `antigravity`) and a nonempty `prompt`.
Gemini uses `antigravity` and requires explicit `permissions: "full-access"` with the corresponding access grant.
Choose exactly one source:

- `folder`: an absolute path on the machine. Omit `branch` to use that folder directly. With
  `branch`, create a worktree on a new branch; `from` is an optional local revision, or
  `published main` to fetch main's upstream before branching. It defaults to the current commit.
- `github`: `owner/name`, as returned in a repository's `fullName`. Omit `folder` and supply
  both `from` (an existing GitHub branch name) and `branch` (the new branch to create). `from`
  does not accept a tag, commit SHA, or the folder-only `published main` syntax.

For example, after listing repositories and branches:

```json
{
  "machine": "build-box",
  "agent": "codex",
  "github": "acme/widget",
  "from": "release/next",
  "branch": "fix/widget-validation",
  "prompt": "Fix the widget validation failure."
}
```

GitHub starts use the same authenticated host preparation as the web console. The host needs
the `session.github` capability; older hosts return an update instruction. It obtains the
account's GitHub token from Outpost, clones or reuses `~/outpost/repos/<owner>/<name>`, fetches
the selected branch, and creates a separate worktree on the new branch. The first prompt stays
in a draft until preparation succeeds. Neither the existing checkout nor its branch is changed.
The token is not passed through MCP or saved in Git configuration.

The tool returns while preparation may still be running. Follow `session_read` and its
`session.setupPhase` and `session.lastError`: a missing source branch, invalid or existing new
branch, or unavailable GitHub sign-in can fail preparation without starting the coding agent.
Combining `folder` and `github`, omitting GitHub's `from` or `branch`, giving a malformed repository,
or supplying `from` without `branch` is refused before a session is created. Existing folder
starts and the default Ask permission mode keep their behavior.

A named agent receives the Outpost MCP endpoint and its own machine and session IDs when its harness opens. The hosted service uses `https://mcp.agentoutpost.app/mcp`. A self-hosted machine can set `OUTPOST_MCP_URL` to its Outpost MCP endpoint. Each harness uses its normal OAuth sign-in, which gives it the account's one MCP key.

To wake again, call `agent_wake` with the home machine ID, permanent session ID, an absolute time and a message saying what to do then, and end the turn. An agent may have up to 32 wakes pending, and a machine 1024 across all its agents; each is delivered as

```
<outpost-notification>
This is a wake up call issued by outpost
</outpost-notification>

<message>
```

A wake without a message carries a fixed reminder to check the latest assignment. A connected home machine receives due wakes on its roughly 15-second heartbeat. An offline machine receives overdue wakes when it reconnects. A wake queues behind an active turn. The machine checks that the MCP key may still steer at delivery.

For a daily report, call `agent_schedule` with `action: "set"` and a schedule such as `{"kind":"daily","time":"09:00","zone":"Europe/Dublin","task":"Review the past 24 hours and report what shipped."}`. For a check every six hours starting at 14:00 UTC, use `{"kind":"interval","at":"2030-01-02T14:00:00Z","hours":6}`. Outpost registers each following occurrence. Schedules repeat; for a one-time run, add a wake with the task as its message. Omitting `task` uses the agent’s standing job. Each agent can have one saved schedule alongside its wakes. In the web app, open **Agents**, choose **Edit** beside the agent, and select **Schedule**. Choose **Off** and save to cancel it. The same tab lists pending wakes with their messages; remove one and save to cancel it.

A daily schedule follows the chosen local time. If that time disappears when clocks move forward, it runs on the next matching date. Repeated local times run once. After downtime, the machine queues one missed assignment and resumes at the next future occurrence. If the MCP key may no longer steer at delivery (MCP turned off or read-only), the schedule or wake is cleared.

For `agent_create`, the harness is `claude` or `codex`. The standing prompt goes through the MCP service and over its encrypted connection to the home machine. The device builds the same AGENT.md as the web editor and starts the chat in the account's saved Default permissions (Preferences). Unset, it is Ask. A machine whose Outpost is out of date may refuse full access; the agent then starts in Ask and the result's `note` says why. The result's `permissions` is the mode the agent got; its scheduled runs and wakes use it. Use `session_send` to give the agent its first assignment.

A named agent keeps its own standing prompt current with `agent_profile`: `get` it, edit the text, and `set` it with the revision it read. The stored profile is the source of truth; `<state>/agents/<id>/AGENT.md` is only its copy, and the next save overwrites a direct edit. The machine rebuilds AGENT.md from the shared Outpost prompt and the new standing prompt, as the web editor does. The change takes effect when a later turn can safely resume the harness: an agent that edits its own prompt keeps the old one for the rest of the current turn. `rename` changes only the name. Over MCP the tool cannot change an agent's job, icon, harness, permission mode, plan or model: the machine refuses those from a key without `admin` (403), and they stay in the web app's Agents editor. `agents.delete` from a key without `admin` must carry the revision it read.

Each creation key belongs to one connection on one home machine and defaults to the agent's name. Repeating the same request returns the same chat. A different profile under that key returns a conflict. Supply a distinct `requestKey` to create a second agent with the same display name. Owners can edit profiles in the Agents menu.

An answer given this way is recorded as given through the service (`resolution.by` is `delegate`,
`via` the name the machine lists the key under), and reads that way in the session and in
`session_read`. The machine decides that from the key the answer arrived under, not from anything
the answer says, so a key holder cannot pass an answer off as the person's. The tools are marked as
acting, and `session_answer` as destructive, so a client asks its user before calling them; their
descriptions tell the model to answer as the user said, not on its own judgement. Nothing in the
service stops a model that ignores that: with steering allowed, the key is trusted to steer.

That reaches further than it looks when the client is itself a coding agent. A session that has
this service among its tools can steer other sessions and start new ones, so one started to ask
before it acts can start another that does not. The service cannot tell such a caller from the
person's own client: behind a gateway every caller arrives with the gateway's sign-in. Where that
matters, the gateway is the place to ask the person first (a confirm rule on `session_start` and
`session_answer`), or steering stays off.

## Trust

The MCP service is a client like a browser, with one difference: its key lives in the service.
Between a machine and the service everything is encrypted end to end (Noise `KK` through the
relay), so the relay cannot read it; the service is the endpoint that decrypts it, so it sees what
it reads. That is delegated access, not end-to-end encryption to the MCP client, and it is bounded
the same way on every machine:

- **Only a trusted browser turns it on.** The Preferences setting is stored with the account, but
  storing it grants nothing. A browser the machine already trusts, holding `admin`, calls
  `mcp.set` on each machine it can reach when you change the setting there. What the stored
  setting says is, by itself, only enough to take access away: every connection narrows a machine
  that holds more, such as one that was offline at the time. A browser gives a machine more only
  up to the level you chose in that browser (a newly enrolled machine takes it as the browser is
  trusted there); past that, Preferences shows the machine with Apply.
- **The machine fetches the key itself.** On `mcp.set` the machine asks its own configured MCP
  service (`OUTPOST_MCP_URL`, `https://mcp.agentoutpost.app/mcp` for the hosted service)
  for its owner's public key, over TLS (`GET /mcp/key?account=<sub>`). The browser never carries a
  key, and the relay and control plane never supply one, so neither can get a key of its own
  trusted. A server that lied about the stored setting could at most have a browser turn the
  account's own MCP key on or off; the setting and each machine's state show on Preferences.
- **Narrow.** The key may carry `view`, and `steer` and `terminal` with steering on (see Steering
  is as much as a shell), never `files` or `admin`, and on top of its scopes the host checks each method against `GrantMethods`, including
  `agents.create`, and `agents.readDefinition` and `agents.saveProfile` for an existing named agent's
  standing prompt, for steer access: no files, git, processes or metrics, and not a session's full
  history, which holds the login links a CLI opened and what its commands printed. The key cannot
  call `grants.list` or `mcp.set`, so it cannot widen itself.
- **One key per machine.** A machine holds at most one delegated key, the account's MCP key.
  `mcp.set` replaces it and closes channels opened under the old scopes; turning MCP off forgets it
  and closes them. There is no expiry: it lasts until the setting changes. The per-sign-in,
  time-boxed grants of earlier versions are dropped.
- **Ordered.** The server gives the setting a new `mcpRevision` on each change (clients cannot
  set it), and `mcp.set` carries it: a machine refuses a revision older than the last it took, so
  a browser holding a stale setting cannot undo a newer one. Off is always sent, and a change of
  scope goes ahead with the key already held when the key service cannot be reached. A browser
  taking access away sends the higher of the setting's revision and the machine's own, so a
  stale or rewound count cannot keep access on; Preferences flags a machine that still holds more
  than the setting.
- **The service checks the setting too.** Before each tool, the service reads the setting
  (`GET /api/v1/mcp-access`, read-only, with the person's own token) to answer plainly. Machines
  enforce it regardless.

## Keys without state

The service stores one secret, `OUTPOST_MCP_SECRET` (at least 32 bytes, hex). The account's key is
`HKDF-SHA256(secret, "outpost-mcp/2", sub)`, re-derived on every call and never written down. Every
MCP client that signs in as the account, whatever its OAuth client or sign-in session, acts with it.
Leaking the secret exposes every account that has MCP on; rotating it changes every key, and each
machine takes the new one when a trusted browser next applies the setting.

## Calls

The service forwards the client's access token to the server for `GET /api/v1/hosts`,
`GET /api/v1/mcp-access`, `GET /api/v1/github/repos`, `GET /api/v1/github/branches` and the socket ticket, so the server must run with
`OUTPOST_ACCEPT_OTHER_CLIENTS=true` (claude.ai registers its OAuth client on the fly, so its client
id is not known in advance). Such tokens cannot change preferences. Host agents' tokens stay refused.
Each tool call opens a fresh Noise channel per machine (`KK`, with the host key the server lists), each
on a client socket of its own with one channel on it ([relay-mux.md](relay-mux.md)).

## Machine methods

Answered by the channel itself (`internal/host/peer/grants.go`), browser keys with `admin` only:

| Call | Does |
|---|---|
| `mcp.set { enabled, steer, fullAccess?, revision }` | Turn the owner's MCP key on (fetching it from the machine's MCP service), re-scope it, or forget it. `steer` adds `terminal`; `fullAccess` is not read. Answers the machine's state. |
| `grants.list` | The delegated keys, `mcp { enabled, steer, fullAccess, revision, clientId, configured }` and `machines`, the other machines confirmed to this one. `fullAccess` equals `steer`. |
| `machines.set { machines: [{ deviceId, noisePub, level }] }` | Replace the list of other machines this one may act on and be acted on by: each one's device id, key (hex) and level. Answers the list. A machine with the capability `machines.set` takes it. |

## Configuration

| Variable | Value |
|---|---|
| `OAUTH_ISSUER` | `https://auth.agentoutpost.app/realms/outpost` |
| `OAUTH_AUDIENCE` | `outpost` (tokens are forwarded to the server, which needs this audience) |
| `OAUTH_SCOPES` | advertised scopes; default `openid,profile,email,offline_access,mcp:outpost` |
| `OAUTH_REQUIRED_SCOPE` | `mcp:outpost`: every token must carry it, and the 401 challenge names it. In Keycloak it is a realm default-optional scope whose mappers add `https://mcp.agentoutpost.app/mcp` and `outpost` to `aud` |
| `MCP_PUBLIC_URL` | this service's public origin; MCP is at `/mcp` (Bifrost's layout) |
| `OUTPOST_URL` | the server, for the API and the relay (in-cluster is fine) |
| `OUTPOST_WEB_URL` | the web app, for chat links |
| `OUTPOST_MCP_SECRET` | 32+ bytes, hex |
| `ADDR` | listen address; default `0.0.0.0:8080` |

## On each machine: outpost-local

Regular chats and named agents using Claude Code, Codex or Gemini reach Outpost through
`outpost-local` on their home machine, with no sign-in. The harness runs
`outpost-host mcp --socket <path>`, a stdio bridge
to a per-user socket (0600). Only processes under a session the agent started may connect; any
other caller is refused and logged (`outpost-local: refused a caller`). Calls on the machine itself
are always allowed, full-access sessions included, whatever the outside-app switches above say.
What the server allows is not what the calling session may do unasked: that follows the session's
permission mode. A session in full access calls every tool without a prompt. In any other mode
Claude Code asks through its permission prompt, and Codex is configured to ask before each tool
that acts (`session_start`, `session_send`, `session_answer`, `session_stop`, `session_complete`
and the `agent_*` tools) while the tools that read, and `notify_operator`, stay unasked; the same
holds for the public `outpost` entry a named agent may also have. So a session started to ask
first cannot start another in full access, or answer another session's request, by itself.
Outpost supplies the local server alongside the harness's own MCP configuration. Sessions pick
up changes to the machine switch on their next idle turn. To create a named Gemini agent in the
web app, choose **Agents → Add → Gemini** and select **Full access**.

An agent can call `notify_operator {"kind":"info","message":"Nightly backup finished. All checks passed."}`
over stdio.

- `kind` is `steer` (the default: the agent needs the person) or `info` (something to know).
- The optional `message` is a single line of up to 200 Unicode code points. Choose text
  suitable for a lock screen: the relay and Apple receive exactly that text. Omit it for
  “Your Outpost agent needs your attention.”
- The host identifies the calling session and the relay adds the enrolled machine ID, so
  opening the note opens the sending conversation. A generic ping while that session is
  waiting also links directly to the pending request.

Where the note shows depends on where the person is: a toast in an Outpost app they are
using, a system notification from the desktop app when they are at the computer but not in
Outpost (`steer` only; the phone follows if it is not opened within 20 seconds), and
otherwise the phone. A `steer` note shown in an app goes to the
phone too unless the app reports it was seen within 10 seconds; an `info` note shown in an
app goes nowhere else. The full rules are in
[the contract](contract.md#notes-from-an-agent).

The tool returns once the note has somewhere to go, and reports an error ("nobody to
notify") when no phone is registered and nobody is using Outpost. Phones need
`OUTPOST_FEATURE_APNS=true` on the relay and a registered iOS installation; each registered
installation on the host owner's account receives explicit notes. The installation's `kinds`
filter applies to automatic session alerts only.

### Self-wakes for ordinary sessions

Ordinary coding sessions can also schedule, list and cancel their own one-off wakes over
`outpost-local` by omitting both `machine` and `session`:

- `agent_wake { at, message? }` adds a wake for the socket-attributed local session.
- `agent_wake { cancel: true, id? }` cancels one or all of its pending wakes.
- `agent_schedule { action: "get" }` lists its pending wakes (`schedule` is `null`).

Partial targets (only `machine` or only `session`), unattributed callers, targeting another
ordinary session, sibling or public MCP targeting ordinary sessions, worktree drafts, archived
sessions, and recurring `agent_schedule` edits (`set` or `cancel`) on ordinary sessions are
refused. The public MCP service keeps `machine` and `session` required on `agent_wake` and
`agent_schedule`. Archiving or deleting an ordinary session clears its pending wakes and withdraws
their cloud timers; ordinary wakes wait behind parked human questions until answered or dismissed.

Calls about the account's other machines go machine to machine: an encrypted channel (Noise IK,
bound to both device ids) through the relay, which checks both machines are proven and the
account's (CHECK 1); the target checks every call against the caller's level (CHECK 2). A
machine's level, set under Preferences → Device security, is what its agents may do to the others:

| Level | The machine's agents can, on your other machines |
|---|---|
| View | List and read sessions, folders and status. |
| Steer (danger zone) | Also start, send to, answer and stop sessions, including unsupervised full-access ones, use the agent tools, open terminals, run processes and read and write files and git. |

There are two levels, as for the MCP key: a machine that may steer can start a full-access
session, which is as much as a terminal. A level saved as Terminal before is shown as Steer. The
relay still sends it to machines under its old name, because an agent from before the change
gives a machine at Steer no terminals or files; a current agent reads both names as Steer.

The relay only carries the list. A machine acts on what the list says about another only after
a browser you are signed in on has confirmed that machine to it over the encrypted channel
(`machines.set`): its device id, its key and its level. The machine then uses the lower of the
two levels, and only while the relay's list names the same key. So the relay can lower a level
or drop a machine, and cannot add one, raise a level or swap a key. A new machine has no access
to the others, and they have none to it, until you confirm it in a browser under Preferences →
Device security. A browser applies a lower level or a removal on its own, on every connection,
and vouches only by the key it pinned itself. It adds a machine, raises a level or takes a new
key only when you say so in that browser: by choosing a level there, or with Apply beside the
machines that are waiting. A machine that holds nothing of another (one enrolled later, say)
takes what you chose in that browser as it connects.

Changing a level closes that machine's open channels; the next call is judged at the new level.
Sessions it already started keep running. A machine whose key changes (a reinstall) has no
access until you confirm it again. The relay keeps no history of machine-to-machine calls or
refusals.

Two server switches turn this off for every machine in its next directory snapshot:
`OUTPOST_LOCAL_MCP=off` (named agents go back to the public entry only) and
`OUTPOST_SIBLING_ACCESS=off` (no machine-to-machine channels; named agents get the public entry
back for calls about other machines).
