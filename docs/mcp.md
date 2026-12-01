# The MCP service

`cmd/outpost-mcp` lets claude.ai (or any MCP client) reach your machines. Tools so far:
`whoami`, `machines_list`, `sessions_list`, `folders_list` and `session_read` read; `session_start`,
`agent_create`, `agent_wake`, `agent_schedule`, `session_answer`, `session_send` and `session_stop` act, and need a grant with `steer`.

`folders_list` is where sessions have worked on each machine, newest first. A grant cannot browse
a machine's files, so this is how a client finds a folder; any full path can still be given.

`session_read` is how a client tells how a session is getting on: its status, what it is waiting on
the person for, and the last few things said, each followed by what was done since. How much it
tells follows the grant. With `steer` it calls `session.read` on the machine: each step with what
came of it (what a command printed, what a tool answered, a diff) and the agent's thinking. A key
that may steer can have the agent show it all of that anyway. With `view` only it calls
`session.recent`: the messages and one line per step. Neither tells a login link a CLI opened.

A question or a request for permission is an entry of its own, saying what was asked and how it
was answered, and by whom when that was not the person. What a session is waiting on now is in
`waitingOn`, with the tool, command, paths or plan it is about and whether it can be answered as
the agent waits (`answerBy`). The tools under Steering answer one or send a message.

## Steering

A machine grant with `steer` enables these tools.

| Tool | Does |
|---|---|
| `session_answer { machine, session, request, decision, answers, note }` | Answers what the session is waiting on (`request.answer`). `request` is `waitingOn.id`, so an answer never lands on a later request; the machine refuses a decision the request does not offer, and the first answer wins. |
| `session_send { machine, session, text }` | Sends a message (`turn.send`). |
| `session_stop { machine, session }` | Stops the turn under way (`turn.interrupt`). |
| `agent_wake { machine, session, at?, cancel? }` | Set the next wake for a named agent at an RFC3339 timestamp, or pass `cancel: true` to remove it. Returns the accepted time. |
| `agent_schedule { machine, session, action, schedule?, revision? }` | Read (`get`), replace (`set`) or remove (`cancel`) the assignment in a named agent’s chat. The result includes its schedule, revision, next occurrence and any temporary wake. |
| `agent_create { machine, name, job, harness, prompt, iconUrl?, requestKey? }` | Creates a named agent with an idle permanent chat. The result includes its machine ID, session ID and chat URL. |
| `session_start { machine, agent, folder, prompt, name, permissions, plan, branch, from, model, effort }` | Starts a session (`session.start`). `permissions` is `ask` unless said otherwise: nobody is watching a session started from here. With `branch` the machine makes the session a worktree of its own on a new branch. |

A named agent receives the Outpost MCP endpoint and its own machine and session IDs when its harness opens. The hosted service uses `https://outpost-mcp.andrewmorgan.ai/mcp`. A self-hosted machine can set `OUTPOST_MCP_URL` to its Outpost MCP endpoint. Each harness uses its normal OAuth sign-in and Outpost's machine grant.

To wake again, call `agent_wake` with the home machine ID, permanent session ID and an absolute time, then end the turn. This replaces any previous wake for that agent. A connected home machine receives due wakes on its roughly 15-second heartbeat. An offline machine receives overdue wakes when it reconnects. A wake queues behind an active turn. The machine checks the scheduling key's steer grant again at delivery.

For a daily report, call `agent_schedule` with `action: "set"` and a schedule such as `{"kind":"daily","time":"09:00","zone":"Europe/Dublin","task":"Review the past 24 hours and report what shipped."}`. Outpost registers each following occurrence. A one-time assignment takes `{"kind":"once","at":"2030-01-02T09:00:00Z"}`. Omitting `task` uses the agent’s standing job. Each agent can have one saved schedule alongside its temporary wake. The agent’s chat also has controls to view, edit, or cancel the schedule.

A daily schedule follows the chosen local time. If that time disappears when clocks move forward, it runs on the next matching date. Repeated local times run once. After downtime, the machine queues one missed assignment and resumes at the next future occurrence. A revoked or expired scheduling grant clears its schedule at delivery.

For `agent_create`, the harness is `claude` or `codex`. The standing prompt goes through the MCP service and over its encrypted connection to the home machine. The device builds the same AGENT.md as the web editor and starts the chat in Ask mode. Use `session_send` to give the agent its first assignment.

Each creation key belongs to one connection on one home machine and defaults to the agent's name. Repeating the same request returns the same chat. A different profile under that key returns a conflict. Supply a distinct `requestKey` to create a second agent with the same display name. Owners can edit profiles in the Agents menu.

An answer given this way is recorded as given through the service (`resolution.by` is `delegate`,
`via` its name), and reads that way in the session and in `session_read`. The tools are marked as
acting, and `session_answer` as destructive, so a client asks its user before calling them; their
descriptions tell the model to answer as the user said, not on its own judgement. Nothing in the
service stops a model that ignores that: a grant with `steer` is trusted to steer.

That reaches further than it looks when the client is itself a coding agent. A session that has
this service among its tools can steer other sessions and start new ones, so one started to ask
before it acts can start another that does not. The service cannot tell such a caller from the
person's own client: behind a gateway every caller arrives with the gateway's sign-in. Where that
matters, the gateway is the place to ask the person first (a confirm rule on `session_start` and
`session_answer`), or the grant is given `view` only.

## Trust

The MCP service is a client like a browser, with one difference: its key lives in the service, so
the service sees what it reads. That is delegated access, not end-to-end encryption, and it is
bounded the same way on every machine:

- **Only a trusted browser can grant it.** claude.ai signs in with Keycloak; the service derives a
  key for that sign-in and hands back an approval link (`/grant#key=…&id=…`). A browser the machine
  already trusts, holding `admin`, calls `grants.add` on each machine it picks. The relay and the
  service cannot add a key themselves.
- **Time-boxed on the machine's clock.** An idle limit (restarted by each connection) and a hard
  limit (at most 90 days). Past either, the machine forgets the key and closes its channels with
  `grant_expired`. Only a browser can grant again.
- **Narrow.** A grant may carry `view` and `steer`, never `files`, `terminal` or `admin`, and on
  top of its scopes the host checks each method against `GrantMethods`, including `agents.create` for steer access: no
  files, git, processes or metrics, and not a session's full history, which holds the login links
  a CLI opened and what its commands printed. A granted key cannot call `grants.*`, so it cannot extend itself.
- **Idle means used.** The idle timer restarts on the first record sealed with a new channel's
  keys, not on the handshake, so a relay replaying a handshake cannot keep a grant alive.
- **Revocable.** From the approval page ("With access now"), or `outpost-host browsers forget <id>`.

## Asking for approval

Open **Preferences → Pending access requests** to review or dismiss a request from any online machine your browser can administer. Each row names the connection, machine and requested access. Review opens the same form as the chat link. The trusted browser sets the scope and time limits and grants access on that machine. A steering tool called through a view-only connection also raises a request.

Each machine keeps pending requests in its local peer store for 24 hours. An MCP retry reuses the same row. A new request arrives over an encrypted channel that proves possession of the requesting key. For first-time connections, the host confirms that key belongs to its enrolled account with the Outpost MCP endpoint configured on the machine. Older hosts and self-hosted machines without a configured MCP endpoint can still approve via a link.

When no machine a tool asked has approved the connection, the service asks the client to send the
person to the approval page itself (elicitation in `url` mode), so the link reaches the person
without passing through the model. Only clients that declare `elicitation.url` are asked:

- **On 2026-07-28**, where a client states what it can do with each request, the tool answers
  `input_required` with the question under `approve`, and the client calls again once the person
  is back. If nothing has approved by then, that second call answers with the link instead of
  asking again.
- **On an older protocol**, where the client said so once in `initialize`, the call fails with
  `-32042` (URL elicitation required) carrying the link. What the client said is remembered in
  memory per sign-in, since the service keeps no session; a restart forgets it until the client
  opens again. The service cannot send `notifications/elicitation/complete`, having no stream
  to send it on, so the client retries by itself.

Every other client gets the answer as before, with `needs_approval` and `approveUrl` in it. When
some machines have approved and others have not, the tool answers with what it has and the link.

Behind a gateway, the gateway has to pass the client's `url` mode on, or the service sees a
client that takes no links.

## Keys without state

The service stores one secret, `OUTPOST_MCP_SECRET` (32 bytes, hex). A grant's key is
`HKDF-SHA256(secret, "outpost-mcp/1", sub ‖ azp ‖ sid)`, re-derived on every call and never written
down. `sid` is the Keycloak sign-in session, which refreshes keep, so claude.ai's refresh tokens
keep the same key until the grant runs out. `azp` (the OAuth client) is in it too, so another
client sharing the same Keycloak session gets a different key and needs its own approval. A token with no `sid` falls back to one key per account.
Leaking the secret exposes every live grant until its limits; rotating it voids them all.

## Calls

The service forwards claude.ai's access token to the server for `GET /api/v1/hosts` and the socket
ticket, so the server must run with `OUTPOST_ACCEPT_OTHER_CLIENTS=true` (claude.ai registers its
OAuth client on the fly, so its client id is not known in advance). Host agents' tokens stay refused.
Each tool call opens a fresh Noise channel per machine (`KK`, with the host key the server lists).

## Machine methods

Answered by the channel itself (`internal/host/peer/grants.go`), browser keys with `admin` only:

| Call | Does |
|---|---|
| `grants.add { publicKey, id, name, scopes, lifetimeSeconds, idleSeconds }` | Trust a service key until its limits. Again replaces it. |
| `grants.list` | The live grants. |
| `grants.revoke { clientId }` | Forget one and close its channels. |

## Configuration

| Variable | Value |
|---|---|
| `OAUTH_ISSUER` | `https://auth.donkeywork.dev/realms/Agents` |
| `OAUTH_AUDIENCE` | `outpost` (tokens are forwarded to the server, which needs this audience) |
| `OAUTH_SCOPES` | advertised scopes; default `openid,profile,email,offline_access,mcp:outpost` |
| `OAUTH_REQUIRED_SCOPE` | `mcp:outpost`: every token must carry it, and the 401 challenge names it. In Keycloak it is a realm default-optional scope whose mappers add `https://outpost-mcp.andrewmorgan.ai/mcp` and `outpost` to `aud` |
| `MCP_PUBLIC_URL` | this service's public origin; MCP is at `/mcp` (Bifrost's layout) |
| `OUTPOST_URL` | the server, for the API and the relay (in-cluster is fine) |
| `OUTPOST_WEB_URL` | where approval links point |
| `OUTPOST_MCP_SECRET` | 32+ bytes, hex |
