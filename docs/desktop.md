# The desktop app

`desktop/` is Outpost for macOS, Windows and Linux: the web client in a native window, built with
[Wails v3](https://v3.wails.io). It is written in Go, like the server and the agent, so it can
use the repository's own packages.

## How it works

```
window (system web view)  ──  http://127.0.0.1:47615  ──  loopback server (Go, in the app)
                                                            ├─ the web client, built into the app
                                                            ├─ /api/, /install.sh, /download/ → dash.agentoutpost.app
                                                            └─ /desktop/… (the app's own paths)
```

- **Same client, same origin rules.** The app's loopback server serves the web client built into
  the app and passes the Outpost server's paths through to `dash.agentoutpost.app`, sockets
  included. The client makes the same same-origin requests and runs under the same content
  policy as in a browser. The page carries `<meta name="outpost-desktop">`, and
  `web/src/desktop.ts` switches on the few differences below.
- **A fixed address.** The web view keeps the client's state, which includes its browser key and
  its sign-in, under the page's origin, port included. A different port would make a new
  browser that every machine has to trust again, so the port is fixed at 47615.
- **Guarding a loopback port.** Anything on the computer can reach a loopback port. The server
  refuses requests whose Host isn't `127.0.0.1:47615`, which stops DNS rebinding. It refuses
  requests whose Origin is another site, and requests to `/desktop/…` that lack the
  `X-Outpost-Desktop` header. A page elsewhere can't set that header without a preflight the
  server never answers. Nothing behind the port carries a sign-in either: that lives in the
  window's storage.
- **Sign-in in the system browser.** Google and others refuse sign-in inside an embedded web view.
  The client creates the usual sign-in request (PKCE, with this browser's key as the nonce) and
  asks the app to open it in the system browser. `/desktop/open` opens only the identity
  provider's own addresses, as named by the server's `/api/v1/config`. The identity provider
  returns the browser to `http://127.0.0.1:47615/desktop/callback`. The app hands that answer
  to the window's `/auth/callback`, where the client finishes as usual, and tells the browser
  tab to close. A forged callback fails, because the window refuses a state it didn't create.
  Signing out also ends the identity provider's session in the system browser.
- **Knowing itself.** `/desktop/self` reads the host agent's `device.json` and `status.json` (the
  state directory from `internal/host/config`). The client marks that machine **This machine**,
  lists it first and picks it first for a new session.
- **Staying connected.** Closing the window hides it, and the app stays in the tray (on macOS, in
  the menu bar). **Quit Outpost** in the tray menu quits. Only one copy runs at a time; opening
  it again brings the window forward.

Your phone and other browsers reach the computer's sessions through its host agent, as they do
for any machine, whether or not the desktop app is open.

## Build and run

You need Go 1.26.4, Node.js 22, and on Linux the GTK 4 and WebKitGTK 6.0 development packages
(`libgtk-4-dev libwebkitgtk-6.0-dev` on Debian and Ubuntu).

```sh
cd web && npm ci && npm run build && cd ..
mkdir -p desktop/frontend/dist && cp -R web/dist/. desktop/frontend/dist/
cd desktop && go run .
```

Tests: `cd desktop && go test ./...`.

To package, install the Wails CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`)
and run `scripts/package.sh <darwin|linux|windows> <version>` in `desktop/`. Packages land in
`desktop/dist/`. The script builds the web client first unless `SKIP_WEB=1`.

| Target | Runs on | Produces |
| --- | --- | --- |
| `darwin` | macOS | `Outpost.app` (Intel and Apple silicon in one binary), as `.dmg` and `.zip` |
| `windows` | anywhere with `makensis` | `outpost-desktop.exe` and a per-user installer, for amd64 and arm64 |
| `linux` | Linux, per architecture | `.deb` and `.rpm`, plus an AppImage on x86_64 |

## Releases

`.github/workflows/desktop.yml` tests and packages every pull request that touches the app, the
web client, or the packages it uses. A push to `main` that passes publishes a GitHub Release
tagged `desktop-v0.1.N`, with a `SHA256SUMS`. It is never marked latest, because the latest
release is the agents' release, which the server image is built from
([releases.md](releases.md)).

Nothing is signed yet. macOS gets an ad hoc signature, which Apple silicon requires to run at
all. Gatekeeper still warns on first open: right-click the app and choose **Open**. Windows
SmartScreen warns about an unknown publisher. To sign later, macOS needs a Developer ID
Application certificate and notarization (`wails3 tool sign --notarize`), and Windows needs a
code-signing certificate or Azure Trusted Signing.

## Identity provider

The `outpost` client in the realm must allow the redirect URI
`http://127.0.0.1:47615/desktop/callback`. Until it does, sign-in from the app stops at the
identity provider with "Invalid parameter: redirect_uri".

## Not built yet

- **The host agent with the app.** The app reads an existing enrolment. It doesn't yet install
  `outpost-host`, enrol it or run it as a per-user service. That comes next, along with the
  Windows port of the agent.
- **Updates.** Updates are manual: install the newer package. The plan is to check the same
  Ed25519 release signatures the agent uses ([releases.md](releases.md#signed-releases)).
- **Notifications** for attention signals while the window is hidden.
