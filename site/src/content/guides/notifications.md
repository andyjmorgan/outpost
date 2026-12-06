---
title: When an agent needs you
nav: Notifications
group: Work with agents
order: 4.3
description: Set up desktop and phone alerts. Learn when each device stays quiet.
---

Outpost can alert you when an agent needs an approval or an answer. Use desktop notifications while you work in another app, and iPhone notifications when you step away. Opening an alert never approves an action.

## Set up your alerts

On your computer, install the [desktop app](/docs/desktop/) and allow notifications in your operating system. In Outpost, open **Preferences → Notifications** and enable **Notify me on this computer**. It is on by default and applies only to that computer. macOS asks for permission after sign-in.

On iPhone or iPad, allow notifications in the native Outpost app. Sign in with the same account as your other devices. Signing out unregisters that installation. Safari alone does not provide these native push notifications.

Use desktop v0.1.377 or later for the behavior below. Reload the web console when it offers an update. These rules describe the hosted Outpost service; other servers need the corresponding notification and presence support enabled.

## While you use Outpost

The web console or desktop app counts as active when its window is visible, focused and has received input within three minutes. Returning focus to it also counts as activity. A background tab or an app left in the tray does not count.

When an approval or question arrives, Outpost waits up to 10 seconds for an active app to report that it displayed the request. This can be an in-app alert or the request in your open conversation. If the app reports it in time, your phone stays quiet. Otherwise, Outpost sends the phone alert.

“Displayed” does not mean you read or approved it. You still answer in the conversation. Completion and failure alerts stay off the phone while an app is active; they do not use this 10-second wait.

Two compatibility limits matter:

- an active older desktop app that reports activity but cannot confirm displayed requests can still keep the phone quiet; update every desktop app you use
- an iOS app with an open connection to a host still keeps automatic session alerts off the phone, without the 10-second check

## While you work in another app

The desktop app can show a system notification for an approval or question while Outpost is behind another window, in the tray or idle. Your screen must be unlocked, and you must have used the computer’s keyboard or mouse within the last minute.

Select the notification to bring Outpost forward and open the session. Outpost removes it when the request is answered, except on Windows, where the system notification may remain. Completed and failed sessions do not create desktop system notifications.

A desktop system notification does not yet hold back the phone alert. You may receive both. Turning off **Notify me on this computer** only disables that computer’s system notifications.

On Linux, notifications need a working system notification service and a supported way to detect recent input. GNOME supports this; X11 needs `libXss` (`libxss1` on Debian or Ubuntu, `libXScrnSaver` on Fedora). On KDE and other Wayland desktops without a supported input-activity source, Outpost cannot show these notifications. Phone routing is unchanged.

## When you step away

With no app active and no iOS host connection open, eligible phone alerts go out without the 10-second wait. Your host and phone must be connected, and push notifications must be enabled. Notification permissions, selected alert types and your phone’s Focus settings can affect delivery.

If an app crashes, sleeps or loses its network, its active status expires within 45 seconds. This stops a disconnected window from keeping the phone quiet indefinitely.

## Ask an agent to notify you

Ask a named agent to tell you when it needs attention or when a job is done. It sends a note with `notify_operator` and chooses one of two kinds: a note that needs you (`steer`, the default) or a note for your information (`info`). Outpost shows the note where you are:

| You are | A note that needs you | A note for your information |
| --- | --- | --- |
| using Outpost | An alert in the app. Your phone is alerted only if no app reports displaying it within 10 seconds. | An alert in the app. Your phone stays quiet. |
| away from Outpost | Your phone is alerted. | Your phone is alerted. |

A note is sent once. Unlike an approval or question, a note that an app displayed does not reach your phone later.

Three limits apply:

- the machine needs host agent v0.1.382 or later; a note from an older agent alerts your phone wherever you are
- an app that has not been reloaded or updated since notes were added displays none, so your phone is alerted
- the alert types you select on your phone apply to automatic session alerts only; a registered phone receives notes of both kinds

The agent can include up to 200 characters. Without a message, the note says “Your Outpost agent needs your attention.” The relay receives that text even when your phone is not alerted, so keep private information out of it.

## What notification routing shares

The relay receives a temporary active or away status and confirmation that a particular request was displayed. These reports include machine, session and request identifiers, but no conversation text. The relay cannot decrypt session traffic. Keyboard and mouse events stay on your computer.

Desktop notification text comes from the app’s encrypted session connection and is passed to your operating system’s notification service. Phone notifications use a separate path: the relay and Apple receive their wording, including any message from `notify_operator`. See [encryption boundaries](/docs/security/#notification-messages) and the [privacy policy](/privacy/).
