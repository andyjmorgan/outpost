<picture>
  <source media="(prefers-color-scheme: dark)" srcset="web/public/brand/outpost-dark.svg">
  <img src="web/public/brand/outpost-light.svg" alt="Outpost icon" width="80">
</picture>

<a id="outpost"></a>

# Agent Outpost

[Open source](LICENSE) · [End-to-end encrypted](#what-end-to-end-encryption-protects) · [Hosted in Ireland](https://agentoutpost.app/privacy/)

Run Claude Code, Codex, Gemini, Grok, OpenCode or Pi on your own machines. Start a task at your desk, review the diff on your phone and pick up the same conversation in a browser. Your agent keeps working when you close the app.

[Web console](https://dash.agentoutpost.app/) · [Desktop app](https://agentoutpost.app/docs/desktop/) · [iPhone and iPad](https://apps.apple.com/us/app/agent-outpost/id6842008701) · [Quickstart](#start-your-first-session) · [Run locally](#run-outpost-locally)

<picture>
  <source media="(max-width: 560px) and (prefers-color-scheme: dark)" srcset=".github/readme/activity-phone-dark.png">
  <source media="(max-width: 560px)" srcset=".github/readme/activity-phone-light.png">
  <source media="(prefers-color-scheme: dark)" srcset=".github/readme/activity-dark.png">
  <img src=".github/readme/activity-light.png" alt="Activity shows Claude Code waiting for approval on a MacBook while Codex and Gemini work on two other machines.">
</picture>

## Why I built Outpost

I already had my projects organised in folders and Git repositories. I wanted to use Claude Code for one task and Codex for the next without setting up each project twice.

I wanted to approve a command from my phone and keep it private from whoever ran the relay. Today I run the Outpost relay in Ireland. It forwards your encrypted session without the keys to read it.

[Andrew Morgan](https://agentoutpost.app/#why-outpost)

## Start your first session

The Outpost host runs your coding tools and stores your session history. Install it on each computer where you want agents to work. Keep that computer online while you're away.

1. On macOS, Linux or Windows, install a [supported command-line tool](https://agentoutpost.app/docs/#prepare-your-machine). Sign in and try a prompt in the terminal.
2. Sign in to the desktop app and install the host when prompted. Or open **Machines → Add** in the [web console](https://dash.agentoutpost.app/), run the command on the host computer and follow the sign-in link with the same account.
3. Choose **Activity → New**. Select the machine, coding agent and project folder. For a Git repository, **New worktree** gives the session its own branch and working directory.
4. Check the permissions before you start. **Full access** lets an agent run commands and edit files without asking. Send a first prompt like “Run the tests and explain the first failure.”

For Gemini, use Antigravity CLI. For [OpenCode](https://agentoutpost.app/docs/opencode/) or [Pi](https://agentoutpost.app/docs/pi/), enable the tool under **Preferences → Labs** before starting a session.

Open **Activity** on another device with the same account. Select the session to read the result, ask a follow-up or answer a request.

[Installation and troubleshooting](https://agentoutpost.app/docs/) · [Grok CLI setup](https://agentoutpost.app/docs/grok/) · [Set up notifications](https://agentoutpost.app/docs/notifications/) · [Use the web console](https://agentoutpost.app/docs/web-console/)

## Work across projects and machines

| What you want to do | How it works |
| --- | --- |
| [Continue a terminal conversation](https://agentoutpost.app/docs/import-sessions/) | Close the conversation in a supported CLI, then import it from **Machines**. The project stays on its original host. |
| [Review an agent's work](https://agentoutpost.app/docs/session-canvas/) | Open **Changes** to inspect the diff. Ask the agent to show a screenshot or draw a diagram in the conversation. |
| [Work with files](https://agentoutpost.app/docs/files/) | Upload a reference image, download a report or use a [terminal](https://agentoutpost.app/docs/terminal/) on the host. |
| [Hand work to another machine](https://agentoutpost.app/docs/teamwork/#continue-a-coding-session-on-another-machine) | With **Agent migration** enabled in Labs, `/handoff` starts a new session from a verified Git commit and a summary. Local processes and credentials stay behind. |
| [Choose an agent by usage](https://agentoutpost.app/docs/usage/) | **Most headroom** suggests a coding tool based on how much allowance you have left and when it resets. |

### Give an agent a recurring job

Under **Agents → Add**, give a [named agent](https://agentoutpost.app/docs/agents/) a home machine, a model and standing instructions. It keeps its conversation between assignments. For example, schedule a reviewer to run every morning with this brief.

> Review yesterday's changes to the API. Flag any behaviour changes that lack a test. Give me the file and line for each finding. Leave the working tree clean.

Check the agent's permissions before scheduling it. New named agents default to **Full access** where available. Scheduled runs use the saved permissions.

You can also [ask agents to work together](https://agentoutpost.app/docs/teamwork/). Have Codex implement a change, then ask Claude Code to review the same commit. To let agents reach another machine, confirm their access in **Preferences → Device security**.

## What end-to-end encryption protects

Each host opens an outbound connection to the relay, so you can keep inbound ports closed. Your device and the host encrypt prompts, replies, diffs and terminal traffic end to end. Only they hold the session keys.

![The browser and host exchange encrypted session traffic through the relay.](.github/readme/encrypted-session.png)

| Component | What it can see |
| --- | --- |
| Your host | The project files and coding tools. Outpost keeps the conversation history in a local SQLite database. |
| Outpost Cloud | Account and machine details, connection times and traffic volume. The relay cannot decrypt session content. |
| Your model provider | The prompts and project context your coding tool sends under your account and settings. |

Outpost's servers, account database and database backups run in Ireland. Other providers may process data elsewhere. Outpost does not sell your data, show ads or use your data to train AI models.

The service keeps operational logs and metrics. Reporting messages that Outpost cannot display is opt-in. Those reports describe field names and types and exclude message content.

Automatic phone alerts tell you when a session needs approval. Open the app to read the command over the encrypted channel. If an agent sends a custom note, Outpost receives the text and passes it to Apple for push delivery when enabled.

[Privacy policy](https://agentoutpost.app/privacy/) · [How encryption and device trust work](https://agentoutpost.app/docs/security/)

<details>
<summary>How devices connect and reconnect</summary>

On first connection, the browser remembers the host's public key supplied by the relay. The host checks a signed identity token binding the account to the browser's key. Later connections use the remembered keys for a mutual Noise handshake. This relies on the identity provider, the first host key and the server that delivers the browser's JavaScript.

The web console shares one relay connection across machines. Each host has a separate encrypted channel and keys. After a short interruption the host can [replay just the missed events](docs/contract.md#5-client-api) or send a fresh snapshot. A compatible desktop app and host on the same computer can communicate [directly on that machine](https://agentoutpost.app/docs/desktop/#connect-to-the-host-on-this-computer).

</details>

## Start a session from GitHub

You can use an existing checkout without connecting GitHub. To [start from a remote repository](https://agentoutpost.app/docs/github/), connect GitHub under **Preferences → Integrations**. In **New session**, select **Work in → GitHub**. Pick a repository and starting branch, then name your new branch.

The host clones the repository into `~/outpost/repos/<owner>/<name>` on first use. It fetches the branch each time and creates a new worktree. Pushes use the host's own Git credentials.

<details>
<summary>GitHub token storage and server configuration</summary>

Outpost stores your GitHub token encrypted with a server-held key. The server can use it to list repositories and branches. A host must prove its key before it can request the token for a clone or fetch. It passes the token to that Git command in the environment and never saves it in the checkout.

**Disconnect** removes the stored token and asks GitHub to revoke the grant. If GitHub cannot confirm revocation, remove the grant under **GitHub Settings → Applications** too.

On your own server, set `OUTPOST_FEATURE_GITHUB=true`. Create a GitHub OAuth app with the callback URL `https://<your server>/api/v1/github/callback`. Set `OUTPOST_GITHUB_CLIENT_ID` and `OUTPOST_GITHUB_CLIENT_SECRET`. Set `OUTPOST_GITHUB_CALLBACK_URL` only if the server cannot determine its public address from the request. The app requests the `repo` scope to clone private repositories.

</details>

## Connect an MCP client

Ask ChatGPT, Claude or another [Model Context Protocol (MCP) client](https://agentoutpost.app/docs/mcp/) which sessions need your attention.

1. In a browser your host trusts, open **Preferences → Outpost MCP**. Turn on **Allow MCP** for read access.
2. Add `https://mcp.agentoutpost.app/mcp` to your client and sign in with the same Outpost account.
3. Ask “Which sessions are waiting for me?” Turn on **Allow steering** only if you want the client to act on your machines.

These settings apply to all your machines, including ones you add later. Hosted clients signed in to your account share one MCP key. The hosted MCP service decrypts the information it returns to them. Once you grant steering access, the service does not ask you to approve each action.

| Access | What a connected client can do |
| --- | --- |
| Allow MCP | List sessions and recent folders. Read messages, step summaries, pending requests and usage limits. |
| Allow steering | Also read tool output and diffs, send instructions, answer requests and manage sessions, named agents and schedules. A client can start a full-access session and run arbitrary commands. |

<details>
<summary>How hosted and local MCP access differ</summary>

![A trusted browser enables MCP. The host fetches the account's public key and sends encrypted session data to the MCP service.](.github/readme/mcp-access.png)

Only a browser the host already trusts can change hosted MCP access. The relay cannot read the encrypted channel between the host and the MCP service. The delegated key cannot directly open files or terminals or change access settings.

Sessions running in Outpost get `outpost-local` on their own machine without a separate sign-in. The hosted MCP switches do not restrict these local tools. [Device security](https://agentoutpost.app/docs/security/#confirm-access-between-machines) controls access to other machines.

Both services support [creating and editing named agents](https://agentoutpost.app/docs/agents/#manage-an-agent-through-mcp). Use `agent_create` to set a working folder and model. For changes, call `agent_profile` with `action: "get"`, then `action: "set"` with the returned `revision` and the fields to change. Omit a field to keep it. Use `folder: ""` for the host user's home or `model: ""` for the coding tool's default.

Changing folders requires **Preferences → Labs → Agent migration** and an idle agent. The host must support `agents.profileSettings`. Job, icon, coding tool, permission mode and plan have separate editing rules.

</details>

### Answer MCP requests in the session

Tools can [ask for input or a sign-in](https://agentoutpost.app/docs/sign-ins-and-requests/) during a session. In Claude Code or Codex, check the destination, open the link, then choose **I’m done, continue** when you return. Codex can also show forms.

<details>
<summary>View a sign-in request and reload tool settings</summary>

<img src=".github/readme/mcp-sign-in.png" width="520" alt="A GitHub sign-in request shows the destination and controls to open the link, continue or decline.">

After adding a tool server, skill or plugin on the host, choose **Reload harness** from the session menu. Once the session is idle, Outpost restarts the coding CLI and resumes the conversation with the new settings.

</details>

## Check the host agent's release keys

The host verifies an Ed25519 signature over the release version and `SHA256SUMS` before installing an update. The first install trusts the server you ran the installer from. Run `outpost-host status` and compare the `release keys:` line with these fingerprints.

| Key | Fingerprint | Public key (base64) |
| --- | --- | --- |
| current | `SHA256:YYoY52tXMTPrcErikKhz1CQw6weTh6Sj8vE1QH3E/b4` | `nLjHpUpxtsueePZ3FUWsGU6/cDJM41LolO3bcqRmAf0=` |
| next | `SHA256:IjhLhbkW+hxDdEzoZy6czoZwOgRZFLGmIYcf3ApB1fo` | `4JTRPFez1Q/MxJ3zIqUwap/71XIzNhblBwrlMuh9X0Q=` |
| recovery | `SHA256:1HzuOodgairRV0KhNWPH3mtFsf2f9/RLY/Fs6hr3nMQ` | `twiyZyrF3L10jMjtIo+SM2iYmohT1jlA91LJvO1kDoM=` |

To check the binary too, compare `sha256sum ~/.local/bin/outpost-host` with the `SHA256SUMS` of the [GitHub release](https://github.com/andyjmorgan/outpost/releases) that `outpost-host version` names. [AGENTS.md](AGENTS.md#signed-releases) explains the signature and how the keys rotate.

## Run Outpost locally

For a local development setup, use Go 1.26.4 and Node.js 22 LTS. In the first terminal, build the server and host from the repository root and start the server on loopback.

```sh
go build -o bin/ ./cmd/outpost ./cmd/outpost-host
bin/outpost --dev --addr 127.0.0.1:8080
```

In a second terminal, start the web client. Vite forwards API and socket requests to `127.0.0.1:8080`.

```sh
cd web && npm ci && npm run dev
```

In a third terminal at the repository root, start the host agent. This gives the local demo its own state directory.

```sh
OUTPOST_CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/outpost-host-dev" \
  bin/outpost-host run --insecure-no-auth --hub ws://127.0.0.1:8080/api/v1/hosts/connect
```

Open [the local Outpost app](http://localhost:5173). This setup skips Outpost sign-in. Keep it on loopback and use a coding CLI you’ve signed in to on this machine. To preview a production build, run `npm run build && npx vite preview` in `web/`.

## Explore the project

| If you want to | Start here |
| --- | --- |
| Follow a message from browser to host | [Browser transport](web/src/outpost), [Noise protocol and record format](internal/securechannel), [host trust and grants](internal/host/peer) |
| Work on the relay or a coding tool | [Relay server](internal/server), [Coding tool adapters](internal/host/harness), [host RPC contract](wire/host.openrpc.json) |
| Build the desktop or iOS app | [Desktop build](AGENTS.md#desktop-app), [iOS build](AGENTS.md#ios-app) |
| Build the public site and guides | [Site README](site/README.md) |
| Monitor connections and relay traffic | [Relay telemetry](AGENTS.md#telemetry) |
| Run your own MCP service | [MCP service](AGENTS.md#mcp-service), [service entry point](cmd/outpost-mcp) |
| Install a released build or manage host updates | [GitHub releases](https://github.com/andyjmorgan/outpost/releases), [software updates guide](https://agentoutpost.app/docs/updates/) |
| Add a feature flag, or let people opt in or out of one | [Feature switches](AGENTS.md#feature-switches) |
| Ship a host update without deploying the server | [Publish a release, try it on one machine and set the target](AGENTS.md#shipping-an-agent) |

<details>
<summary>Run tests and regenerate the wire types</summary>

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

Two extensions shape the Go types only. `"x-go-ordered": true` on a schema keeps its fields, and those of objects defined inside it, in the document's order, so the JSON the host writes keeps its key order. Otherwise the fields are sorted by name. `"x-go-omitzero": true` on an optional array tells `[]` apart from absent. Free-form objects become `json.RawMessage` in Go. An enum becomes a named string type in Go, with its constants named `<Type><Value>` (`SessionStatusIdle`), and a union of string literals in TypeScript. Neither checks a value as it decodes, because enums are open (see `docs/contract.md`).

</details>

<details>
<summary>Configure Apple push on your own relay</summary>

## Configure Apple push on the relay

On your own relay, Apple push is off by default. Enable Push Notifications for the Apple App ID,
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
`OUTPOST_FEATURE_PRESENCE_ONLY=true` once all your clients report leases. Until then, an open
connection also holds alerts back, even when nobody is using the app.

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
See the [public notification guide](https://agentoutpost.app/docs/notifications/)
for the differences between iOS, web and desktop routing.

</details>

<details>
<summary>Capture and retain local CLI logs</summary>

## Capture CLI messages on your machine

On the host, run `outpost-host config --wire-log=true` to start capture. Run `outpost-host config --wire-log=false` to stop. The setting applies to open sessions within about a second and persists across restarts.

Raw messages can contain sensitive data. The logs stay on the host. Review them before sharing.

You can also edit `~/.config/outpost-host/config.json` directly. If you set `OUTPOST_CONFIG_DIR`, use that directory for both the command and the host. With `XDG_CONFIG_HOME`, the default directory is `$XDG_CONFIG_HOME/outpost-host`.

```json
{ "wireLog": true }
```

The file takes precedence over the startup setting. Remove the key or file to use the startup setting again (`outpost-host run --wire-log` or `OUTPOST_WIRE_LOG=1`, otherwise off).

Capture records new messages in both directions, including while your browser is closed. Each session gets a private daily file at `wire-logs/YYYY-MM-DD.<session-id>.jsonl` in the same directory. Each line contains a UTC timestamp, the session ID, the direction (`in` from the CLI or `out` to it), and the raw message (`rawBase64` for invalid UTF-8). Outpost keeps the files on this machine and clears files older than the seven most recent UTC dates while the host is running.

</details>

The host agent and wire contract originated in `andyjmorgan/DonkeyWork-Sandbox` at commit `5db4ed95`. Outpost keeps its own host configuration in `~/.config/outpost-host`.

## License

Outpost is open source under the [MIT License](LICENSE). Third-party components retain their own licenses.
