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
  Every `/desktop/…` path refuses a request without that cookie, the window's state, its
  events and the notifications included. The two exceptions are how a browser or the window
  first arrives: `/desktop/callback` and `/desktop/enter`.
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
  an answer that names another identity provider, a page on another host, or no sign-in at all
  (only a [test build](#build-and-run) takes "no sign-in").
  The identity provider returns the browser to `http://127.0.0.1:47615/desktop/callback`. The
  app hands that answer to the window's `/auth/callback`, where the client finishes as usual,
  and tells the browser tab to close. Any web page can send a browser to that address, so the
  app remembers the `state` of each sign-in it opened, for 10 minutes, and moves the window
  only for one of those, once. Anything else gets the same page and the window stays where it
  is. Signing out also ends the identity provider's session in the system browser.
- **Links open in the system browser.** The web view opens no new windows, so a `target="_blank"`
  link does nothing, and a link to another site would replace the client. In the app, the client
  sends a click on either kind to `/desktop/open-link` instead (`openLinksOutside` in
  `web/src/desktop.ts`), which opens any `http` or `https` address, written out afresh like
  `/desktop/open`'s. A tool server's sign-in opens this way: it starts no Outpost sign-in, and
  when it ends on a localhost address on another machine, that address is pasted back in the
  session as in any browser.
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
  the window, the tray, the single instance and the notification service are driven from Go,
  and the page reaches the app only through `/desktop/…`. So the asset server answers 404 to
  everything (`Assets.Middleware` in `desktop/main.go`). The window also denies every
  permission a page can ask for (camera, microphone, location, the web view's own
  notifications, reading the clipboard, and on Windows the rest of WebView2's list). Copy
  buttons need none, and the app's [notifications](#notifications) are the system's, shown
  from Go. Wails v3.1.0 has no hook to stop the window leaving the loopback address, so that
  is not enforced.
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

- **Telling the page about the window.** `GET /desktop/window` answers with what the app knows
  now: whether the window is showing and focused, how long since the keyboard or mouse was
  used in any app, whether the screen is locked, and whether the system lets the app notify.
  `GET /desktop/events` stays open and sends a line of JSON when the window shows, hides,
  or gains or loses the keyboard, and when a notification is clicked (`desktop/events.go`,
  `web/src/desktop.ts`). See
  [What the app knows about its window](#what-the-app-knows-about-its-window).
- **System notifications.** When a session needs an answer (an approval or a question) and
  you are at the computer but not in Outpost, the app shows a system notification. Clicking
  it brings the window forward at that session, and it is taken back once the request is
  answered. **Notify me on this computer** in Preferences turns it off; the switch belongs to
  the computer, not the account. See [Notifications](#notifications).
- **A dot on the tray icon** while a session is waiting on you, with the count in the icon's
  tooltip. The page says how many (`POST /desktop/attention {"waiting": n}`, 0 to 9999) and
  the shell draws the dot onto its own icon (`desktop/tray.go`): amber on Windows and Linux,
  part of the template on macOS so it takes the menu bar's colour. The session on screen
  counts too, since the window may be behind another or in the tray. In a browser the same
  count is in the tab's title, `(2) Outpost`.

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

The page does not decide from what the web view reports. Measured on Linux (WebKitGTK 2.52,
GTK 4.14, X11) with the window hidden to the tray: `document.visibilityState` is `hidden`,
but `document.hasFocus()` stays true, and timers run at about half speed. So the app tells
the page (`desktopEnv` in `web/src/outpost/presence.ts`): the page is in use only while the
app says its window is showing and focused, and input arrived in the last 3 minutes. Until
the app has answered, the page counts as away, so a failure leaves the phone alerted. The
page asks again when the web view's own events fire and every 15 seconds, in case an event
from the app is missed.

The app does not use Wails' `ExecJS` to reach the page. Wails holds scripts back until its own
runtime has loaded in the page, and this page is the web client from the loopback server,
which never loads it, so nothing sent that way arrives. The page holds `/desktop/events` open.

How the app reads the person's last input and the lock (`desktop/idle_*.go`):

| OS | Last input | Screen locked |
| --- | --- | --- |
| macOS | `CGEventSourceSecondsSinceLastEventType` | `CGSSessionScreenIsLocked` in the session dictionary |
| Windows | `GetLastInputInfo` | `OpenInputDesktop` is refused |
| Linux | GNOME's `org.gnome.Mutter.IdleMonitor`; else the X screen saver extension, in an X11 session | logind's `LockedHint` |

The X extension needs `libXss` (`libxss1`, or `libXScrnSaver` on Fedora), which the packages
recommend and the app opens only if it is there.

On Linux with neither source (KDE and others on Wayland), the app cannot say when the
computer was last used. It then counts nobody as being at the computer and shows no
notifications; the phone is alerted as usual.

## Notifications

`web/src/session/desktopNotice.ts` decides and `desktop/notify.go` shows, through Wails'
notification service: the notification centre on macOS, toasts on Windows,
`org.freedesktop.Notifications` on Linux.

- **When.** A session starts waiting on an approval or a question, the app is not in use
  (its window is hidden, behind another, or untouched for 3 minutes), the screen is
  unlocked, and the keyboard or mouse was used in the last 60 seconds. A session that
  finished or failed raises none. In the app you get the toast, and away from the computer
  the phone has it.
- **A note from an agent** (`notify_operator`) raises one the same way when it is one that
  needs you (`steer`). A note that only informs (`info`) raises none. A click opens the
  session that sent it.
- **The phone waits 20 seconds.** While its window is not in use, the app tells the relay
  whether a notification would be shown here (`nearby`: the same test as above, asked again
  every 15 seconds). The relay then gives a request 20 seconds before it alerts the phone.
  Clicking the notification opens the session and tells the relay the request was seen, and
  the phone stays quiet. With notifications switched off, or nobody at the computer, the
  app says `away` and the phone is alerted at once
  ([contract](contract.md#alerts-seen-in-an-app)).
- **What it says** comes from the page, which knows the session over its encrypted channel.
  The title never passes the relay.
- **A click** brings the window forward and opens the session. `/desktop/notify` takes only a
  path of the client itself, so a notification can't send the window to another site.
- **Permission.** macOS asks the first time, once you are signed in. If the system refuses,
  Preferences says so. If the service can't start (no session bus on Linux, or `go run` on
  macOS, which has no bundle), the app runs without notifications.

Checked on Linux by running the app under Xvfb with a stand-in notification daemon and a real
session asking for approval: in the tray with the mouse moving, one notification, taken back
when the request was answered in a browser; in the tray and untouched for over a minute, none;
with the window in front and in use, none. A click showed the window and opened the path.

Not checked, for want of the machines: anything on macOS or Windows beyond compiling. That
covers the idle and lock readings, the permission prompt, whether a hidden page keeps
running on macOS (App Nap), and that Windows can't take a toast back.

## Build and run

You need Go 1.26.4, Node.js 22, and on Linux the GTK 4 and WebKitGTK 6.0 development packages
(`libgtk-4-dev libwebkitgtk-6.0-dev` on Debian and Ubuntu).

```sh
cd web && npm ci && npm run build && cd ..
mkdir -p desktop/frontend/dist && cp -R web/dist/. desktop/frontend/dist/
cd desktop && go run .
```

Tests: `cd desktop && go test ./...`.

To run the app against another server, such as `outpost --dev` on this computer, set it at
build time: `go build -ldflags "-X main.controlPlane=http://127.0.0.1:8080" .`
Only such a test build accepts a server that asks for no sign-in, as `outpost --dev` does. The
identity provider is set the same way, for a server with a sign-in of its own (it must be
`https`): `-X main.issuer=https://auth.example/realms/test`.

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
tagged `desktop-v0.1.N`, with `SHA256SUMS` and `SHA256SUMS.sig`. It is never marked latest,
because the latest release is the agents' release, which the server image is built from
([releases.md](releases.md)).

`SHA256SUMS.sig` is made exactly as the agents' is: the same release key, over
`outpost-release v1`, the version `v0.1.N` and the bytes of `SHA256SUMS`
([releases.md](releases.md#signed-releases)). An agent release and a desktop release from the
same commit share the version, which is safe: each side only takes files whose names it expects,
and the two lists of names have nothing in common.

### The catalog in R2

The same job then copies the release to the agents' R2 bucket (the same account, token and
public URL as the agents' upload, [releases.md](releases.md#setting-up-cloudflare-r2-once)):

| Key | What it is | `Cache-Control` |
| --- | --- | --- |
| `desktop/v0.1.N/<package>` | each package, as on GitHub | a year, immutable |
| `desktop/v0.1.N/SHA256SUMS`, `SHA256SUMS.sig` | the checksums and their signature | a year, immutable |
| `desktop/v0.1.N/catalog.json` | the catalog of this release | a year, immutable |
| `desktop/latest.json` | the catalog of the newest release | 5 minutes |

`latest.json` goes last, after everything it names has been read back from the public URL and
verified, and never moves to an older version. A re-run of a release uses the files already on
GitHub, so GitHub and R2 always hold the same bytes. Until the R2 settings exist, the step is
skipped with a notice.

The catalog (`internal/desktoprelease`, written by `internal/tools/desktopcatalog`):

```json
{
  "schema": 1,
  "version": "v0.1.408",
  "released": "2026-12-07T02:00:00Z",
  "notes": "https://github.com/andyjmorgan/outpost/releases/tag/desktop-v0.1.408",
  "sums": "https://<public URL>/desktop/v0.1.408/SHA256SUMS",
  "signature": "https://<public URL>/desktop/v0.1.408/SHA256SUMS.sig",
  "files": [
    { "os": "macos", "arch": "universal", "format": "dmg",
      "name": "Outpost-v0.1.408-macos-universal.dmg",
      "url": "https://<public URL>/desktop/v0.1.408/Outpost-v0.1.408-macos-universal.dmg",
      "size": 15774678, "sha256": "…" }
  ]
}
```

`os` is `macos`, `windows` or `linux`; `arch` is `universal`, `amd64` or `arm64`; `format` is
`dmg`, `zip`, `installer` (the Windows setup), `portable` (the bare Windows `.exe`), `deb`, `rpm`
or `appimage`. A reader refuses a `schema` it doesn't know. The catalog is not signed and is not
trusted: anything installed is checked against `SHA256SUMS.sig` and the signed `SHA256SUMS`.

The public site's download section (`site/src/components/DesktopDownloads.astro`) reads
`latest.json` in the browser, so a new release needs no site change. Until it answers, or when
R2 can't be reached or scripts are off, every download goes to the GitHub list of desktop
releases. The browser fetches it cross-origin, so the bucket needs a CORS rule:

```json
[{ "AllowedOrigins": ["https://agentoutpost.app"], "AllowedMethods": ["GET", "HEAD"],
   "AllowedHeaders": [], "MaxAgeSeconds": 3600 }]
```

(R2 → the bucket → **Settings → CORS Policy**. Add `http://localhost:4321` to try the site with
`npm run dev`.)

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

## Updates

A release build looks for a newer release two minutes after it starts, then about every six
hours (`desktop/update.go`, `desktop/updateui.go`). It reads `desktop/latest.json`
([the catalog](#the-catalog-in-r2)), and when that names a newer version the tray menu's
**Check for updates…** becomes **Update to v0.1.N…** and the app shows one notification. Nothing
is fetched until the person chooses to update. Then the app

1. downloads `SHA256SUMS` and `SHA256SUMS.sig`, and refuses the release unless the signature is
   from a release key built into the app (the agent's keys, `internal/host/update`) for exactly
   the version offered,
2. downloads the package for this computer to the Downloads folder, and refuses it unless its
   SHA-256 is the one the signed `SHA256SUMS` gives,
3. installs or opens it, as below.

| Installed from | What the update does |
| --- | --- |
| macOS `.dmg` | opens the new signed and notarized disk image and quits; drag Outpost onto Applications to replace the old one |
| Windows installer | runs the new installer, which closes Outpost, installs over it and offers to open it again |
| Linux AppImage | puts the new AppImage in place of the running one (`$APPIMAGE`) and starts it again |
| Linux `.deb` or `.rpm` | opens the package in the system's software installer, and gives the `apt`/`dnf` command |
| anything else (the bare Windows `.exe`, a build from source) | opens the download page |

The catalog decides only what is offered: a package the release key didn't sign is never
opened or run. Only versions newer than the running one are offered. `https` only. A
development build (version `dev`) never looks, and `OUTPOST_UPDATE=off` turns the checks off.

macOS opens the disk image rather than replacing `Outpost.app` in place: replacing a running,
possibly translocated bundle and starting it again is not something to ship untested, and the
disk image is signed, notarized and stapled the same as a first install. A test build can read
another catalog: `-ldflags "-X main.catalogURL=https://…/desktop/latest.json"`.

Checked on Linux only, by the tests in `desktop/update_test.go` (signature, checksum, version
and file name checks) and `install_linux_test.go`. The tray item, the dialogs and the
installers on macOS and Windows are not checked beyond compiling.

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
  hidden in the tray stops holding alerts back. The app tells the page whether its window
  is showing and focused; see
  [What the app knows about its window](#what-the-app-knows-about-its-window).
- **Reuse.** The desktop's `alive_*.go` gives way to `procgroup` from the Windows port.

## Not built yet

- **The host agent with the app:** see above. The Windows host port has merged in PR #197
  and passed its Windows CI job. The host still needs a separate installation; see the
  [Windows quickstart](https://agentoutpost.app/docs/#add-a-windows-machine).

