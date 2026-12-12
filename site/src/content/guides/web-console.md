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

## Organize the sidebar

The sidebar keeps **Agents** above **Activity**. At desktop width, its Activity section lists every open ordinary session. On a phone, it shows up to 10 open sessions; open Activity for the full list. Use the Agents chevron to show idle agents; working, waiting and failed agents remain visible. Agents and Terminals remember whether you left them expanded.

You can [star named agents](/docs/agents/#keep-favorite-agents-close) to keep all your favorites together at the top.

The bottom icon row opens **Usage**, **Notes**, **Triggers**, **Machines** and **Preferences**. Hover over an icon or focus it with the keyboard to read its label. The sidebar stays at its full width on a computer. On a phone, open the navigation drawer. Use [Notes](/docs/notifications/#find-recent-notes) to return to an agent’s message after its alert disappears.

## Find sessions across projects

Choose **Filters** beside **New** in Activity. On a narrow screen, use the funnel icon. Select machines, GitHub repositories or **Flagged only**. Each choice applies immediately; **Show N sessions** closes the panel, and closing it keeps your selection.

Within each category, a session can match any selected item. When both categories are selected, it must match a selected machine and a selected repository. A repository can match even when it is a secondary project touched by the session.

The filter button’s badge shows the number of active selections. Choose **Reset all** in the panel to remove them, or **Clear filters** if nothing matches.

## Group related work

Keep a bug investigation and its test session together in a group named “Checkout fix”, even when they run on different machines. Each session keeps running on its original host. Groups contain ordinary sessions; named agents stay in **Agents**.

In an updated web console or desktop v0.1.550 or later, turn on **Preferences → Labs → Groups on Activity**. It starts off. On Activity, open the grouping button, initially labelled **Status**, and choose **Groups**.

1. Open a session’s three-dot menu and choose **Move to group → New group…**.
2. Enter a name and choose **Create**. Outpost creates the group and adds that session.
3. For the other session, choose **Move to group** and select the same group.

A session belongs to one group at a time. Choose **None** to take it out. Use the group heading’s menu to **Rename…** or **Delete…** the group. Deleting a group keeps its sessions.

Sessions without a group appear first. Groups with open sessions follow, then empty groups and **Complete**. A folded group shows a warning dot and count when a session needs you. Filters narrow this view too.

While grouped this way, you can drag a row or card onto another group, including a folded one, with a mouse or pen. Drop it on the ungrouped sessions to remove it from its group. Press Escape to cancel. On touchscreens, use **Move to group**; dragging scrolls the page.

The sidebar follows the same groups and shares their open or folded state with Activity. Empty groups and completed sessions stay on the Activity page. The phone drawer shows up to 10 session rows across the open sections. Choose **Status** to return to grouping by session state.

Groups and memberships follow your account. The grouping choice and folded sections stay on this device. Group names are stored by Outpost Cloud; see [what the server can read](/docs/security/#what-outpost-cloud-sees). You can also [ask an agent to organize sessions through MCP](/docs/mcp/#keep-related-sessions-in-a-group).

## Choose rows or cards

With **Groups on Activity** enabled, use the **Rows** and **Cards** controls beside the grouping button on a tablet or computer. Both work with **Status** or **Groups**, and this device remembers your choice. Phone layouts always use rows.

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

## Work in the session canvas

Ask the agent for a diagram, a screenshot or a chart and inspect it in the conversation. You can also fork a reply to try a different approach. See [diagrams, images and session forks](/docs/session-canvas/).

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

- [OpenCode](/docs/opencode/) to work with that coding tool’s models and provider sign-ins
- [Pi](/docs/pi/) to work with that coding tool’s models and provider sign-ins
- [File actions](/docs/files/) to transfer, rename or delete files on a host
- [Import sessions](/docs/import-sessions/) to continue a closed CLI conversation in Outpost
- [Compact after scheduled runs](/docs/agents/#compact-after-a-scheduled-run) to summarize a Claude Code agent’s long conversation after scheduled work
- [Agent icons in notifications](/docs/notifications/#show-who-sent-an-iphone-notification) to identify an agent’s note on your phone
- [Groups on Activity](#group-related-work) to organize related sessions across machines, with rows or cards and optional [MCP tools](/docs/mcp/#keep-related-sessions-in-a-group)
- [Usage in Outpost MCP](/docs/mcp/#check-capacity-before-delegating) to let an agent read subscription limits before assigning work

A server operator can set an option for everyone. In that case its switch is absent from Labs.
