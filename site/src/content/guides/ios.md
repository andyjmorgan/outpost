---
title: Use Outpost on iPhone or iPad
nav: iPhone and iPad
group: Get started
order: 3
description: Follow your agents, answer questions and review changes from iPhone or iPad. The work stays on your hosts.
---

<span id="use-the-native-app"></span>

## Install the iPhone and iPad app

Download [Agent Outpost from the App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701). It requires iOS or iPadOS 18 or later.

Sign in with the account you used to connect your hosts. Under **Activity**, select a session to read its progress or answer a request. If you have not connected a computer yet, [set up your first host](/docs/).

The app offers Apple, GitHub, Google and Microsoft sign-in. Available controls depend on your installed iOS build; the native app updates separately from your hosts and desktop app.

If **Use a password** appears, it is for an account already given a password by the operator. It does not create an account or add public password registration.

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

Allow waits briefly after the card appears. For a long command, scroll to the end before approving it. This helps you review the whole action before it can run.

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

## Find work and send a prompt

Use the filter button in Activity to choose machines or GitHub repositories. Each category has its own search. Apply the selection to narrow your sessions; the badge shows how many filters are active.

On iPad, the sidebar lists every open session while favorite agents and the Activity heading stay in place. The phone drawer shows up to 10 open sessions. **Machines** marks hosts that cannot reconnect; offline hosts wait quietly until they return.

With the updated native sidebar, [favorite agents](/docs/agents/#keep-favorite-agents-close) appear first in rows of three, followed by working, waiting or failed agents. Use the idle divider to reveal the others. At a wide iPad window size, the sidebar stays visible; narrow windows use the drawer.

At the bottom, **Usage** opens subscription limits and **Notes** opens recent agent messages. With **Preferences → Labs → Inbox** on, a supporting build shows [Inbox](/docs/inbox/) there instead of **Notes**. See [native Inbox availability and controls](/docs/inbox/#turn-on-inbox) if the tray is missing. The [app icon badge](/docs/inbox/#check-the-iphone-or-ipad-app-badge) can also include Inbox counts on supporting builds.

Native [question cards](/docs/inbox/#answer-on-iphone-and-ipad), introduced in TestFlight build 81, let you answer named agents in Inbox. Check that your installed build includes them. Older builds show a fallback note whose reply does not record an Inbox decision.

The **Settings** menu contains **Triggers**, **Machines** and **Preferences**. If a control is missing, check for an app update or use the [web console in Safari](#open-a-session-in-safari).

When starting a session, search the repository and branch pickers instead of scrolling a long list. The app remembers whether you last used a folder or GitHub on each machine.

When you reopen a conversation, a supporting build returns to the message you were reading. A **Last seen** line marks where new content begins. Scroll to the bottom or select the down arrow to follow new replies. Progress stays on this device.

Use **Attachment** in the composer to add an image. If your build offers the microphone button, select **Dictate** and allow microphone and speech recognition access. Review the transcribed prompt before sending it. Recognition runs on the device when supported; otherwise it may use Apple’s speech service. See the [privacy policy](/privacy/).

<span id="start-from-a-remembered-workspace-on-ios"></span>

### Reuse a workspace on iOS

A supporting build shows New session as a native iOS form. The name, machine and group come first, then **Folder** or **GitHub** and where to work. The coding tool, with its remaining usage, the model and **Permissions** sit together above the prompt. Select the check mark to start.

After a successful start, the app remembers your machine on this device, separately for each account. For each machine, it fills in the folder or repository, source branch, worktree choice and group next time. It does not remember the prompt, permissions or new branch name. It suggests a fresh name when you create a branch. If your last machine is offline or a saved branch is gone, choose again before starting.

## Organize work on iOS

On a supporting build, press and hold an ordinary session in Activity to **Pin to top**, **Flag**, set a reminder or **Fork…**. Available actions depend on the session and your access. Use **Flagged only** in the filter panel to find marked work. Pins and flags stay on this device.

A reminder brings you back to a conversation; it does not start an agent turn. Keep the host online to deliver it. See [reminders](/docs/web-console/#set-a-reminder-for-yourself) and [session forks](/docs/session-canvas/) for their behavior and limits.

Open **Triggers** to inspect [schedules and pending wakes](/docs/agents/#see-what-will-run). Supporting builds can edit or pause a schedule and cancel a wake there.

If the agent picker offers Grok, you can start sessions and named agents with it. First [install and sign in to Grok on the host](/docs/grok/). If these controls are missing, check your installed iOS build; updating the host alone does not update the app.

### Group related sessions on iOS

Keep an investigation and its test session together across machines. Each session still runs on its own host. These controls need a native build with Activity groups and a supporting server.

1. On Activity, open **Group**, the stacked-squares button, and choose **Groups**.
2. Press and hold an ordinary session. Under **Move to group**, choose a group or **New group…**. Choose **No group** to leave it ungrouped.

Press and hold a row, then drag it onto a group to move it. Drop it on the ungrouped sessions to remove it. Press and hold a group heading, then drag it onto another heading to change the order. The native app uses these gestures rather than the web console’s **Arrange** button.

Group order and folds follow your account, as does the **Status** or **Groups** choice. The sidebar shares the group order and folds but leaves out empty groups and completed sessions. Its phone drawer still shows up to 10 session rows across the open sections.

Press and hold a group heading for **Rename…**, **Complete all…** or **Delete…**. Completing a group acts on its open sessions shown under the current filters. Check the confirmation count and any warning about stopping work; sessions can be reopened. Deleting a group keeps its sessions.

On a supporting iPad build, **Rows** and **Cards** beside **Group** change how sessions appear. Cards need an app window at least 768 points wide; narrower windows show rows. The choice follows your account. Press and hold a card for the same actions as a row. iPhone shows rows.

A fork joins the original session’s group. If it starts but does not join, use **Move to group** on its row. See [forks and shared working folders](/docs/session-canvas/#fork-from-a-reply) before starting parallel work.

## Import a CLI conversation

On a supporting build, open the host under **Machines**, then choose **Import Session…** from its three-dot menu.

Close the CLI conversation before importing it. You need steering access and host v0.1.507 or later. Follow the [import guide](/docs/import-sessions/) to select a conversation, check its working folder and choose between resuming or forking it. The coding tool and project remain on the host.

## Inspect a background task

Open a task from the session’s controls to read its command, status and saved output. Stop appears for a running task the coding tool can stop separately. See [background task details](/docs/tasks-and-subagents/#inspect-a-background-command).

On a supporting build and service, the optional [Background work view](/docs/tasks-and-subagents/#find-background-work-on-iphone) lets you check commands and subagents across your machines from Activity.

## Use native app notifications

Allow notifications when the native app prompts you. Notifications need a server with push notifications enabled. Signing out unregisters that installation.

Tap an alert to open its conversation or pending request. Opening an approval alert does not approve the action; review and answer it in the conversation.

Updated native builds report when Outpost is in the foreground and give up that status when you leave it. A connection left open in the background no longer keeps automatic phone alerts quiet on the hosted service.

While the iOS app is in front, automatic session alerts stay quiet across your account. Unlike updated web and desktop apps, iOS does not yet report which individual requests it displayed, so the 10-second display check and later unanswered-request reminder do not apply while it is active. Notes sent by an agent can appear as banners over the native app. See [how Outpost routes notifications](/docs/notifications/) for older-build limits.

An agent with `notify_operator` can send you a note. While you use Outpost in a browser or the desktop app, the note appears there and your phone can stay quiet; otherwise it reaches your registered installations. See [how notes from an agent are routed](/docs/notifications/#ask-an-agent-to-notify-you). A note may include a short message of up to 200 characters, which the relay receives, and Apple too when the note is sent to a phone. Without a message, the alert says “Your Outpost agent needs your attention.” Keep private information out of notification text.

<span id="native-client-protocol"></span>

For native app development, see the repository’s [shared relay connection protocol](https://github.com/andyjmorgan/outpost/blob/main/docs/contract.md#14-the-client-socket-api-v2). Updated iOS builds use one relay connection for all machines, with an encrypted channel for each. The hosted service no longer accepts the older per-machine connection. If machines appear online but never open, [update the app](/docs/updates/#if-machines-appear-online-but-will-not-open).

<span id="open-a-session-on-iphone"></span>

## Open a session in Safari

You can also open the [Agent Outpost web console](https://dash.agentoutpost.app/) in Safari. Sign in with the same account and select a session under **Activity**. Safari does not provide the native app’s push notifications.
