# Presence and alerts

Status: design, for review. Nothing here is built. Written 2026-12-05 by a three-seat design
table (Claude chairing, Codex, Gemini); [where the table disagreed](#where-the-table-disagreed)
is at the end.

## The problem

**Phone alerts are held back by sockets, not people.** The relay skips the phone push for a
session alert whenever the account has a browser or iOS client socket open
(`hasApp` in `internal/server/cluster.go:152`, used by `needsPush` in
`internal/server/push.go:98`). The desktop app keeps its sockets open in the tray
(`desktop/main.go:118`), so it holds back every alert for as long as it runs. A background
browser tab does the same. A laptop that went to sleep does too, until TCP notices: the relay
only pings the v2 socket (`clientmux.go:366`), and the web client is still on v1. Draft #210's
local channel has the opposite fault: the relay can't see it at all.

**An agent's "I need you" has one destination.** `notify_operator` goes from the host to the
relay to Apple and nowhere else (`push.go:159`). It skips the presence check, fails when no
phone is registered, and never reaches the web or desktop app. Neither app raises an OS
notification for anything: `web/src` and `desktop/` contain no notification code.

## Decisions

1. **Clients report presence straight to the relay**, as a short lease over HTTP. Hosts are
   not involved and are not trusted for it.
2. **Presence has three states per client**: `active` (using Outpost now), `nearby` (at this
   computer, not in Outpost; desktop app only), `away`. No lease means away.
3. **Presence never discards an alert.** It only decides where the alert is tried first. The
   phone gets it unless a client confirms a person was shown it, and gets it later anyway if
   that person leaves with the request unanswered.
4. **One routing rule for every alert type**, run by the relay, `notify_operator` included.
5. **The desktop app raises native notifications** when it is open but not in front, through
   Wails' notification service. Browser tabs don't.
6. The reference branch's `client.presence` and `appInUse` are not taken. Its `presence.ts`
   tracker is, with focus added.

## Presence

### States

| State | Meaning | Who can report it |
| --- | --- | --- |
| `active` | The window is visible and focused, and has had input in the last 3 minutes | web, desktop, later iOS |
| `nearby` | Not active, but this computer is unlocked, had keyboard or mouse input (any app) in the last 60 seconds, and the app may show OS notifications | desktop app only |
| `away` | Anything else. Also what an absent or expired lease means | everyone |

Input is keydown, pointerdown, pointermove, wheel and touchstart, as in the reference tracker.
Focus (`document.hasFocus()`) is new: a visible window beside the editor someone is typing in
is not in use.

### The lease

```
PUT /api/v1/presence
{ "client": "<uuid, one per window or app install, kept in storage>",
  "kind": "web" | "desktop" | "ios",
  "state": "active" | "nearby" | "away" }
```

- Authenticated like `POST /api/v1/ws-ticket`. The owner comes from the token.
- The relay stores `(owner, client, kind, state, expires)` in the relay store, so any process
  can answer. `expires` is 45 seconds after the relay received it; the client's clock is never
  used. `away` deletes the row.
- The client sends on every change of state, and every 15 seconds while `active` or `nearby`.
  Away clients send nothing. On wake from sleep or coming back online it recomputes before it
  sends.
- The relay announces the feature in `/api/v1/features`; a client only reports when it is on.

Why HTTP and not a message on a socket: the web client is on v1 sockets, which the relay
cannot read, and #210's local channel doesn't touch the relay at all. An HTTP lease works the
same on v1, v2 and local channels, and whether or not any machine is online. When the web
client moves to the v2 socket, the same message can ride it as `relay.presence`; the lease
semantics don't change.

### Numbers

| Number | Value | Reason |
| --- | --- | --- |
| Idle threshold (`active`) | 3 min of no input (Andrew) | Long enough to read a diff without touching anything. Under this design it is no longer a window in which alerts are lost, only the longest a phone alert can be delayed after someone walks away (see rule 5), so it doesn't need to be tight |
| `nearby` threshold | 60 s of no OS input | A native banner shows for a few seconds; it should only be relied on when someone was at the keyboard moments ago |
| Renew / lease | 15 s / 45 s | Two renewals can be lost. A crashed, sleeping or offline client stops counting within 45 s. Same shape as the host's 15 s ping |
| Wait for `seen` | 10 s | A working active client confirms in under a second. Ten covers a slow reconnect |
| `nearby` head start | 20 s | Time to notice a banner and click it before the phone buzzes |

### The desktop window: verified and assumed

The desktop app is Wails v3 (v3.1.0), not Tauri (`desktop/go.mod`, `docs/desktop.md`).

Verified by reading the code and the Wails module:

- Closing the window calls `window.Hide()` and cancels the close; the app and its sockets live
  on (`desktop/main.go:118`).
- Wails hides with `[NSWindow orderOut:]` on macOS and `ShowWindow(SW_HIDE)` on Windows
  (`webview_window_darwin.go`, `webview_window_windows.go`). On Windows it deliberately keeps
  the WebView2 controller's `IsVisible` true.
- Wails gives the Go side `WindowHide`, `WindowShow`, `WindowFocus`, `WindowLostFocus` and
  `WindowMinimise` events, `IsVisible()`, `IsFocused()`, `IsMinimised()`, and `ExecJS`.
- Wails ships a native notification service for macOS, Windows and Linux
  (`pkg/services/notifications`), with click callbacks. On macOS it needs a bundle identifier,
  so it works in the packaged app and not under `go run`.

Assumed, not verified on any OS:

- That `document.visibilityState` turns `hidden` when the window is hidden to the tray. The
  Windows finding above suggests it may not. **The design doesn't depend on it**: the Go shell
  knows the window's state for certain and tells the page (below).
- That the page's JavaScript keeps running while the window is hidden (macOS App Nap, WebView2
  and WebKitGTK throttling). If it is suspended, leases lapse and no `seen` is sent, so the
  phone is alerted at once: safe, but no native notification. Phase 2 has to test this per OS
  and, on macOS, hold an `NSProcessInfo` activity if needed.
- OS idle time and lock state: `CGEventSourceSecondsSinceLastEventType` on macOS,
  `GetLastInputInfo` on Windows, the XScreenSaver extension or Mutter's IdleMonitor on Linux.
  Where there is no source (some Wayland desktops), the app never reports `nearby`.

The shell adds one path, `GET /desktop/window` → `{visible, focused, idleSeconds, locked}`, and
calls `ExecJS` to dispatch a DOM event when any of them changes. In the desktop app the page is
`active` only if the shell says visible and focused, whatever the DOM says.

## Routing

### Alert types

Every alert is one of two types. Only the first type interrupts.

| Type | Alerts | Source today | Leaves the log when |
| --- | --- | --- | --- |
| **Steer**: needs a decision | `approval`, `question`, `operator` with `kind: steer` | `host.lifecycle`, from a session's pending request (`lifecycle.go:82`); `host.notifyOperator` | it is answered (host reports `cleared`) |
| **Notification**: for information | `failed`, `completed`, `operator` with `kind: info` | `host.lifecycle`, from a session's status; `host.notifyOperator` | it is seen |

The log is what exists today: the attention badge on sessions in the sidebar and Activity. No
separate bell or inbox is added. Per-phone kind preferences stay as they are (`completed` is
opt-in) and apply to notifications only; steer alerts always reach the phone when they fall
through.

### The rule

The relay keys each alert by machine, session, and request id (or kind when there is none).
A second alert with the same key inside the window is dropped, which removes today's double
push when an agent calls `notify_operator` while its question is already pending.

Rules 2, 3 and 5 apply to steer alerts only. A notification is shown in any `active` client
and never pushed while one exists; with no `active` client it follows rule 1 (subject to the
phone's kind preferences), and it gets no native banner, hold or re-push.

1. **Nobody there.** No client of the account has a live `active` or `nearby` lease: push to
   every registered phone now. This is today's path and the default for every failure.
2. **Someone in Outpost.** A client is `active`: hold the alert for up to 10 seconds. The
   client shows it in the app (toast and badge) and tells the relay it did
   (`POST /api/v1/alerts/seen`). Seen: no push. Not seen in time: push.
3. **Someone at the computer.** No client is `active` but a desktop app is `nearby`: it raises
   a native notification, and the relay holds the push for 20 seconds. Clicking the
   notification opens the session, which sends `seen`. Not seen in time: push. Becoming
   `active` without opening that session does not cancel the push.
4. **Answered.** If the host reports the request cleared while the alert is held, it is
   dropped.
5. **Seen, then left.** A seen `approval` or `question` is kept, not forgotten. When the
   account's last `active` lease ends and the host has not reported it cleared, it is pushed
   to the phone. It is also pushed if it is still unanswered 15 minutes after it was seen,
   even while someone stays active (Andrew), and at most once by this rule. Notifications are
   done once seen.
6. **In doubt, push.** A store error, a lost `seen`, a relay that is shutting down with alerts
   held: push. A duplicate is better than a miss.

One device gets each alert first, and the phone is the fallback at every step. A client only
ever sends `seen` when it is `active` and has rendered that alert, so a hidden tab cannot
swallow one.

### What each surface does

| Where the person is | Outpost shows | Phone |
| --- | --- | --- |
| In the app, window focused (web or desktop) | Toast and badge in the app. No OS notification | Steer: not pushed unless left unanswered (rule 5). Notification: never |
| At the computer, desktop app in the tray or behind another window | Steer: native notification with the session's title; click opens it. Notification: log only. Tray icon shows a dot | Steer: after 20 s unless opened. Notification: at once, per kind preferences |
| Away from the computer, desktop app in the tray | Tray dot only. No native notification, so nothing is duplicated on return | At once |
| Browser tab in the background | Tab title badge only | At once |
| iOS app on screen | In the app, as today | Not pushed, as today |

The desktop notification is built by the page from what it already knows over its encrypted
channel, so it can show the session's title; nothing new passes through the relay. The page
asks the shell to show it (`POST /desktop/notify`), and the shell brings the window to that
session on click.

Browser tabs get no OS notifications: they need a permission prompt, background tabs are
throttled, and a tab can never know it is `nearby`. This can be revisited separately.

### notify_operator

Today the tool's text goes only to the relay and Apple. To follow the rule it also has to
reach the owner's clients, and the relay cannot write into their channels. So the host sends
it to them itself, as a new notification on each of the owner's channels:

```
operator.notice { "id", "sessionId", "kind", "message"?, "requestId"?, "at" }
```

`kind` is `steer` or `info`, set by the agent through a new optional `notify_operator`
argument. It defaults to `steer`, so an older agent or a caller that leaves it out is never
quietly downgraded. An agent blocked on the owner sends `steer`; a finished rollout or a
status report sends `info`. `host.notifyOperator` carries the same field to the relay.

Clients show it by the same rule as any alert (in-app when active, native when nearby). The
relay treats `host.notifyOperator` as an `operator` alert through rules 1 to 6 instead of
always pushing. The tool succeeds when the alert is queued for a phone or a client of the
account holds a lease; it fails only when there is neither. It no longer requires Apple push
to be configured.

## Wire and API changes

| Change | Where | Phase |
| --- | --- | --- |
| `PUT /api/v1/presence`, feature `presence`, store table for leases | relay | 1 |
| Feature flag `presence_only`: stop counting browser sockets in `hasApp` and in the per-process vouching behind `Devices.Present` (`cluster.go:98`) | relay | 1 |
| `GET /desktop/window`, window-state DOM event, `POST /desktop/notify` | desktop shell | 2 |
| `POST /api/v1/alerts/seen {host, session, request?}`; held alerts; a cross-process "seen" event | relay | 3 |
| `host.lifecycle` with `attention: "cleared"` when a pending request goes away | host agent, `wire/host.openrpc.json` | 4 |
| `operator.notice` to clients; `host.notifyOperator` routed, not always pushed | host agent, relay, wire | 4 |
| `nearby` from OS idle; iOS reports leases; iOS sockets stop counting | desktop shell, iOS, relay | 5 |

No new method lets a host say anything about presence.

## Backward compatibility

| Old part | What happens |
| --- | --- |
| Old web tab or desktop build (no leases) | Before `presence_only` is on: counted by its socket, as today. After: never holds a push back. The phone gets everything until the tab reloads or the app updates. Safe direction |
| Old host agent | Phases 1 to 3 need no agent change. Without `cleared`, rule 5 is off for that machine (seen is final, as today). Without `operator.notice`, `notify_operator` stays phone-only for it |
| Old relay, new client | No `presence` feature, so the client doesn't report |
| Old relay, new host | An old relay ignores a `host.lifecycle` whose attention it doesn't know (`push.go:134`), so `cleared` is harmless |
| iOS | Unchanged until phase 5: an open iOS socket still counts. Phase 5 replaces that with leases, because "the OS closes the socket" is a habit of iOS, not a promise |
| #210 local channel | Nothing to do. Presence doesn't depend on channels. #210 should drop its `localClient` commit (c899030) |

## Failure modes

| Failure | Result |
| --- | --- |
| Client crashes, tab is killed, laptop sleeps | No renewals; lease gone in at most 45 s. An alert in that time is held 10 s, gets no `seen`, and is pushed |
| Client loses the relay but not the machine (local channel) | Lease lapses; phone is pushed even though the person may see it locally. Duplicate, not a miss |
| Client is active but its channel to the alerting machine is broken | It cannot render the alert, sends no `seen`; pushed after 10 s |
| Person sees the toast and walks away | Rule 5: pushed when the lease ends, at most 3 min 45 s later |
| Person is active in one session for an hour while another waits | They were shown the toast and the badge stays. Not pushed until they leave. This is the one case where the phone stays quiet for long, and it is the case where the person is in the app |
| `seen` reaches a different relay process than the one holding the alert | Sent on as a cross-process event. If that is lost, pushed |
| Relay process stops gracefully | It pushes what it holds first |
| Relay process crashes | Alerts it held or kept under rule 5 are lost; the host does not replay on reconnect (`lifecycle.go:26`). Only accounts with an active client at that moment are affected. Accepted for now; see the decisions |
| Store unreachable | `needsPush` already pushes when it cannot tell (`push.go:122`); leases follow the same line |
| OS do-not-disturb hides the native notification | No click, no `seen`; pushed after 20 s |

## Privacy

- The relay learns one of three states per client, and that an alert for a session it already
  knew about was seen. It never receives idle times, input events, window titles or which
  session is on screen.
- Leases live 45 seconds, are not logged, have no history, and are deleted with the account.
- OS-wide idle time is read by the desktop shell and stays on the computer; only `nearby`
  leaves it.
- `notify_operator` text already goes to the relay and Apple. It now also goes to the owner's
  own clients, over the encrypted channel.
- A native notification shows a session title on the computer's screen. The title never passes
  through the relay.

## Test plan

- **Tracker** (web, fake clock): visible, focused, input, idle expiry, return from hidden, wake
  from sleep. The reference's `presence.test.ts` is the base.
- **Relay** (Go, fake clock, memory and Postgres stores): lease set, renew, expire, delete;
  two processes; each rule 1 to 6; duplicate keys; `seen` at the other process; store errors
  push; graceful stop pushes; `presence_only` off and on with old-client sockets.
- **Mixed versions**: old client with new relay, new client with old relay, old agent with
  rule 5, old relay with `cleared`.
- **Desktop, by hand on packaged builds for macOS, Windows and Linux (X11 and Wayland)**:
  what `visibilityState` reports when hidden to the tray; whether page timers and sockets keep
  running hidden for an hour; shell window events; idle and lock detection; notification
  permission, display, click-to-open; do-not-disturb. Record the results in `docs/desktop.md`.
- **End to end**: with a phone registered, walk through each row of "What each surface does"
  and each row of the failure table that can be staged (kill the app, close the lid, pull the
  network).

## Rollout

Each phase ships alone and leaves things no worse than before it.

1. **Leases** (relay, web; no agent release). Lease endpoint and store; the web tracker with
   focus; `hasApp` counts an `active` lease or, until the flag, a browser socket. Ship the web
   client and a desktop build, then turn `presence_only` on. **This fixes the live bug.**
   Until phase 3 an `active` lease simply holds the push back, as a socket does today.
2. **Desktop window and notifications** (desktop only). Shell-reported window state; native
   notifications whenever the app is not `active`. The phone is still pushed at once in that
   case, so for this phase an alert can land on both.
3. **Seen** (relay, web). Rule 2 and rule 6: hold for `seen`, push without it.
4. **Cleared and operator** (agent release, relay, web). Rules 4 and 5; `operator.notice`;
   `notify_operator` through the rule and working without a phone.
5. **Nearby and iOS** (desktop, iOS, relay). Rule 3, which removes phase 2's duplicate; iOS
   leases.

## Where the table disagreed

Every seat rejected the reference branch's route (client → host → `appInUse` on `host.ping`):
it trusts hosts with an account fact, splits when one host is old (`needsPush` still counts
the old host's sockets, `push.go:114`), and relies on `visibilityState` in a hidden webview.
All three moved to clients reporting straight to the relay. Where they differed:

| Question | Codex | Gemini | Chair | Chose |
| --- | --- | --- | --- | --- |
| Transport | A new account control channel carrying `alert.offer/ack/withdraw` | HTTP lease | HTTP lease | HTTP lease. Web is on v1 and the relay can't read channel frames, so it can't offer anything; clients already see every request over their encrypted channels. Codex conceded |
| Suppress or hold | Hold up to 20 s for a per-alert ack | Suppress at once while `active` or `desktop_ready`; no hold, no ack | Hold while the account is active, until it goes away or the host says cleared | Hold 10 s for a per-alert `seen`, then push (rules 2, 6). Codex showed an aggregate hold misses an alert from a machine whose channel is broken; Gemini conceded that instant suppression loses it outright, and that a banner under DND or before a walk-away is lost too |
| Seen but unanswered | Push after the hold regardless | (conceded to the hold) | Keep until the account goes away | Rule 5: kept until the last `active` lease ends. The person was shown it and the badge stays; buzzing their phone while they sit in the app is the noise this fixes |
| Relay crash with alerts held | Replay unresolved requests from the host, or persist the queue | Not raised | Accept the loss | Accept for now: it only affects accounts with someone in the app at that moment. See decisions |
| Native notifications in the tray | Off by default; opt-in "desktop first" mode for one desktop | On, and the phone is suppressed | On when `nearby`, phone after 20 s | On when `nearby`, phone after 20 s. Showing a banner never suppresses the phone, so default-on can't recreate the bug. Codex agreed provided `nearby` is reliable; Gemini agreed to the 20 s escalation |
| Old clients | — | Per-socket `X-Outpost-Presence: 1` on `ws-ticket`; sockets without it keep counting | Server flag stops counting browser sockets | Flag. The live bug is today's desktop builds, which will never send a header and would keep holding pushes back until updated by hand. The flag fails toward the phone. Gemini still prefers the header |
| `seen` key | Opaque alert id through the host channel | Relay's `host`+`seq` | `host`, `session`, request id | `host`, `session`, request id: the client already knows them from its channel; it never sees the relay's `seq` |
| Phones | One designated phone | All | All | All registered phones, as today. Codex withdrew |
| Permission denied | — | Force `away` (later: never report `nearby`) | Never report `nearby` | Never report `nearby`; an app in front still reports `active` |
| Numbers | Renew 10 s, lease 25 s; idle 2 min | Renew 20 s, lease 45 s; idle 3 min (and for `desktop_ready`) | 15 s / 45 s; 2 min, `nearby` 60 s | 15 s / 45 s, matching the host ping. Idle is Andrew's call |
| Two desktops `nearby` | Pick one deterministically | Only one can have input | — | Each shows the banner; the first click sends `seen`. Two screens at one person's desks is harmless, and picking one can pick the wrong one |

## Decided (Andrew, 2026-12-05)

- **Two alert types.** Steer alerts (needs a decision) interrupt and escalate; notifications
  only go to the existing log, or the phone when no app is active. `notify_operator` gains
  `kind: steer | info`, default `steer`. No separate bell. Tunable later.
- **Idle threshold for `active`: 3 min.**
- **Seen but unanswered steer alert while still in the app: pushed after 15 min**, once.
- **Native notifications** are for steer alerts only, when `nearby`, with an off switch in
  Preferences.
- **Accepted as written:** phase 2 duplicates (banner and phone) until phase 5; the 45 s
  unlogged presence state and locally read OS idle time; a relay crash may lose held alerts
  until relay HA makes that worth fixing.
- **Not built yet.** Design only until Andrew says go.
