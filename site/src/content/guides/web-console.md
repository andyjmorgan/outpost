---
title: Use the Outpost console
nav: Using the console
group: Get started
order: 2.5
description: Find sessions, send commands and review work in the web console or desktop app.
---

<span id="open-the-web-console"></span>

## Open the console

Open the [web console](https://dash.agentoutpost.app/) in a browser, or use the [desktop app](/docs/desktop/). Sign in with the account you used to connect your host. Both use the same session controls.

Under **Activity**, open a session or choose **New**. Under **Machines**, select a host to see its status and tools. If you have not connected a host yet, follow the [quickstart](/docs/).

## Start from a remembered workspace

**New** on Activity opens a wide dialog on a computer and a full-screen form on a phone. It needs an updated web console or desktop app. Supporting iPhone and iPad builds offer the same form; see [New session on iOS](/docs/ios/#start-from-a-remembered-workspace-on-ios).

1. Choose **New** on Activity. On the first visit, **Workspace** is expanded.
2. Select a machine, then a **Folder** or a **GitHub** repository when available. Choose the source branch and whether to [use a separate worktree](/docs/github/).
3. Check the coding tool, model and permissions, write the task, then choose **Create**.

After a successful start, this browser or desktop app remembers your last machine and keeps a workspace for each machine, separately for each account. It remembers the folder or repository, source branch, worktree choice and selected group. Workspace memory stays on this device.

Next time, the prompt is blank and the location and branches appear in a summary. Choose **Expand** or the location to edit the workspace. Select the branch summary, labelled **Edit new branch**, to open the branch field.

Outpost generates a fresh branch name for a new worktree. If a saved choice is unavailable, the controls reopen so you can correct it. Workspace memory does not save your prompt, permissions or generated branch and worktree path.

Choose a group before creating the session. If the session starts but cannot join its group, use **Move to group** on Activity to fix its membership.

## Organize the sidebar

The sidebar keeps **Agents** above **Activity**. At desktop width, its Activity section lists every open ordinary session. On a phone, it shows up to 10 open sessions; open Activity for the full list. Use the Agents chevron to show idle agents; working, waiting and failed agents remain visible. Agents and Terminals remember whether you left them expanded.

You can [star named agents](/docs/agents/#keep-favorite-agents-close) to keep all your favorites together at the top.

The bottom icon row opens **Usage**, **Triggers**, **Machines** and **Preferences**. With [Inbox](/docs/inbox/) enabled, its icon sits between Triggers and Machines. Otherwise, the row includes the [Notes bell](/docs/notifications/#find-recent-notes). Both let you return to an agent’s message after its alert disappears.

Hover over an icon or focus it with the keyboard to read its label. On supporting web and desktop versions, the Inbox badge counts open questions and unread notes. Its label gives the separate counts; snoozed questions are left out. The sidebar stays at its full width on a computer. On a phone, open the navigation drawer.

## Find sessions across projects

Choose **Filters** beside **New** in Activity. On a narrow screen, use the funnel icon. Select machines, GitHub repositories or **Flagged only**. Each choice applies immediately; **Show N sessions** closes the panel, and closing it keeps your selection.

Within each category, a session can match any selected item. When both categories are selected, it must match a selected machine and a selected repository. A repository can match even when it is a secondary project touched by the session.

The filter button’s badge shows the number of active selections. Choose **Reset all** in the panel to remove them, or **Clear filters** if nothing matches.

## Group related work

Keep a bug investigation and its test session together in a group named “Checkout fix”, even when they run on different machines. Each session keeps running on its original host. Groups contain ordinary sessions; named agents stay in **Agents**.

On Activity, open the grouping button, initially labelled **Status**, and choose **Groups**. This needs an updated web console or desktop app.

1. Open a session’s three-dot menu and choose **Move to group → New group…**.
2. Enter a name and choose **Create**. Outpost creates the group and adds that session.
3. For the other session, choose **Move to group** and select the same group.

With an updated web console or desktop app, you can also group a session from two other places:

- **In New session**, open **Group** and choose a group, or **New group…** at the end of the list. Naming the group selects it for the session you’re about to start. Your prompt, attachments and other choices stay as they were, and **Cancel** keeps the group you had chosen.
- **In an open session**, open the three-dot menu in its header and choose **Move to group**. It works the same way as the menu on an Activity row.

After you create a group from either place, Outpost shows **Group created**. While Activity is grouped by **Status**, the message offers **Show groups**, which switches Activity to **Groups**. Outpost doesn’t switch the view on its own. From New session, the message appears once that dialog closes.

A session belongs to one group at a time. Choose **None** to take it out. Use the group heading’s menu to **Rename…** or **Delete…** the group. Deleting a group keeps its sessions.

On an updated phone browser, the row menu and the open session’s menu list the groups directly under **Move to group**. Select one there; a second menu does not open beside it.

Sessions without a group appear first, followed by your groups and **Complete**. A folded group shows a warning dot and count when a session needs you. Filters narrow this view too.

With an updated web console or desktop v0.1.559 or later and supporting server, groups follow your account’s saved order. A new group goes first. An empty group stays where you put it and is folded by default. Drag a group heading with a mouse or pen to reorder it, or use **Move up** and **Move down** in its menu, including on touchscreens.

While grouped this way, you can drag a row or card onto another group, including a folded one, with a mouse or pen. Drop it on the ungrouped sessions to remove it from its group. Press Escape to cancel. On touchscreens, use **Move to group**, or the phone controls below.

The sidebar follows the same group order and shares their open or folded state with Activity. Empty groups and completed sessions stay on the Activity page. The phone drawer shows up to 10 session rows across the open sections. Choose **Status** to return to grouping by session state.

These updated clients save group order and folds, **Status** or **Groups**, **Rows** or **Cards**, and folded status sections with your account. A local copy of the layout helps the page open quickly. If a layout change does not save, it may revert. Try again when connected. A failed group reorder or fold is undone too.

Groups and memberships also follow your account. With an updated service and app, changes from another device or an MCP agent refresh the open group view automatically. The app reloads groups after reconnecting too.

Group names are stored by Outpost Cloud; see [what the server can read](/docs/security/#what-outpost-cloud-sees). You can also [ask an agent to organize sessions through MCP](/docs/mcp/#keep-related-sessions-in-a-group).

### Arrange groups on a phone

In the updated web console on a phone, choose **Groups** on Activity, then tap **Arrange**, the grip icon beside the grouping control. It appears only in the grouped view at phone width.

Drag a row by its grip onto another group, or onto the ungrouped sessions to remove it from its group. Drag a group heading’s grip to reorder groups. Drag from the grip without a long press.

While **Arrange** is on, grips replace row and group menus. Tap it again to restore the menus. On a wider touchscreen, use **Move to group** and the group menu’s **Move up** or **Move down**.

The native iPhone and iPad app uses different gestures. See [grouping work on iOS](/docs/ios/#group-related-sessions-on-ios).

### Finish work in a group

Choose **Complete all…** in the group heading’s menu to complete the open sessions shown in that group. Check the confirmation count, especially if filters are active. It warns when working or waiting sessions will stop. You can reopen each session later.

If some sessions cannot be completed, Outpost reports how many failed. Retry when their machines are online. Deleting a group only removes its grouping; it does not complete or delete the sessions.

## Choose rows or cards

Use the **Rows** and **Cards** controls beside the grouping button on a tablet or computer. Both work with **Status** or **Groups**. Updated web and desktop clients save the choice with your account, as described above. Phone layouts always use rows.

Cards show the coding agent’s mark, session state, machine, repository and latest pull request. Open a card to enter its conversation. Its three-dot menu keeps the same actions as a row, with the flag beside it and any reminder time near the title.

While a host reconnects, working dots disappear because Outpost cannot confirm what the session is doing.

## Keep track of a session

Open the three-dot menu on an Activity row or card. **Pin to top** keeps the session above others in its current section, whether you group by status or by your own groups. **Flag** marks work you want to find again with **Flagged only**. Pins and flags stay in this browser or desktop app; they do not sync to your other devices.

When available, **Fork…** starts another conversation from the session’s current history. **Mark complete** and **Reopen** are in the same menu. See [forks](/docs/session-canvas/) and [finishing a session](/docs/tasks-and-subagents/#finish-a-session).

To clear old completed conversations, choose a retention period under **Preferences → Completed sessions**. The default keeps them. See [automatic deletion and worktree cleanup](/docs/tasks-and-subagents/#delete-completed-sessions-automatically) before changing it.

## Set a reminder for yourself

In the Activity row or card menu, use **Remind me** to choose **In an hour**, **Tomorrow** at 09:00 or **Custom…**. Times use this device’s time zone. You can change the time or choose **Clear reminder** before it is due.

A reminder notifies you to return to the session. It does not send the agent a prompt or start a turn. After it fires, the row shows **Reminder**; opening the session clears it when you have steering access. You can also choose **Dismiss reminder**.

Reminders need an online host running v0.1.423 or later and steering access. If the menu is missing, check the [host’s update status](/docs/updates/). Keep the host running so it can deliver the reminder. To have an agent do work later, use a [schedule or wake](/docs/agents/#see-what-will-run).

## Manage machines and scheduled work

Select a row in **Machines** to inspect its host and software. Use the row’s three-dot menu to **Rename** or **Remove** it.

Open **Triggers** to see named agents’ schedules and pending wakes. You can edit or pause a schedule and cancel a wake there. See [what will run and when](/docs/agents/#see-what-will-run).

## When a machine cannot reconnect

A red count on **Machines** means some hosts could not reconnect after repeated attempts. Expand the sidebar or open the phone drawer to see it. Open Machines to see which hosts are unreachable. The reconnecting message clears after the failed attempts; the badge clears when a host reconnects or is removed.

An offline host stays quiet until it appears online again. Check its network connection and whether the computer is awake. If a new host asks for **Sign in again**, that is a [device-pairing security check](/docs/security/#why-a-new-host-may-ask-you-to-sign-in-again); finish the sign-in before retrying.

<span id="move-between-desktop-and-android"></span>

## Continue on another device

Open Outpost on the other device and sign in with the same account. Select the session under **Activity** to read its replies, review **Changes** or answer a pending approval. Closing the app or browser leaves the agent running on its host.

At desktop width, you can also [open a terminal](/docs/terminal/). See [iPhone and iPad access](/docs/ios/) for Safari and native app notifications.

A background browser tab does not keep your phone quiet. While you use the console, it reports when it displays an approval or question so Outpost can avoid a duplicate phone alert. See [when notifications reach each device](/docs/notifications/).

## Copy a conversation ID

In a supporting web or desktop build, open **Details → Workspace** to find the coding tool’s conversation ID. The label follows the tool, such as **Claude Code ID**. Choose **Copy ID** to refer to that conversation outside Outpost. The row appears once the tool has reported an ID; the native iPhone and iPad app does not include these controls.

### Resume Claude Code on the host

Finish a review on your phone, then continue Claude Code in a terminal on your development machine. Use an ordinary session with the default sign-in and host v0.1.386 or later.

1. In **Details → Workspace**, choose **Copy resume command** beside **Claude Code ID**.
2. Finish any active work and save the Inbox reports you need. Choose **Mark complete** from the session menu before running the command. [Completing a session](/docs/tasks-and-subagents/#finish-a-session) stops its coding process and removes its saved Inbox notes; stopping a turn alone is not enough.
3. Open a terminal on the session’s host machine, under the same user and default Claude Code sign-in. On Windows, use PowerShell. Paste the copied command. If it does not change folders, open the session’s original working folder first, then run it.

Keep the Outpost session complete while you work in the terminal. Do not run the same conversation in both places at once. Named agents do not have **Mark complete**. Other coding tools and named sign-in profiles do not offer a generated resume command.

## Work in the session canvas

Ask the agent for a diagram, a screenshot or a chart and inspect it in the conversation. You can also fork a reply to try a different approach. See [diagrams, images and session forks](/docs/session-canvas/).

With **Preferences → Labs → Claude artifacts** enabled, if your Claude Code session creates an artifact on claude.ai, supporting clients keep its link outside folded steps. See [opening and previewing Claude artifacts](/docs/session-canvas/#open-a-claude-artifact) for availability and preview limits.

If a CLI opens a sign-in URL or an MCP tool asks for input, the session gives you a place to act on it. See [sign-in links and tool requests](/docs/sign-ins-and-requests/).

To inspect a long-running command, talk to a child agent or finish the session, see [tasks and subagents](/docs/tasks-and-subagents/).

## Pick a command or skill

Type `/` at the start of a message to open the command picker. In Codex, type `$` within a message to find an enabled workspace skill. Select a suggestion and add any arguments before sending it.

Claude Code and Gemini supply their command lists through their CLIs. Codex offers `/compact`, `/review` and `/goal` alongside skills. A recognized slash command sent during a running turn waits for its own turn.

## Follow repository work

**Activity** and the session’s **Details** show repositories touched by the session and associated pull requests. Open a PR link to inspect its current status on GitHub.

## Reload after configuration changes

After changing MCP servers, skills or plugins, open the session menu and choose **Reload harness**. This restarts the coding CLI while keeping the conversation, settings and draft. First finish or stop the active turn and background work, and answer or dismiss pending requests.

When the web console shows **Outpost was updated**, choose **Reload** to load the new web app. That reload refreshes the browser page; it does not reload the coding CLI.

## Try an optional feature

Open **Preferences → Labs** to choose optional features for your account. Your choices follow you across devices; each feature still needs a supporting host and app.

Use the guide for the task you want to try:

- [OpenCode](/docs/opencode/) to use its models and sign-ins
- [Pi](/docs/pi/) to use its models and sign-ins
- [Inbox](/docs/inbox/) to review reports, answer named agents’ questions and return to reminders
- [Session replies](/docs/teamwork/#hear-back-from-a-new-session) to let a local agent hear when a new session finishes, fails or stalls
- [Background work on iPhone](/docs/tasks-and-subagents/#find-background-work-on-iphone) to check running commands and subagents across your machines
- [MCP Apps](/docs/session-canvas/#view-an-mcp-app) to display a compatible tool's view alongside its result
- [Claude artifacts](/docs/session-canvas/#open-a-claude-artifact) to reopen and preview pages from Claude Code
- [Update CLIs when idle](/docs/updates/#update-clis-when-idle) to let each enabled machine update coding tools after a waiting period and an idle check
- [Retry slow starts](/docs/updates/#if-the-cli-did-not-start-in-time) to try opening a coding CLI once more after a startup timeout
- [Agent migration](/docs/agents/#back-up-or-move-an-agent) to choose working folders, back up or move named agents, and hand off coding sessions

[Activity groups](#group-related-work), the [new session layout](#start-from-a-remembered-workspace) and [named schedules](/docs/agents/#give-one-agent-several-schedules) no longer need Labs switches on updated services. Named schedules still need a compatible host and app.

A server operator can set an option for everyone. In that case its switch is absent from Labs.
