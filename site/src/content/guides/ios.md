---
title: Use Outpost on iPhone or iPad
nav: iPhone and iPad
group: Get started
order: 3
description: Follow a session in Safari or use notifications if you already have the native iOS app.
---

## Open a session on iPhone

Open the [Agent Outpost web console](https://dash.agentoutpost.app/) in Safari and sign in with the account you used to connect your machine. Under **Activity**, select the session you want to follow. The agent runs on its connected host while you read a reply or answer a request.

## Use the native app

If you already have the Outpost iOS app, sign in with the same account to connect to your hosts. If a new machine asks you to sign in again, refresh your sign-in before retrying the connection.

## Use native app notifications

Allow notifications when the native app prompts you. Notifications need a server with push notifications enabled. Signing out unregisters that installation.

Tap an alert to open its conversation or pending request. Opening an approval alert does not approve the action; review and answer it in the conversation.

A named agent can use `notify_operator` to send you a status alert. An explicit alert reaches registered installations even while a browser is open. It may include a short message of up to 200 characters, which the relay and Apple receive for the lock screen. Without a message, the alert says “Your Outpost agent needs your attention.” Keep private information out of notification text.

<span id="native-client-protocol"></span>

For native app development, see the repository’s [iOS connection protocol notes](https://github.com/andyjmorgan/outpost/blob/9e3c9cb/docs/relay-telemetry.md#native-ios-clients).
