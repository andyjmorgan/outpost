---
title: Use Outpost on iPhone or iPad
nav: iPhone and iPad
group: Get started
order: 3
description: Follow your agents, answer questions and review changes from iPhone or iPad. The work stays on your hosts.
---

## Open a session on iPhone

Open the [Agent Outpost web console](https://dash.agentoutpost.app/) in Safari and sign in with the account you used to connect your machine. Under **Activity**, select the session you want to follow. The agent runs on its connected host while you read a reply or answer a request.

## Use the native app

If you already have the Outpost iOS app, sign in with the same account to connect to your hosts.

When you add a host, the machine page may ask you to **Sign in again**, even though the app is already signed in. This protects the end-to-end encrypted connection: the new host needs fresh proof linking this iPhone or iPad’s encryption key to your account. Choose **Sign in again**, use the same account on the server’s sign-in page, then return to the machine. You do not need to reinstall the host. See [how this pairing check works](/docs/security/#why-a-new-host-may-ask-you-to-sign-in-again).

The app is your view into the work. Your [Outpost hosts](/docs/) run the coding tools and keep the session history. Switching apps or putting your phone away leaves the agents working there.

The native app screenshots below use demo data.

<div class="app-step">
<div class="app-step-copy">

### Find what needs you

Open Activity to see your sessions across connected hosts. Question and approval indicators help you find an agent waiting for a decision. Select a session to read the conversation.

</div>
<figure class="app-screenshot app-screenshot-phone">

![iPhone Activity showing active and idle sessions, including a question and an approval waiting for a response.](../../assets/ios/iphone-activity.png)

<figcaption>Activity brings running work and pending requests into one view.</figcaption>
</figure>
</div>

<div class="app-step">
<div class="app-step-copy">

### Answer with the context in view

Read the agent’s explanation, then choose an option or write your own answer. You can also use “Chat about this” to discuss the question before deciding.

</div>
<figure class="app-screenshot app-screenshot-phone">

![An iPhone conversation showing Claude’s rate-limiting question, three choices and a field for a custom answer.](../../assets/ios/iphone-question.png)

<figcaption>The question sits beside the work it relates to.</figcaption>
</figure>
</div>

<div class="app-step">
<div class="app-step-copy">

### Review before you allow

When an action needs permission, inspect the command and its working directory before choosing Allow or Deny. Opening the request does not approve it.

</div>
<figure class="app-screenshot app-screenshot-phone">

![An iPhone approval request showing a command, its working directory and separate Stop, Deny and Allow controls.](../../assets/ios/iphone-approval.png)

<figcaption>You make the approval decision in the conversation.</figcaption>
</figure>
</div>

## Review a change on iPad

The wider view keeps your session list beside the conversation. Read a diff with the agent’s explanation, completed plan and test results, then send a follow-up from the same screen.

<figure class="app-screenshot app-screenshot-tablet">

![Outpost on iPad with the Activity sidebar, a code diff, a completed three-step plan and a table of test results.](../../assets/ios/ipad-session-diff.png)

<figcaption>A change and its supporting results in one conversation. Demo data.</figcaption>
</figure>

## Use native app notifications

Allow notifications when the native app prompts you. Notifications need a server with push notifications enabled. Signing out unregisters that installation.

Tap an alert to open its conversation or pending request. Opening an approval alert does not approve the action; review and answer it in the conversation.

The phone can stay quiet while you use Outpost elsewhere. Updated web and desktop apps report whether they displayed a question or approval; otherwise, the phone gets an alert after a short wait. An open iOS connection still suppresses automatic session alerts. See [how Outpost routes notifications](/docs/notifications/) for the timing and older-client limits.

A named agent can use `notify_operator` to send you a note. While you use Outpost in a browser or the desktop app, the note appears there and your phone can stay quiet; otherwise it reaches your registered installations. See [how notes from an agent are routed](/docs/notifications/#ask-an-agent-to-notify-you). A note may include a short message of up to 200 characters, which the relay receives, and Apple too when the note is sent to a phone. Without a message, the alert says “Your Outpost agent needs your attention.” Keep private information out of notification text.

<span id="native-client-protocol"></span>

For native app development, see the repository’s [iOS connection protocol notes](https://github.com/andyjmorgan/outpost/blob/9e3c9cb/docs/relay-telemetry.md#native-ios-clients).
