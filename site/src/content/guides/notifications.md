---
title: When an agent needs you
nav: Notifications
group: Work with agents
order: 4.3
description: Set up desktop and phone alerts. Learn when each device stays quiet.
---

Outpost can alert you when an agent needs an approval or an answer. Use desktop notifications while you work in another app, and iPhone notifications when you step away. Opening an alert never approves an action.

In updated web, desktop and native iOS clients, **Needs you** and request alerts open the subagent that owns the question, when applicable. Read and answer it there. If that request has already ended, Outpost says it is no longer waiting instead of opening a different question.

## Set up your alerts

On your computer, install the [desktop app](/docs/desktop/) and allow notifications in your operating system. In Outpost, open **Preferences → Notifications** and enable **Notify me on this computer**. It is on by default and applies only to that computer. macOS asks for permission after sign-in.

On iPhone or iPad, [install Agent Outpost from the App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701), sign in with the same account as your other devices and allow notifications when prompted. Signing out unregisters that installation. Safari alone does not provide these native push notifications.

Use desktop v0.1.384 or later for the behavior below. Reload the web console when it offers an update. Some rules also need host agent v0.1.382 or later on the machine running the session; those say so. These rules describe the hosted Outpost service. A self-hosted server needs the corresponding release and [Apple push configuration](https://github.com/andyjmorgan/outpost#configure-apple-push-on-the-relay).

## While you use Outpost

The web console or desktop app counts as active when its window is visible, focused and has received input within three minutes. Returning focus to it also counts as activity. A background tab or an app left in the tray does not count.

When an approval or question arrives, Outpost waits up to 10 seconds for an active app to report that it displayed the request. This can be an in-app alert or the request in your open conversation. If the app reports it in time, your phone stays quiet. Otherwise, Outpost sends the phone alert.

“Displayed” does not mean you read or approved it. You still answer in the conversation. Completion and failure alerts stay off the phone while an app is active; they do not use this 10-second wait.

A displayed request does not stay quiet indefinitely. Outpost alerts your phone once if the request is still unanswered when no app is active any more, or 15 minutes after it was displayed. Answering the request cancels that alert. This needs host agent v0.1.382 or later; with an older agent, a displayed request does not reach your phone later.

While sessions wait for you, the browser tab’s title starts with their count, and the desktop app’s tray icon shows a dot.

An active older desktop app that reports activity but cannot confirm displayed requests can still keep the phone quiet. Update every desktop app you use.

### While the iOS app is in front

Updated native iOS builds report active status while Outpost is in the foreground and give it up when you leave the app. A background connection alone no longer keeps automatic alerts quiet on the hosted service.

iOS does not yet confirm which requests it displayed. While it reports itself active, automatic session alerts stay off the phone without the 10-second check or the later unanswered-request reminder. It stays active while the app remains in front, even without recent input; auto-lock ends that status.

Notes from an agent use a separate path. Current native builds can show those notes as banners while Outpost is in front. Older builds report no activity and suppress banners over themselves: other registered devices may receive alerts even while you use that older app. Update the native app separately from the host.

## While you work in another app

The desktop app can show a system notification for an approval, a question or [a note from an agent that needs you](#ask-an-agent-to-notify-you) while Outpost is behind another window, in the tray or idle. Your screen must be unlocked, and you must have used the computer’s keyboard or mouse within the last minute.

Select the notification to bring Outpost forward and open the session. Outpost removes it when the request is answered, except on Windows, where the system notification may remain. Completed and failed sessions do not create desktop system notifications.

While the desktop app can notify you this way, Outpost waits 20 seconds before alerting your phone. Open the session within that time, from the notification or any other way, and your phone stays quiet. The request then counts as displayed, with the same later alert if you leave it unanswered. Bringing Outpost forward without opening that session does not count: your phone is alerted when the 20 seconds end.

The app checks every 15 seconds whether you are at the computer. Just after you walk away, an alert can still wait the 20 seconds; just after you return, it can arrive on both devices.

Turning off **Notify me on this computer** disables that computer’s system notifications and this wait, so your phone is alerted at once.

On Linux, notifications need a working system notification service and a supported way to detect recent input. GNOME supports this; X11 needs `libXss` (`libxss1` on Debian or Ubuntu, `libXScrnSaver` on Fedora). On KDE and other Wayland desktops without a supported input-activity source, Outpost cannot show these notifications, so your phone is alerted without the 20-second wait.

## When you step away

With no app active and no desktop app able to notify you, eligible phone alerts go out without waiting. Your host and phone must be connected, and push notifications must be enabled. Notification permissions, selected alert types and your phone’s Focus settings can affect delivery.

If an app crashes, sleeps or loses its network, its status expires within 45 seconds. This stops a disconnected window from keeping the phone quiet indefinitely.

## Ask an agent to notify you

Ask an agent in any Outpost coding session to tell you when it needs attention or when a job is done. When `notify_operator` is available, the agent uses it for the note. Named agents use it too. It chooses one of two kinds: a note that needs you (`steer`, the default) or a note for your information (`info`). Outpost shows the note where you are:

| You are | A note that needs you | A note for your information |
| --- | --- | --- |
| using the web console or desktop app | An alert in the app. Your phone is alerted only if no app reports displaying it within 10 seconds. | An alert in the app. Your phone stays quiet. |
| at the computer, in another app | A desktop system notification. Your phone is alerted only if you do not open it within 20 seconds. | Your phone is alerted. |
| away from the computer | Your phone is alerted. | Your phone is alerted. |

A note is sent once. Unlike an approval or question, a note that an app displayed does not reach your phone later. With [Inbox](/docs/inbox/) enabled, supporting web, desktop and native iOS apps let you return to saved notes and reply. The older Notes bell is described below.

The native iOS app receives agent notes through push notifications and can show them as foreground banners. Its active status alone does not count as displaying a note.

Three limits apply:

- the machine needs host agent v0.1.382 or later; a note from an older agent alerts your phone wherever you are
- an app that has not been reloaded or updated since notes were added displays none, so your phone is alerted
- the alert types you select on your phone apply to automatic session alerts only; a registered phone receives notes of both kinds

The short alert message can include up to 200 characters. Without a message, the note says “Your Outpost agent needs your attention.” The relay receives that text even when your phone is not alerted, so keep private information out of it.

## Return to an Inbox decision

A [question filed by a named agent](/docs/inbox/#answer-a-named-agents-question) uses the routing for a note that needs you. In supporting web and desktop apps, its in-app alert opens the Inbox card.

Native builds with [Inbox question support](/docs/inbox/#answer-on-iphone-and-ipad) let you open and answer the card too. Older native builds show a fallback note. Answer that card in the web console or desktop app; replying to the fallback note does not record a decision.

These questions do not use the later unanswered-approval reminder. They alert again when a snooze ends or at a time the asking agent set. See [putting a decision aside](/docs/inbox/#put-a-decision-aside). Opening the alert or selecting a recommended option does not send an answer.

## Find recent notes

With **Preferences → Labs → Inbox** enabled, use [Inbox](/docs/inbox/) for notes saved on your hosts and shared across connected clients. It replaces the Notes bell in supporting web, desktop and native iOS apps. Native Inbox needs a build that includes it; see [iPhone and iPad availability](/docs/inbox/#turn-on-inbox).

When Inbox is off, open **Notes**, the bell at the bottom of the sidebar, to find an agent’s message after its alert disappears. On a phone browser, open the navigation drawer first. Use an updated web console or desktop v0.1.552 or later.

The list keeps the latest 40 notes received by this browser or desktop app, newest first. Selecting an entry removes it from the list and opens its conversation when available. Choose **Clear** to empty the list. Opening the conversation elsewhere does not clear it.

Notes stay in this browser’s or desktop app’s local storage; they do not sync across devices. Clearing that storage removes them. If storage is unavailable, the list lasts only while the page stays open. This list is separate from notes shown in the conversation.

Native iOS builds with the older Notes view show **Notes** at the bottom of the sidebar or phone drawer when Inbox is off or unavailable. The list keeps up to 40 recent notes received through the app’s connections to its hosts. Selecting one removes it and opens its conversation when available; **Clear** removes the list.

Native notes stay on that device and do not sync with the browser or desktop app. The list is not a history of every push notification delivered while the app was away. See [native navigation](/docs/ios/#find-work-and-send-a-prompt) if the bell is missing.

## Read a note in the conversation

Updated web and desktop apps keep a note sent by the agent visible in the conversation, outside folded tool steps. Supporting native iOS builds do the same. You can read its message without expanding the tool call.

| Label | What happened |
| --- | --- |
| Notifying you | The call is still sending |
| Notified you | The agent sent a note for your information |
| Needs you | The agent sent a note asking for your attention |
| Not sent | The call failed; any reported reason appears with the note |

These labels describe the agent’s notification call. They do not confirm that a particular device displayed the alert or that you read it. The [routing rules above](#ask-an-agent-to-notify-you) still decide where it appears.

## Show who sent an iPhone notification

A note sent by an agent shows who sent it. A named agent’s note can show its name and icon; an ordinary session uses the coding tool’s name and a generic Outpost picture. Session titles are not sent.

This needs a supporting iOS build, host v0.1.515 or later and server support. If an icon cannot load or the phone cannot display it, the notification still arrives in its ordinary form. Web and desktop notices keep their existing appearance.

Use a PNG or JPEG for a named agent’s notification icon. SVG icons can display inside the apps, but the notification extension cannot decode them. An SVG notification icon falls back to a plain alert. See [choosing an icon for apps and notifications](/docs/agents/#choose-an-icon-for-apps-and-notifications).

Notification icons have these limits:

| Requirement | Limit |
| --- | --- |
| Icon URL | HTTPS, at most 512 bytes, with no username or password in the URL. The final image response must also use HTTPS. |
| Download | At most five seconds and 1 MiB. The phone must receive a successful image response. |
| Image | A raster image the phone can decode. It becomes a PNG with a longest side of at most 256 pixels. |

The recommended 256 × 256 PNG under 512 KiB also fits the native app’s smaller file limit. The icon’s own colors are used; **Icon color** does not tint this PNG.

Outpost and Apple receive the sender’s name and any icon URL. Your phone fetches the icon, so the icon’s host can see its IP address.

## What notification routing shares

The relay receives a temporary status (active, at the computer or away) and confirmation that a particular request was displayed. These reports include machine, session and request identifiers, but no conversation text. The relay cannot decrypt session traffic. Keyboard and mouse events stay on your computer.

Desktop notification text comes from the app’s encrypted session connection and is passed to your operating system’s notification service. The message in a note from an agent is the exception: the relay receives it as well. Phone notifications use a separate path: the relay and Apple receive their wording, including any message from `notify_operator`. See [encryption boundaries](/docs/security/#notification-messages) and the [privacy policy](/privacy/).
