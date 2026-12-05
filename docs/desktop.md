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
- **The launch key.** Those checks stop a web page, not a program: another account on the
  computer can send any header with `curl`. So at each start the app makes a random key and
  gives it to its window in the first address it loads, `/desktop/enter?key=…`. The server
  answers with the key as a cookie that scripts can't read (`HttpOnly`, `SameSite=Strict`,
  only for `/desktop/`) and sends the window on to `/`, so the key stays out of the address.
  `/desktop/self`, `/desktop/open` and `/desktop/host` refuse a request without that cookie.
- **The Outpost server's answers can't act as pages.** What `dash.agentoutpost.app` answers is
  served from the app's origin, where the client keeps its keys. The client only reads those
  answers with `fetch` and over sockets, so each one is passed on with
  `Content-Security-Policy: sandbox; default-src 'none'; frame-ancestors 'none'` and
  `X-Content-Type-Options: nosniff`: loaded as a page, it runs nothing. Cookies are dropped
  both ways. A cookie belongs to `127.0.0.1` whatever the port, so the window would otherwise
  send the server the cookies of other programs on the computer.
- **Sign-in in the system browser.** Google and others refuse sign-in inside an embedded web view.
  The client creates the usual sign-in request (PKCE, with this browser's key as the nonce) and
  asks the app to open it in the system browser. The identity provider is built into the app
  (`DefaultIssuer` in `internal/host/config`), like the server's address: `/desktop/open` opens
  only `https` addresses on that host, and writes the address out afresh before the operating
  system's opener gets it. The server still says where the sign-in page is (`/api/v1/config`,
  which it reads from the identity provider), but the app answers that path itself and refuses
  an answer that names another identity provider, a page on another host, or no sign-in at all.
  The identity provider returns the browser to `http://127.0.0.1:47615/desktop/callback`. The
  app hands that answer to the window's `/auth/callback`, where the client finishes as usual,
  and tells the browser tab to close. Any web page can send a browser to that address, so the
  app remembers the `state` of each sign-in it opened, for 10 minutes, and moves the window
  only for one of those, once. Anything else gets the same page and the window stays where it
  is. Signing out also ends the identity provider's session in the system browser.
- **Knowing itself.** `/desktop/self` reads the host agent's `device.json` and `status.json` (the
  state directory from `internal/host/config`). The client marks that machine **This machine**,
  lists it first and picks it first for a new session. It also says which server the app works
  with (`controlPlane`), for commands to copy: the page's own address is the loopback one.
- **Staying connected.** Closing the window hides it, and the app stays in the tray (on macOS, in
  the menu bar). **Quit Outpost** in the tray menu quits. Only one copy runs at a time; opening
  it again brings the window forward.
- **Nothing for a page to call.** Wails answers a page's calls (open an address, show a dialog,
  read the clipboard, move the window) at `/wails/runtime` on its own asset server, and in
  v3.1.0 it answers any page in the window, whatever its origin. The app uses none of that:
  the window, the tray and the single instance are driven from Go. So the asset server answers
  404 to everything (`Assets.Middleware` in `desktop/main.go`). The window also denies every
  permission a page can ask for (camera, microphone, location, notifications, reading the
  clipboard, and on Windows the rest of WebView2's list). Copy buttons need none. Wails v3.1.0
  has no hook to stop the window leaving the loopback address, so that is not enforced.
- **When it can't start.** If another program holds port 47615, the app says so in a dialog
  and quits.

- **Talking to the host on this computer.** The app reaches its own host agent directly, not
  through the relay. The agent listens on a socket only the user can open
  (`internal/host/usersock`; `status.json` names it as `clientSocket`). The window opens
  `ws://127.0.0.1:47615/desktop/host`, and the app pipes each message to that socket and back
  (`desktop/hostbridge.go`), so it only ever sees ciphertext. The channel is the one a browser
  opens through the relay: the same Noise handshake (IK the first time, then KK) and JSON-RPC,
  served by the same handler in the agent (`peer.ServeLocal`). The agent's public key comes
  from `status.json` (`hostKey`), not from the relay.
  - **Opening the socket proves nothing.** Agent sessions run as the same user and can open it
    too. A key is trusted because the agent knows it, or because it presents the owner's
    sign-in token, exactly as through the relay.
  - **One path per machine.** `web/src/outpost/hosts.ts` uses the local path for this machine
    and the relay for the others. It falls back to the relay only when the local socket never
    opens (the agent isn't running, or is one from before it listened there), and never holds
    both, so no event arrives twice.
  - **No header on a socket.** A browser can't add `X-Outpost-Desktop` to a WebSocket, so
    `/desktop/host` relies on the Host check, requires this origin's Origin, and requires the
    launch key, which a socket carries as a cookie. Without the key, the port would open the
    user's own socket to every other account on the computer.
  - **Checking it.** The check runs outside the window, so it needs the launch key. Start the
    app with `OUTPOST_DESKTOP_KEY` set to 32 or more random characters, which it then uses as
    the key. With the agent running too:
    `OUTPOST_DESKTOP_LIVE=1 OUTPOST_DESKTOP_KEY=<the same> go test -run TestLiveHostBridge -v .`
    in `desktop/`.

Your phone and other browsers reach the computer's sessions through its host agent, as they do
for any machine, whether or not the desktop app is open.

## What the app knows about its window

Closing the window hides it and the app stays connected, so the page has to know that nobody
is looking. Read from Wails v3.1.0, the version in `desktop/go.mod`:

| OS | How Wails hides the window | Source |
| --- | --- | --- |
| macOS | `[NSWindow orderOut:]` | `pkg/application/webview_window_darwin.go` |
| Windows | `ShowWindow(SW_HIDE)`, then the WebView2 controller's `IsVisible` is set to false | `pkg/application/webview_window_windows.go`, `internal/webview2/pkg/edge/chromium.go` |
| Linux | `gtk_widget_set_visible(window, false)` | `pkg/application/linux_cgo.go` |

Not yet checked on a packaged build of any OS: what `document.visibilityState` and
`document.hasFocus()` report while the window is hidden, and whether the page's timers keep
running. The lease is safe either way. A hidden window gets no input, so the page is away
after 3 minutes at the latest, and a page whose timers stop renews nothing, so its lease runs
out in 45 seconds. Both leave the phone alerted.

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

**Linux and AppArmor.** Ubuntu 24.04 and later refuse unprivileged user namespaces to an app
without an AppArmor profile that allows them (23.10 had this as an option, off by default), and
WebKitGTK's sandbox needs one: without it the window fails at start with
`bwrap: setting up uid map: Permission denied`. The `.deb` and `.rpm` carry a profile
(`build/linux/apparmor-profile`) that, like Ubuntu's own for Chrome and VS Code, confines nothing
and only allows user namespaces. Their install script copies it into `/etc/apparmor.d` where
AppArmor 4 is present, and the package's removal takes it away again. A profile changed locally
is left alone (local additions belong in `/etc/apparmor.d/local/outpost-desktop`), and one
disabled under `/etc/apparmor.d/disable` is not loaded. A profile names a path, so the AppImage,
which runs from wherever it was saved, does not start where the restriction is on: use the
`.deb` there. CI installs the `.deb` on Ubuntu 24.04, opens the app, and checks that it does not
start without the profile (`scripts/smoke-linux.sh`).

## Releases

`.github/workflows/desktop.yml` tests and packages every pull request that touches the app, the
web client, or the packages it uses. A push to `main` that passes publishes a GitHub Release
tagged `desktop-v0.1.N`, with a `SHA256SUMS`. It is never marked latest, because the latest
release is the agents' release, which the server image is built from
([releases.md](releases.md)).

**macOS** is signed with the Developer ID Application certificate of AndrewMorgan Ltd.
(NYG9V7955H), with the hardened runtime, then notarized and stapled: first the app, then the
`.dmg`, so both open with no Gatekeeper warning, even offline. The macOS job reads five
repository secrets:

| Secret | What it holds |
| --- | --- |
| `MACOS_CERT_P12`, `MACOS_CERT_PASSWORD` | The certificate and its private key with Apple's G2 intermediate, base64, and the export password |
| `ASC_KEY_P8`, `ASC_KEY_ID`, `ASC_ISSUER_ID` | An App Store Connect API key for `notarytool` |

The certificate expires on 4 January 2028. The certificate and its key are kept in Bifrost as
`apple-developer-id-application-outpost` and `apple-developer-id-application-outpost-key`.
Without the secrets, as on a fork's pull request, the app is signed ad hoc, which Apple silicon
requires to run at all. Gatekeeper then warns on first open: right-click the app and choose
**Open**.

**Windows and Linux** are not signed yet. Windows SmartScreen warns about an unknown publisher.
The plan for Windows is Azure Artifact Signing, through AndrewMorgan Ltd., set up about a month
before a public Windows release.

## Identity provider

The `outpost` client in the realm must allow the redirect URI
`http://127.0.0.1:47615/desktop/callback`. Until it does, sign-in from the app stops at the
identity provider with "Invalid parameter: redirect_uri".

## Next: the host on this computer (agreed design, partly built)

The host agent stays its own process, the standalone `outpost-host`, so your phone can reach the
computer when the app is closed, and a Mac can run the host with no app at all.

Built: talking to it locally (above). Still to build: first-run setup and the two reuse items.
Also open: the web client asks the relay for the list of machines before every connection,
and the first pairing needs the identity provider, so the local path does not yet work with
no internet at all. The agent's side does, once it knows a key.

- **First-run setup.** After first sign-in, if `device.json` shows no host enrolled to this
  account, the app offers "Use this computer with Outpost". **Set up** copies the bundled
  `outpost-host` into a folder for the user only (`~/.local/bin`, or
  `%LOCALAPPDATA%\Programs\Outpost`), runs `outpost-host enrol`, opens the device-approval
  link in the system browser (already signed in, so one "Yes"), then runs `outpost-host install`.
  The app runs the agent's own commands and doesn't reimplement them. There's no token exchange:
  the approval is the user's consent to make the computer reachable. A host enrolled to another
  account is left alone, and the app says so.
- **Push presence.** The relay holds back phone alerts while someone is using an app, and
  the app says when that is: the client reports a presence lease straight to the relay
  ([contract.md](contract.md#presence-leases), `web/src/outpost/presence.ts`). A lease doesn't
  depend on a channel, so it covers a desktop that talks to its host only locally, and an app
  hidden in the tray stops holding alerts back. Until the shell reports the window's state
  itself, the page decides from `document.visibilityState`, `document.hasFocus()` and input.
  See [What the app knows about its window](#what-the-app-knows-about-its-window).
- **Reuse.** The desktop's `alive_*.go` gives way to `procgroup` from the Windows port.
  Desktop releases sign `SHA256SUMS` with `releasesign`, the agent's signing tool and keys.

## Not built yet

- **The host agent with the app:** see above. The Windows host port has merged in PR #197
  and passed its Windows CI job. The host still needs a separate installation; see the
  [Windows quickstart](https://agentoutpost.app/docs/#add-a-windows-machine).
- **Updates.** Updates are manual: install the newer package. The plan is to check the same
  Ed25519 release signatures the agent uses ([releases.md](releases.md#signed-releases)).
- **Notifications** for attention signals while the window is hidden.
