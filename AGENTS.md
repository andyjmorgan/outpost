# Outpost: notes for agents

Read the [README](README.md) first. This file holds the standing rules and facts for working on
Outpost. How to use the product is on the public site (`site/src/content/guides/`). The wire
contract between clients, relay and host is [docs/contract.md](docs/contract.md). Where a doc and
the code disagree, the code is right.

Don't add design notes, to-do lists or parked ideas to the repository. They go to Obsidian.

## Before you push

CI fails on any of these (see `.github/workflows/ci.yml`):

    gofmt -l cmd internal        # must print nothing
    go vet ./...
    go test ./...
    cd web && npm run build && npm test   # when web/ or wire/ changed

Changed `wire/host.openrpc.json`? Run `go generate ./internal/host/wire` and commit the result.
Postgres tests run only with `OUTPOST_TEST_DATABASE_URL` set to a scratch database.

CI runs only the checks for what a change touched: Go code and the wire contract get Go tests
(also on Windows for `internal/host/...`) and the browser tests; `web/` gets the web build, unit
and browser tests; the server and web images are built and run when what goes into them
changes. A change to `ci.yml` runs everything.

### The release note

Every pull request description carries a release note: what changes for the person using
Outpost, in one line (140 characters at most), in their words. CI fails without it
(`.github/workflows/release-note.yml`), and checks again when the description is edited.

    ## Release note
    Enter in the folder picker's path field opens the typed folder.

- Say what the person sees, not what the code does. Not "Refactor FolderPanel key handling".
- Start with where when it is not everywhere: "iOS: the app icon counts the Inbox."
- Nothing a person would notice (docs, CI, tests, refactors): write `none`.
- These lines are shown as they are in the desktop app's update dialog and notification and in
  Sparkle's update window, so no pull request numbers, no names and no Markdown.
- `gh pr create --body` does not use the template: write the section yourself. When a pull
  request grows a second change a person would notice, rewrite the note to cover both.

`internal/releasenotes` reads the note. The desktop release collects the notes of the pull
requests since the desktop release before that changed what the app ships, for its GitHub
release and for `changes` in the catalog (see Desktop app).

## Design system

The interface has one look, in Boring light and Boring dark.
[docs/design-system/](docs/design-system/README.md) is the standard: the rules, the tokens and a
note per component. It is a text copy of the design system the owner keeps as a Claude artifact,
exported on 2026-12-09 and kept current by hand since.

- New and changed interface follows it, on the web and on iOS. Where it is ahead of the code, it
  is the target.
- A design decision is the owner's. Show it as a picture in both themes before asking.
- Write a decision into `docs/design-system/` in the change that makes it, list it under "Ahead
  of the design system" in the README there, and add a check to `web/src/designRules.test.ts`
  where a search can check it. Make no other edits to the copy; a new export replaces it, and must
  carry everything on that list.
- On the web, style through the existing Tailwind utilities and tokens. Don't add hex values or
  new CSS variables.

## Feature switches

Clients read switches from `GET /api/v1/features` (`{"name": true}`, absent is off) and hide what
is off: `useFeature`/`<Feature>` on the web, `relay.features()` on iOS. `client_mux` is always
reported true and `OUTPOST_FEATURE_CLIENT_MUX` is ignored.

- **For everyone:** `OUTPOST_FEATURE_<NAME>=true` (or `1`, `on`, `yes`), or `=false` (`0`, `off`,
  `no`). Without a setting a switch is off, unless `featureDefs` gives it a default.
- **Defaults and per-user:** define the switch in `featureDefs` (`internal/server/features.go`):

  ```go
  "new_composer": {PerUser: true, EnabledByDefault: false, Label: "New composer", Description: "…", Reload: false},
  ```

  `PerUser` lists it under Preferences → Labs on web and iOS. `EnabledByDefault` false makes it
  opt-in, true opt-out. `Reload` says the apps only read it at start-up.
- **The environment wins.** Setting `OUTPOST_FEATURE_<NAME>` forces a per-user switch for
  everyone and removes it from Labs (a kill switch). Remove the setting and earlier choices apply
  again.
- **Storage:** choices are kept in the account's preferences under `features`, so they follow the
  person to every device. Only `GET /api/v1/features/options` and
  `PUT /api/v1/features/options/{name}` (`{"on": true|false|null}`, null is back to the default)
  read and write them; `PUT /api/v1/preferences` refuses the key.
- `GET /api/v1/features` with a token answers with that person's values; without one (the
  sign-in page), with everyone's.
- **On the server:** `s.Features.On(name)` knows only the environment and defaults. Check a
  per-user switch with `s.featureFor(ctx, owner, name)`.

## Releases

Every push to `main` that changes the server or the agent publishes a signed release
`v0.1.<commits on main>` (`git rev-list --count HEAD`) to GitHub Releases and to the R2 bucket
`outpost-releases`, under `v0.1.N/`. Nobody tags anything. A web-only change makes no release, unless
an earlier server or agent change on `main` is still unreleased (its run was cancelled or failed):
on `main` the changes job compares with the last release, not the previous push, so the next
passing push releases it.
Versions only grow; a run that finishes after a newer release publishes nothing. To start
`v0.2.x`, change `VERSION_BASE` in `ci.yml`.

A release carries `outpost-host-{linux,darwin}-{amd64,arm64}`,
`outpost-host-windows-{amd64,arm64}.exe`, `outpost-linux-amd64` (the server), `SHA256SUMS` and
`SHA256SUMS.sig`. The macOS host binaries are signed with the AndrewMorgan Ltd. Developer ID
(`NYG9V7955H`, identifier `app.agentoutpost.host`, hardened runtime, secure timestamp) and
notarized, using the `MACOS_CERT_*` and `ASC_KEY_*` secrets described under Desktop app.

### Images

**Nobody builds images.** The `outpost-builder` CronJob in the office cluster
(`clusters/office/applications/outpost-build` in the lab repo) builds the server and web images
from each `main` commit on GitHub. A commit is built once its CI run passed, its Release job
passed, or every required check passed or was skipped; a commit whose CI failed gets no images.
Images go to Nexus as `192.168.0.140:5555/outpost/{server,web}:<short sha>`, plus `:v0.1.N` for
a release commit. Digests are in ConfigMap `outpost-images` in namespace `outpost-build`:

    kubectl --context=office -n outpost-build get cm outpost-images -o jsonpath='{.data.latest\.md}'

**A roll is a digest bump in the lab manifests, not a build.** The builder pulls from GitHub
rather than CI pushing to the lab because the repo is public and a self-hosted runner would be
reachable from fork pull requests.

- **Server image:** compiles only the server, with `VERSION` set to the newest published, signed
  release at or before the commit. It downloads that release's agents, checks the signature and
  checksums, and bakes them into `/downloads` as the fallback the server offers. It carries no
  web client. By hand, only as a fallback: `docker build --build-arg VERSION=v0.1.N .` with the
  latest release (`gh release view --json tagName --jq .tagName`), since after web-only commits
  the commit count names a release that was never made.
- **Web image:** `PREVIOUS` is the builder's newest web image if the live `outpost-web` image is
  among its last nine builds, else the live image, so every image built since the last roll
  carries the live build and any of them can be rolled. See the next section.

### Signed releases

- The release job signs with Ed25519 over `outpost-release v1\n<version>\n<SHA256SUMS bytes>`, so
  a signature can't be replayed for another version. `SHA256SUMS.sig` has four lines:
  `outpost-release v1`, `version`, `key` (a label only) and `signature`.
- `internal/tools/releasesign` signs and checks. CI checks the new signature against the agent's
  built-in keys before it publishes.
- The agent trusts three keys in `internal/host/update/sign.go`: `current` (signs every release;
  GitHub secret `OUTPOST_RELEASE_SIGNING_KEY`, base64 of the 32-byte seed), `next` (planned
  rotation) and `recovery`. All three seeds are in Bifrost as
  `outpost-release-signing-{current,next,recovery}`. Only `current` is in GitHub. The README lists
  the fingerprints.
- **Rotating.** Make a new key pair and store it as the new `next` (the old `next` becomes
  `current` in Bifrost). In one PR, update `sign.go` (old `next` → `current`, the new key →
  `next`, keep `recovery`, drop the retired key), the README table and `sign_test.go`. Set the
  GitHub secret to the old `next` seed, then merge. Use `recovery` only if `current` and `next`
  are both lost or leaked, in a release that replaces both.

### Shipping an agent

**A new host agent ships without rebuilding or restarting the server.** The version machines are
offered is a setting in the server's database, not the server image. Every server process reads
it on each request. In a server pod:

    /outpost agent-release show
    /outpost agent-release pin <machine id or name> v0.1.N   # canary one machine first
    /outpost agent-release set v0.1.N                        # then every machine
    /outpost agent-release unpin <machine>
    /outpost agent-release clear                             # back to the image's release

On the office cluster that is `kubectl --context=office -n outpost exec deploy/outpost --
/outpost agent-release …`. Don't build or roll a server image just to ship an agent, and
remember that rolling a server image for a server change doesn't change the target either.
`set` and `pin` refuse a release that isn't in R2 or doesn't verify (`--no-check` skips that
check, and the servers still refuse to serve it). A pinned machine updates within four hours, or
at once with `outpost-host update` on it. Machines never install an older or equal version, so
a bad agent is fixed by publishing a newer one.

For `/api/v1/agent/latest` and `/download/…` the server serves, in order: the machine's pin
(requests carrying the machine's own token and `X-Device-Id`), the target, the last target this
process served, the release in its image (`OUTPOST_DOWNLOADS`), then its own version from R2.
Releases are fetched from `OUTPOST_AGENT_RELEASES_URL/<version>/`, verified against the same
built-in keys, and cached in `OUTPOST_AGENT_CACHE` (default `/tmp/outpost-agent-releases`, about
100 MB each). With a read-only root filesystem, mount an `emptyDir` at `/tmp`. If R2 is down the
server keeps serving what it served. Enrolment and `install.sh` never depend on R2.

**R2 settings.** GitHub variables `R2_ACCOUNT_ID`, `R2_BUCKET` (`outpost-releases`) and
`OUTPOST_AGENT_RELEASES_URL` (the bucket's public URL), and secrets `R2_ACCESS_KEY_ID` and
`R2_SECRET_ACCESS_KEY` (a token with Object Read & Write on that bucket only). Without them the
upload is skipped with a notice. To copy an older release in, `gh release download` its
`outpost-host-*`, `SHA256SUMS` and `SHA256SUMS.sig` and `aws s3 cp` them to `v0.1.N/` with
`--endpoint-url https://<account-id>.r2.cloudflarestorage.com`.

### How the agent updates

- A release build checks 45 seconds after starting, then every four hours (±20%). It follows its
  server by default, or GitHub Releases with `OUTPOST_UPDATE_SOURCE=github` (and
  `OUTPOST_UPDATE_REPO`, plus a token for a private repo). Either way the signature decides.
- It refuses a release unless the signature is from a built-in key for exactly the version
  offered, and checks the binary against the signed `SHA256SUMS` and that it reports that version.
- A session waiting on the person holds the restart back indefinitely; a running turn or a
  background task (shell or sub-agent) holds it for up to 12 hours. After a restart only a
  question can still be answered (as a message).
- It keeps the old binary as `outpost-host.prev` (`.prev.exe` on Windows, where the new binary is
  started under the same scheduled task and waits for the old process to go).
- **Probation.** A new version that starts more than three times, or runs five minutes, without
  connecting is rolled back to `.prev`, and automatic updates skip it until something newer
  ships. The record is `update.json` in the state directory.
- Development builds (`dev` or a commit hash) never update. `OUTPOST_UPDATE=off` at install or
  `run --no-update` turns updates off. Only https, except to this machine.

## Deploying the web client

The web client ships in its own image, `outpost/web` (`Dockerfile.web`, served by
`outpost-web` and `internal/webapp`), apart from `outpost/server`. Rolling web pods moves no
socket; rolling the server drains each pod and moves its machines.

- **Routing** on `dash.agentoutpost.app` is split by path at the Cloudflare tunnel: `/api/…`,
  `/install.sh`, `/install.ps1` and `/download/…` go to the server, everything else to the web pods. The browser
  sees one origin. The same split is in `web/vite.config.ts` and `web/tests/front.mjs`. A new
  server path outside `/api/` must be added to all three and the tunnel, so keep server routes
  under `/api/`.
- `outpost-web` answers `404` for the server's paths rather than `index.html`, serves `/assets/`
  as immutable and `index.html` with `no-cache`, and probes on `/livez` and `/readyz`. The
  server's `/healthz` and `/readyz` are for the kubelet only.
- **The preview frame.** `/preview-frame.html` is the one page that does not get the client's
  headers. It shows HTML an agent wrote (`web/src/session/HtmlPreview.tsx`), so `internal/webapp`
  sends it `PreviewFramePolicy`: sandboxed without `allow-same-origin`, no connections, and only
  the public libraries a Claude artifact may load. Never draw a machine's HTML anywhere else.
  The client opens it only for an artifact's Preview, with the per-user Labs switch
  `claude_artifacts` on (off by default); with it off, artifact calls are ordinary tool steps.
  `node web/tests/html-preview.mjs chromium firefox webkit` checks it in a browser; run it after
  changing the frame, its policy or the client's own.
- **Old assets.** Each web image carries the hashed assets of its last `KEEP_BUILDS` builds
  (default 10), copied from the `PREVIOUS` image, so open tabs can still lazy-load chunks.
  `PREVIOUS` must chain back to the build browsers actually loaded; leaving it out makes every
  open tab offer a reload (`web/src/staleBuild.ts`) when it next lazy-loads a chunk.
- **Building** is automatic (see Images). Build args are `VERSION` (only names the build in
  `/web-builds`) and `PREVIOUS`. `Dockerfile.web` must copy only `/web` and `/web-builds` from
  `PREVIOUS`, never `/` (kaniko, used by CI, fails snapshotting `/proc`). By hand, only as a
  fallback, `docker build -f Dockerfile.web` with both args and the commit as the tag.
- When a change needs both images, roll the server first, then the client.
- **Rollback:** `kubectl -n outpost rollout undo deploy/outpost-web`, or redeploy the previous
  server image.
- Locally: `outpost --dev` plus `npm run dev` in `web/`, which proxies the server's paths to
  `127.0.0.1:8080`. `go run ./cmd/outpost-web --addr 127.0.0.1:8081 --web web/dist` tries the web
  server alone.

## Relay

The client socket and the relay's close reasons are in
[contract.md, section 14](docs/contract.md#14-the-client-socket-api-v2).

### Several processes

The relay runs as several identical processes behind one address.

- PostgreSQL holds which process has each machine (`devices.owner_pod`, `devices.conn_gen`); the
  newest connection wins. Losers hear through `NOTIFY` and recheck every 15 seconds.
- A client at a process that doesn't hold its machine is carried to the one that does over gRPC
  between processes (the mesh). Frames pass unread.
- Tickets, the directory, preferences and presence leases are in PostgreSQL. An alert waiting to
  be seen is held in memory by the process holding the machine's socket (lost if it crashes); a
  seen alert waiting for its answer is in `relay_kept_alerts`, taken once by whichever process
  polls it first.
- A machine silent for 75 seconds is taken for dead (the agent pings every 15).

| Setting | Flag | Environment | Default |
| --- | --- | --- | --- |
| Mesh listen address | `--mesh-listen` | `OUTPOST_MESH_LISTEN` | off |
| Address other processes dial | `--mesh-advertise` | `OUTPOST_MESH_ADVERTISE` | none |
| Wait after failing readiness | `--drain-settle` | `OUTPOST_DRAIN_SETTLE` | 5s |
| Time machines and clients get to move | `--drain-grace` | `OUTPOST_DRAIN_GRACE` | 30s |
| Client sockets per account, per process | `--max-client-sockets` | `OUTPOST_MAX_CLIENT_SOCKETS` | 64 (below zero: none) |
| Refuse new sockets from this % of the memory limit | `--memory-shed` | `OUTPOST_MEMORY_SHED` | 85 (`off` to turn off) |
| MiB held in queues for one account, per process | `--held-account` | `OUTPOST_HELD_ACCOUNT` | 64 (below zero: none) |
| MiB held in queues for all accounts, per process | `--held-process` | `OUTPOST_HELD_PROCESS` | 40% of the memory limit (below zero: none) |
| Close the heaviest channel past either | `--held-enforce` | `OUTPOST_HELD_ENFORCE` | on (`off`: counted and logged only) |

- Advertise the pod IP (`$(POD_IP):9443` from the downward API), not the service name. Keep the
  mesh port inside the cluster with a network policy that admits only relay pods.
- Near its memory limit (the cgroup v2 limit, else `GOMEMLIMIT`) a process answers new machine
  and client sockets with 503 and `Retry-After`, as a restarting one does, and keeps the ones it
  has, until use is five points under the threshold. It logs when that starts and stops.
- A process counts every byte it holds for a client or machine that has not taken it yet, in
  all three queues (for a client, for a machine from a client, and between machines), by
  account (`internal/server/held.go`). Past `--held-account` or `--held-process` it closes the
  heaviest channel of the account that is over, or of the heaviest account, with `backpressure`
  and drops what was queued for it. With `OUTPOST_HELD_ENFORCE=off` nothing is closed: the
  limits are counted (`held.over{outcome:logged}`) and logged. A stream holds at most 1 MiB at
  the relay for a client that is only slow.
- `terminationGracePeriodSeconds` must exceed settle plus grace (45+). `/readyz` must be the
  readiness probe. Roll one pod at a time (`maxUnavailable: 0`, `maxSurge: 1`).
- `OUTPOST_DATABASE_URL` must reach PostgreSQL directly or through a session-mode pooler:
  `LISTEN` doesn't work in transaction mode.
- Every process needs the same feature settings and the same `OUTPOST_DATA_KEY`
  (`openssl rand -base64 32`), which seals GitHub tokens and logins, machine names, APNs device
  tokens and mesh tokens in PostgreSQL (`internal/server/sealer.go`, `seal_store.go`). The
  server won't start without it; losing it means people reconnect GitHub, re-register their
  phones and rename their machines. A process writes names
  and device tokens sealed only once every live process can read them (`relay_pods.seals`),
  then seals the rows stored before.
- Schema changes apply at start under an advisory lock and are additive.

### Removing a machine's sign-in

`OUTPOST_FEATURE_REMOVE_ENDS_SIGNIN=true` (server-wide, off by default) makes removing a machine
end its Keycloak sign-in as well as its enrolment, and refuses that sign-in for new machines
(`internal/server/signin.go`, [contract.md, Removing a machine](docs/contract.md#removing-a-machine)).
It needs the account-deletion service account and either `OUTPOST_KEYCLOAK_HOST_CLIENT_UUID` or
`view-clients`. After turning it on, wait five minutes before removing a machine: until a machine's
next `host.auth` its sign-in is not recorded, and a sibling sharing it would not be seen.

### The web client's socket

`web/src/outpost/relay.ts` opens one socket, on first need, with a channel per machine. On
`relay.relocate`, close code 4411, or two `relay_moved` refusals in a row, it drops the socket and
redials each machine on a new one. Each socket attempt uses a fresh ticket, three tries, then
the dial fails as `host_offline`. On returning to the foreground, network change or a dial
unanswered for 8 seconds it sends `relay.ping` and gives up after 4. A machine that hasn't
answered a dial in 30 seconds is unreachable. Streams stay at most 1 MiB ahead of `stream.ack`
and attachments upload one at a time.

### Telemetry

The relay exports OTLP/HTTP metrics when `OTEL_EXPORTER_OTLP_ENDPOINT` (or
`OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, with `/v1/metrics`) is set; for Datadog use
`http/protobuf`, delta temporality and a 15000 ms interval. Service name `outpost`. The Datadog
dashboard to import is `internal/server/datadog-relay-dashboard.json` (it filters on
`service:outpost`). Metric names and their meanings are defined in `internal/server/telemetry*.go`:

- `outpost.devices.registered`, `outpost.relay.devices.connected`, `outpost.relay.users.connected`,
  `outpost.relay.client.{users,connections}` (by `client_type`), and
  `outpost.relay.websocket.{messages,bytes}` (by `channel` control/relay and `direction`).
- `outpost.relay.mux.{sockets,channels,dials}` for client sockets.
- `outpost.relay.mesh.*`, `host.closes` (by `reason`), `drain.*`, `draining`,
  `alerts.{held,kept}`, `recheck.corrections` and `events.listens` for several processes.
- `outpost.relay.memory.shedding` (1 while refusing new sockets near the memory limit) and
  `outpost.relay.memory.refusals` (by `kind` machine/client).
- `outpost.relay.held.bytes` (what the queues hold now, by `queue` client/machine/link),
  `outpost.relay.held.peak` (the most held at once since the last export, by `scope`: the
  `process`, and the one `account` holding most) and `outpost.relay.held.over` (by `limit`
  account/process and `outcome`: `closed` channels, or `logged` when the limits are not enforced).

A client is counted at the process that holds its machine, so summing over processes counts each
socket once; user gauges summed across processes can count an account twice. During a restart,
`drain.machines{outcome:closed}` should be zero and `host.closes{reason:fenced}` should rise by
the machines moved. `fenced` rising with no restart means two copies of one enrolment.
`recheck.corrections` steadily above zero means `NOTIFY` events are being lost.

## Desktop app

`desktop/` is the web client in a native window (Wails v3.1.0, Go). Its rules:

- A loopback server at the fixed address `127.0.0.1:47615` serves the built-in web client and
  proxies `/api/`, `/install.sh`, `/install.ps1` and `/download/` to `dash.agentoutpost.app`. The port is fixed
  because the web view's storage (browser key, sign-in) is keyed by origin.
- It refuses a Host other than `127.0.0.1:47615`, a foreign Origin, and `/desktop/…` requests
  without the `X-Outpost-Desktop` header. Every `/desktop/…` path except `enter` and `callback`
  also needs the per-launch key, set as an `HttpOnly` cookie by `/desktop/enter?key=…`.
- Proxied answers get `Content-Security-Policy: sandbox; default-src 'none'` and `nosniff`, and
  cookies are dropped both ways.
- Sign-in opens in the system browser and returns to `/desktop/callback`. The identity provider
  is built in (`DefaultIssuer`); the app refuses a `/api/v1/config` naming another. The realm's
  `outpost` client must allow `http://127.0.0.1:47615/desktop/callback`. Links open through
  `/desktop/open-link`.
- Wails' own runtime is unused: its asset server answers 404 to everything and the window denies
  every permission. The page reaches the app only through `/desktop/…`.
- After sign-in, if this computer has no enrolled host, the page offers to install one
  (`/desktop/local-host`, `desktop/hostinstall.go`). The app downloads the host from the server
  it already trusts, runs `enrol` (the device code stays in the window; the page asks the app to
  open the link), then `install`, so the host is a per-user service and not a child of the app.
  Not now is remembered in the page. An enrolled host that is not running is offered a start,
  which runs `install` again and does not sign in again.
- It talks to the host agent on the same computer directly over `/desktop/host`, piped to the
  agent's user socket (`internal/host/usersock`, `desktop/hostbridge.go`): the same Noise channel
  as through the relay, one channel per WebSocket. `web/src/outpost/hosts.ts` uses it for this
  machine and falls back to the relay only if it never opens. Live test:
  `OUTPOST_DESKTOP_LIVE=1 OUTPOST_DESKTOP_KEY=<key> go test -run TestLiveHostBridge -v .`.
- The page counts as in use only while the app says its window is showing and focused and there
  was input in the last 3 minutes (`/desktop/window`, `/desktop/events`; idle and lock readers in
  `desktop/idle_*.go`). Don't trust the web view's own visibility.
- **Build:** Go, Node 22, and on Linux `libgtk-4-dev libwebkitgtk-6.0-dev`. Build `web/`, copy
  `web/dist` into `desktop/frontend/dist`, then `go run .` in `desktop/`. Test builds take
  `-ldflags "-X main.controlPlane=… -X main.issuer=… -X main.catalogURL=…"`. Package with
  `scripts/package.sh <darwin|linux|windows> <version>` (needs `wails3` v3.1.0).
  macOS packaging fetches checksum-pinned Sparkle 2.10.1 and builds with `-tags sparkle`.
  Plain `go run` and `go test` need no framework and have no macOS updater. To test the bridge,
  run `scripts/sparkle.sh`, then `DYLD_FRAMEWORK_PATH="$PWD/.sparkle" go test -tags sparkle ./...`.
  `catalogURL` is for the Windows/Linux updater; macOS's feed is `SUFeedURL` in
  `desktop/build/darwin/Info.plist`.
- The `.deb` and `.rpm` install an AppArmor profile that only allows user namespaces, which
  WebKitGTK needs on Ubuntu 24.04+. CI checks this (`scripts/smoke-linux.sh`).
- **Releases:** `.github/workflows/desktop.yml` publishes `desktop-v0.1.N` (never marked latest),
  signed with the same release key and message as the agents. It then uploads to R2 under
  `desktop/v0.1.N/` and writes `desktop/latest.json` and `desktop/appcast.xml` after verifying
  everything they name. Publishing is serialized and neither pointer moves to an older release.
  The catalog format is `internal/desktoprelease`. Its `changes` are the release notes (see
  The release note): the Windows and Linux update dialog shows the first few with a Release
  notes button that opens the GitHub release, the update notification shows the first, and the
  appcast carries them as Sparkle's plain-text release notes. The catalog is not signed, so they are shown
  as plain text and only a page under the project's GitHub releases is opened. The bucket needs a CORS rule allowing `GET` and
  `HEAD` from `https://agentoutpost.app` for the site's download section.
- **macOS** is signed with the AndrewMorgan Ltd. Developer ID (NYG9V7955H) and notarized. Secrets:
  `MACOS_CERT_P12`, `MACOS_CERT_PASSWORD`, `ASC_KEY_P8`, `ASC_KEY_ID`, `ASC_ISSUER_ID`. The
  certificate expires 4 January 2028 and is in Bifrost as
  `apple-developer-id-application-outpost{,-key}`. Windows and Linux are unsigned.
- **macOS updates** use Sparkle's standard controller, started after the application launches.
  It checks every six hours and offers installation and relaunch, with a manual check in the
  Outpost application menu and tray. `OUTPOST_UPDATE=off` and development versions disable it.
  The old Go updater runs only on Windows and Linux. Older Mac apps need one final disk-image
  installation to get Sparkle.
- **Sparkle signing:** `desktopcatalog -appcast appcast.xml` signs the notarized disk image's
  exact bytes with the existing `OUTPOST_RELEASE_SIGNING_KEY` (Ed25519). Sparkle verifies it
  before extraction using `SUPublicEDKey` in `desktop/build/darwin/Info.plist`. Update that key
  when rotating the release's `current` key; `TestSparkleReleaseKey` checks they match. Keep the
  same Developer ID when rotating the Ed25519 key: a signed disk image lets Sparkle validate
  that transition. Packaging signs Sparkle's helpers and framework before the app. CI checks
  the native bridge and signature compatibility with Sparkle's own `sign_update` tool.

## MCP service

`cmd/outpost-mcp` lets claude.ai or any MCP client reach the account's machines. The tool
descriptions are the reference for what each tool takes.

- **Two levels.** Allow MCP gives the account's MCP key `view`. Allow steering adds `steer` and
  `terminal`, because a key that can steer can already start a full-access session. There is no
  third level. On top of its scopes the host checks every call against `GrantMethods`
  (`internal/host/peer`): no terminals, processes, raw CLIs, files, git, `admin`, `grants.list` or
  `mcp.set`.
- **Only a trusted browser grants access.** A browser holding `admin` calls `mcp.set` on each
  machine. The machine fetches the key itself from its configured MCP service
  (`GET /mcp/key?account=<sub>`), never from the browser or relay. The stored setting alone can
  only take access away. Each change has a server-issued `mcpRevision`; machines refuse older
  ones. One delegated key per machine, no expiry.
- **Keys without state.** The account key is `HKDF-SHA256(OUTPOST_MCP_SECRET, "outpost-mcp/2", sub)`.
  Rotating the secret changes every key; machines take the new one when a browser next applies
  the setting.
- An answer given through the service is recorded as `resolution.by: delegate`, decided by the
  key it arrived under.
- The service forwards the client's token to the server, so the server needs
  `OUTPOST_ACCEPT_OTHER_CLIENTS=true`. Each tool call opens a fresh `KK` channel per machine.
- Config: `OAUTH_ISSUER`, `OAUTH_AUDIENCE` (`outpost`), `OAUTH_SCOPES`, `OAUTH_REQUIRED_SCOPE`
  (`mcp:outpost`, a realm default-optional scope whose mappers add the MCP URL and `outpost` to
  `aud`), `MCP_PUBLIC_URL`, `OUTPOST_URL`, `OUTPOST_WEB_URL`, `OUTPOST_MCP_SECRET` (32+ bytes,
  hex), `ADDR`. Copies share the secret.
- **`outpost-local`** is a stdio bridge (`outpost-host mcp --socket`) to a 0600 per-user socket;
  only processes under a session the agent started may connect. Calls on the machine itself are
  always allowed; the session's permission mode decides what it may do unasked.
- **Machine to machine** goes over Noise IK through the relay. The relay checks both machines are
  the account's; the target checks the caller's level (View or Steer). A machine acts on another
  only after a signed-in browser confirmed it (`machines.set`), using the lower of the two levels
  and only while the relay lists the same key. The relay can lower or drop, never add or raise.
- Server kill switches: `OUTPOST_LOCAL_MCP=off` and `OUTPOST_SIBLING_ACCESS=off`. A self-hosted
  machine points at its own service with `OUTPOST_MCP_URL`.

## Claude Code's entrypoint

The host starts Claude Code with `CLAUDE_CODE_ENTRYPOINT=sdk-py`, whatever the environment
carries. Setting `OUTPOST_CLAUDE_ENTRYPOINT` in the environment sessions run in replaces that
value on that machine (`internal/host/harness/claudecode/runtime.go`); the setting itself is not
passed to the CLI. It applies to sessions started afterwards.

Claude Code decides some of what it offers by entrypoint, and Anthropic documents none of it. As
measured on 2.1.347: with `sdk-py` a session has no artifact tools; with `claude-vscode` the CLI
adds its own `claude-artifacts` MCP server (`https://api.anthropic.com/api/artifacts/mcp`, signed
in by the CLI), and a session can publish to claude.ai. Adding that server with `--mcp-config`
does not work: it accepts only the CLI's own sign-in.

Outpost sets no other value and recommends none. A machine that sets one tells Anthropic its
sessions come from that host, takes whatever else the CLI ties to the name, and can break on any
CLI update. Artifact calls arrive as ordinary MCP tool calls and requests. After a publish the
CLI lists its watch on the page as a background task marked `ambient`; the host leaves ambient
tasks out, so they are not shown and do not hold back an update. It also sends
`system/session_metadata` with the session's artifacts and their addresses, which the host
ignores: the tool call that made each one already carries them.

## OpenCode

OpenCode is on for everyone, offered wherever a machine has a compatible CLI. It is not a switch
any more, and `OUTPOST_FEATURE_OPENCODE` is ignored.

The host drives OpenCode 1.19.6 onward, 1.x and 2.x, with `opencode acp`. 1.x gets its server
flags; 2.x refuses them and runs sessions through its shared background service, and its
`opencode models` lists IDs only (no names or efforts). Inventory uses `opencode
--version`; software updates use `opencode upgrade`. For the live tests, put a build of
`outpost-host` on PATH and run `OUTPOST_LIVE_OPENCODE=1 go test -count=1 -run TestLiveOpenCode
./internal/host/agent ./internal/host/harness/opencode`. The smoke tests use a free model, temporary projects and a guarded
local MCP socket. Record protocol fixtures from the real CLI and omit provider secrets,
reasoning and identifying session content.

## Pi

Pi is on for everyone, offered wherever a machine has a compatible CLI. It is not a switch any
more, and `OUTPOST_FEATURE_PI` is ignored.

The host drives Pi 1.x (1.9.1 onward, npm `@earendil-works/pi-coding-agent`; the deprecated
`@mariozechner/pi-coding-agent` is too old) with one `pi --mode rpc` process per session; Pi has
no ACP mode. Inventory uses `pi --version`; software updates use `pi update`. Pi has no
permission system: Outpost loads an extension into each Pi process that asks the host before
every tool call, and the session's mode decides. Models and sign-ins are Pi's own (default
profile `~/.pi/agent`). The policy is `decide` in `internal/host/harness/pi/policy.go`; the
extension (`bridge.ts`) only asks, and blocks whatever the host does not allow.

Session import reads Pi's JSONL session files directly (`import.go`) and shows the branch from the
last entry back to the root, as Pi reopens it. Pi takes no lock and renames its process to `pi`,
hiding its arguments, so a conversation counts as open while a `pi` that Outpost did not start
runs in its folder (`open_*.go`), or its file was written in the last 10 seconds. Outpost
reopens a conversation by its file, not its id: given an id, Pi asks at the terminal before it
opens one kept outside the folder's own sessions.

For the live tests, put `pi` and a build of `outpost-host` on PATH and run `OUTPOST_LIVE_PI=1 go
test -count=1 -run TestLivePi ./internal/host/agent ./internal/host/harness/pi`. They need a model
Pi can reach, named in `OUTPOST_LIVE_PI_MODEL` as `provider/id`. Record protocol fixtures from the
real CLI and omit provider addresses, reasoning and identifying session content.

## iOS app

Agent Outpost is publicly available for iPhone and iPad on the [App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701)
(app ID `6842008701`, bundle ID `com.andyjmorgan.outpost`). Use this listing for public installation
links; reserve TestFlight references for beta builds. App Store availability does not establish
which features a particular installed build supports.

`ios/` is a native SwiftUI app (iOS 18) generated from `ios/project.yml` with xcodegen; the
`.xcodeproj` isn't checked in. Transport and models are the Swift package `ios/OutpostKit`, tested
with Swift Testing (`swift test`).

- Wire types come from `ios/scripts/gen-wire-swift.py`, not quicktype: unknown enum values are
  kept, null or missing arrays decode as empty, a bad element is dropped. Fixtures are copied in
  by `ios/scripts/sync-fixtures.py`; rerun it when the golden files change.
- Live transport tests run only with `OUTPOST_DEV_RELAY` set. A dev host using the stand-in CLIs
  needs `FAKE_CLAUDE_LOG` and `FAKE_CODEX_LOG`.
- Colours are in code (`OutpostColors`, light and dark, through `\.op`), not an asset catalog.
- Layout switches on measured window width (768 pt and up is regular), never the size class. The
  phone uses a drawer over one `NavigationStack`; the regular layout is a custom sidebar that
  is always shown, with no rail. iPhone is portrait only.
- **Design direction (owner):** terse over verbose, outline over fill, small and crisp over
  bubbles. Actions are coloured text in a coloured outline (sage to go, red to stop or delete,
  neutral to cancel), never filled. Fewest words that work. 12–13 pt in panels and controls,
  28 pt buttons with 44 pt tap areas. Plain rows with hairlines, not cards. Collapse by default.
  Accent colour only where it means something. Every new control gets a gallery case (Preferences
  › Developer).
- Mermaid is bundled and runs in one offscreen `WKWebView` with network blocked; images are read
  with `files.read` from the machine. Sign-in links open outside the app (RFC 8252).
- The app reports presence as a lease renewed every 15 seconds while the scene is `.active`.
- **App Review:** set `OUTPOST_FEATURE_PASSWORD_SIGNIN=true` so the sign-in screen offers "Use a
  password", and give the reviewer a demo account made by hand in the `outpost` Keycloak realm
  (verified email, a password, no required actions) with a machine left online. App Privacy: name,
  email, user ID and device ID (push), linked to the user, not used for tracking.
  `ITSAppUsesNonExemptEncryption` is `false` (standard algorithms only, from CryptoKit).
