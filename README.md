<picture>
  <source media="(prefers-color-scheme: dark)" srcset="web/public/brand/outpost-dark.svg">
  <img src="web/public/brand/outpost-light.svg" alt="Outpost icon" width="80">
</picture>

# Outpost

Run Claude Code, Codex, Gemini or Grok on your own machine and pick up the session from a phone, desktop app or browser. End-to-end encryption keeps your prompts, Git diffs and terminal output private from the Outpost relay.

Start a change in its own Git worktree, close the tab and come back when the agent needs you. You can review its diff, approve a command or finish a tool’s sign-in from the same conversation.

[Open Outpost](https://dash.agentoutpost.app) · [Desktop app](https://agentoutpost.app/docs/desktop/) · [iPhone and iPad app](https://apps.apple.com/us/app/agent-outpost/id6842008701) · [Run it locally](#run-outpost-locally) · [Connect an MCP client](#connect-an-mcp-client) · [Build the public site and guides](site/README.md)

## Start your first session

1. On the computer where agents will work, install and sign in to Claude Code, Codex, Antigravity CLI (Gemini) or Grok CLI. Follow the [public quickstart](https://agentoutpost.app/docs/) for host setup and the [Grok guide](https://agentoutpost.app/docs/grok/) for its supported apps and limits.
2. Sign in to Outpost. Under **Machines**, choose **Add**. Run the command it shows in a terminal on that machine.
3. Follow the installer’s sign-in link using the same account. The host agent runs as your user and connects outward to the relay.
4. Under **Activity**, choose **New**. Pick your machine, agent and project folder, then send your first prompt.

After adding an MCP server, skill, or plugin on the machine, choose **Reload harness** from the session menu. Once the session is idle, Outpost restarts the coding CLI with the current settings and resumes the same conversation.

## Start a session from GitHub

Instead of a folder on the machine, a session can start from a GitHub repository and branch. Connect GitHub once under **Preferences → Integrations**. Then in **New session**, set **Work in** to **GitHub**, pick the repository and branch, and name the new branch. The GitHub choice appears after connecting the integration, on a host that supports it. The machine clones the repository into `~/outpost/repos/<owner>/<name>` the first time, fetches the branch every time, and starts the session in a new worktree off it.

The Outpost server holds your GitHub sign-in and encrypts the stored tokens in its database with a server-held key. The server can use them to list repositories and branches; this is separate from the end-to-end encryption of session content. A machine asks the server for the token over its control socket only when it clones or fetches, and is given it only once it has proved its key. It gives the token to Git in the environment for that one command and never writes it to the clone. Pushing from the session uses the machine's own Git credentials, as before. **Disconnect** forgets the token and asks GitHub to revoke the grant. If GitHub cannot confirm revocation, Outpost asks you to remove its grant under **GitHub Settings → Applications** too.

It is behind a feature flag: set `OUTPOST_FEATURE_GITHUB=true` on the server to show it. To offer it on your own server, also create a GitHub OAuth app with the callback URL `https://<your server>/api/v1/github/callback`. Then set `OUTPOST_GITHUB_CLIENT_ID` and `OUTPOST_GITHUB_CLIENT_SECRET`. Set `OUTPOST_GITHUB_CALLBACK_URL` only if the server cannot work out its public address from the request. The app asks for the `repo` scope, so it can clone private repositories.

## What end-to-end encryption protects

Your browser encrypts each message before it reaches the relay. The host agent decrypts it on your machine, runs the coding CLI there and encrypts the reply. The machine keeps the session history in a local SQLite database. The CLI still communicates with its model provider as usual.

![The browser and host agent exchange encrypted messages through a relay that can only forward the ciphertext.](.github/readme/encrypted-session.png)

The relay can see which account connects to which machine, when it connects and how much data moves. Only the endpoints hold the keys that decrypt session traffic.

## Check the host agent's release keys

The host agent installs an update only when the release's `SHA256SUMS` carries an Ed25519 signature from one of three keys built into it. A server that ships agents can't change them without the signature failing. The installer itself trusts the server you ran it from, so check your first install against this list. Run `outpost-host status`, and compare its `release keys:` line with these fingerprints.

| Key | Fingerprint | Public key (base64) |
| --- | --- | --- |
| current | `SHA256:YYoY52tXMTPrcErikKhz1CQw6weTh6Sj8vE1QH3E/b4` | `nLjHpUpxtsueePZ3FUWsGU6/cDJM41LolO3bcqRmAf0=` |
| next | `SHA256:IjhLhbkW+hxDdEzoZy6czoZwOgRZFLGmIYcf3ApB1fo` | `4JTRPFez1Q/MxJ3zIqUwap/71XIzNhblBwrlMuh9X0Q=` |
| recovery | `SHA256:1HzuOodgairRV0KhNWPH3mtFsf2f9/RLY/Fs6hr3nMQ` | `twiyZyrF3L10jMjtIo+SM2iYmohT1jlA91LJvO1kDoM=` |

To check the binary too, compare `sha256sum ~/.local/bin/outpost-host` with the `SHA256SUMS` of the [GitHub release](https://github.com/andyjmorgan/outpost/releases) that `outpost-host version` names. [AGENTS.md](AGENTS.md#signed-releases) explains the signature and how the keys rotate.

On first connection, the browser pins the machine’s public key supplied by the relay. The machine checks that your identity provider signed a token for both your account and this browser’s key. On later connections, the two ends use their remembered keys for a mutual Noise handshake. This design trusts the identity provider, the first host key and the server that delivers the browser’s JavaScript.

## Answer MCP requests in the session

A tool can pause a task to ask you for input. The Model Context Protocol (MCP) calls this elicitation. For example, if a tool needs you to sign in, Outpost shows its destination in the conversation. Open the link, finish on the service’s site and choose **I’m done, continue** when you return.

<img src=".github/readme/mcp-sign-in.png" width="520" alt="A GitHub sign-in request in Outpost shows the destination, a button to open it and controls to continue or decline.">

Both Claude Code and Codex sessions support these URL requests. Codex sessions can also show simple forms. A tool can ask which project to use, for example, and receive your selection as a structured answer.

## Connect an MCP client

To check your machines from claude.ai or another MCP client, add `https://mcp.agentoutpost.app/mcp` and sign in. Then ask, “Which sessions are waiting for me?”

First turn it on: in a trusted Outpost browser, open **Preferences → Outpost MCP** and switch on **Allow MCP**. Switch on **Allow steering** too if clients may act, not only read; it asks you to confirm. The setting covers all your machines, including ones you add later. There is no approval step after that: claude.ai, Claude Code, Codex and named agents all sign in as you and use your one MCP key.

![A trusted browser turns MCP on for a machine, which fetches the account's key from the MCP service. The MCP client signs in and the service reads sessions over the encrypted channel.](.github/readme/mcp-access.png)

| Setting | What the client can do |
| --- | --- |
| Allow MCP | List sessions and recent folders. Read messages, step summaries and pending requests. |
| Allow steering | Also read tool output and diffs, send instructions, answer requests, start sessions in any permission mode and mark them complete. Create named agents, edit their prompt, name, working folder and model, schedule recurring assignments and set wakes with messages. Anyone holding the key gets the equivalent of a shell on your machines. |

Traffic between a machine and the Outpost MCP service is encrypted end to end, so the relay cannot read it. The MCP service is the endpoint that decrypts it, so it can read what it returns to the client. The MCP key never reaches files, terminals or access settings directly; with steering, a session it starts or answers can run any command. Only a browser your machine already trusts can turn MCP on, change it or turn it off. See the [MCP tools and access rules](https://agentoutpost.app/docs/mcp/).

Both hosted MCP and `outpost-local` accept `folder` and `model` on `agent_create`. For an existing named agent, call `agent_profile` with `action: "get"`, then `action: "set"` with that `revision` and the fields to change. Omitted fields stay unchanged; `folder: ""` resets to the machine user's home and `model: ""` to the harness default. Folder changes require **Preferences → Labs → Agent migration** and an idle agent. The host must support `agents.profileSettings`; older hosts are refused before a settings change. The agent's job, icon, harness, permission mode and plan remain under the existing profile-editor rules.

## Run Outpost locally

From the repository root, build the server, host agent and web client with Go 1.26.4 and Node.js 22 LTS.

```sh
go build -o bin/ ./cmd/outpost ./cmd/outpost-host
bin/outpost --dev --addr 127.0.0.1:8080
```

The server serves the API and the sockets, not the web client. In a second terminal, start the web client. Vite serves it and proxies the server's paths to `127.0.0.1:8080`.

```sh
cd web && npm ci && npm run dev
```

In a third terminal at the repository root, start the host agent. This gives the local demo its own state directory.

```sh
OUTPOST_CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/outpost-host-dev" \
  bin/outpost-host run --insecure-no-auth --hub ws://127.0.0.1:8080/api/v1/hosts/connect
```

Open [the local Outpost app](http://localhost:5173). This loopback setup skips Outpost sign-in. To run a coding session, use a CLI you’ve signed in to on this machine. To try a production build instead, run `npm run build && npx vite preview` in `web/`; it proxies the same way.

## Configure Apple push on the relay

Apple push is off by default. To enable it, enable Push Notifications for the Apple App ID,
mount an APNs token-signing key as a read-only secret file, and set these relay environment
variables before restarting the relay.

| Variable | Value |
| --- | --- |
| `OUTPOST_FEATURE_APNS` | `true` |
| `OUTPOST_APNS_TEAM_ID` | Apple Developer Team ID. The iOS project uses `NYG9V7955H`. |
| `OUTPOST_APNS_KEY_ID` | Key ID shown for the APNs signing key in Apple Developer. |
| `OUTPOST_APNS_KEY_FILE` | Path to the mounted `.p8` private key, readable by the relay. |
| `OUTPOST_APNS_TOPIC` | App bundle ID. Defaults to `com.andyjmorgan.outpost`. |

Use a key authorized for the topic and the environment you want to test. The relay uses
HTTP/2 over port 443 to `api.sandbox.push.apple.com` for sandbox tokens and
`api.push.apple.com` for production tokens from App Store and TestFlight builds.

### iOS registration contract

When `GET /api/v1/features` reports `"apns": true`, the signed-in app can register after
notification permission is granted. Generate a random installation UUID once and keep it across
launches. On each APNs registration callback, send the full current token as hexadecimal.

```http
PUT /api/v1/push/installations/{installation-uuid}
Authorization: Bearer <app access token>
Content-Type: application/json

{"environment":"sandbox","token":"<hex APNs token>","kinds":["approval","question","failed"]}
```

Use `sandbox` for a development entitlement and `production` for a production entitlement.
Omitting `kinds` selects approval, question and failure alerts. Include `completed` to opt
into completion alerts. Repeat the PUT to replace this installation's token or choices.
Before sign-out, or when notifications are disabled, send an authenticated
`DELETE /api/v1/push/installations/{installation-uuid}`. Both operations return 204. Unregistration also works while the feature flag is off.

The relay holds an alert back while someone is using an app on the account, which each client
(web, desktop and iOS) reports as a [presence lease](docs/contract.md#presence-leases). Set
`OUTPOST_FEATURE_PRESENCE_ONLY=true` once the clients that report leases are out: until then
an app's open connection holds alerts back as well, whether or not anyone is looking at it.

While someone is using an app, an approval or question waits 10 seconds for the app to say it
showed them the request ([contract](docs/contract.md#alerts-seen-in-an-app)). If no app does,
the phone is alerted. With nobody in an app but someone at a computer where the desktop app
shows a system notification, the wait is 20 seconds, for them to open it. A request that was seen alerts the phone once if it is still not
answered when the person stops using Outpost, or 15 minutes after it was seen. An answer in
between takes the alert back. A note an agent sends itself (`notify_operator`) follows the
[same rules](docs/contract.md#notes-from-an-agent), and a relay without Apple push accepts
one while an app is in use.

A question push carries a generic `aps.alert`, `attention: "question"`, and an optional opaque
`sessionId`. Open the session or Activity and read the pending question over the encrypted channel.
The future `ask_operator` tool can use the existing session request of kind `question` to trigger
this alert. The native app implements the permission prompt, installation registration and
notification tap handler. See the [public notification guide](https://agentoutpost.app/docs/notifications/)
for the differences between iOS, web and desktop routing.

## Capture CLI messages on your machine

Run `outpost-host config --wire-log=true` on the machine running Claude Code or Codex to start capture. Run `outpost-host config --wire-log=false` to stop. The running host picks up the setting within about a second, including for sessions already open. The setting persists across restarts.

You can also edit `~/.config/outpost-host/config.json` directly. If you set `OUTPOST_CONFIG_DIR`, use that directory for both the command and the host. With `XDG_CONFIG_HOME`, the default directory is `$XDG_CONFIG_HOME/outpost-host`.

```json
{ "wireLog": true }
```

The file takes precedence over the startup setting. Remove the key or file to use the startup setting again (`outpost-host run --wire-log` or `OUTPOST_WIRE_LOG=1`, otherwise off).

Capture records new messages in both directions, including while your browser is closed. Each session gets a private daily file at `wire-logs/YYYY-MM-DD.<session-id>.jsonl` in the same directory. Each line contains a UTC timestamp, the session ID, the direction (`in` from the CLI or `out` to it), and the raw message. Outpost keeps the files on this machine and clears files older than the seven most recent UTC dates while the host is running.

## Explore the project

| If you want to | Start here |
| --- | --- |
| Follow a message from browser to host | [Browser transport](web/src/outpost), [Noise protocol and record format](internal/securechannel), [host trust and grants](internal/host/peer) |
| Work on the relay or either coding CLI | [Relay server](internal/server), [Claude Code and Codex adapters](internal/host/harness), [host RPC contract](wire/host.openrpc.json) |
| Monitor connections and relay traffic | [Relay telemetry](AGENTS.md#telemetry) |
| Run your own MCP service | [MCP service](AGENTS.md#mcp-service), [service entry point](cmd/outpost-mcp) |
| Install a released build or manage host updates | [GitHub releases](https://github.com/andyjmorgan/outpost/releases), [software updates guide](https://agentoutpost.app/docs/updates/) |
| Add a feature flag, or let people opt in or out of one | [Feature switches](AGENTS.md#feature-switches) |
| Ship a new host agent without a server deploy | [Shipping an agent](AGENTS.md#shipping-an-agent): publish, pin a canary, set the target |

To run the Go and browser tests after building the local app, install tmux and run the following from the repository root. The browser suite uses stand-in coding CLIs.

```sh
go test ./...
(cd web && npx playwright install chromium)
node web/tests/e2e.mjs chromium
```

After you change the [host RPC contract](wire/host.openrpc.json), regenerate its Go and TypeScript code and commit the result. This needs Node, for a pinned quicktype. CI fails when the generated files are stale.

```sh
go generate ./internal/host/wire
```

Two extensions shape the Go types only. `"x-go-ordered": true` on a schema keeps its fields, and those of objects defined inside it, in the document's order, so the JSON the host writes keeps its key order; without it the fields are sorted by name. `"x-go-omitzero": true` on an optional array tells `[]` apart from absent. Free-form objects become `json.RawMessage` in Go. An enum becomes a named string type in Go, with its constants named `<Type><Value>` (`SessionStatusIdle`), and a union of string literals in TypeScript. Neither checks a value as it decodes, because enums are open (see `docs/contract.md`).

The host agent and wire contract originated in `andyjmorgan/DonkeyWork-Sandbox` at commit `5db4ed95`. Outpost keeps its own host configuration in `~/.config/outpost-host`.

## License

Outpost is open source under the [MIT License](LICENSE). Third-party components retain their own licenses.
