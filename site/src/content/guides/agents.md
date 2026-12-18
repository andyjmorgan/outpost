---
title: Give an agent a job and a schedule
nav: Named agents and schedules
group: Work with agents
order: 4
description: Give a coding agent a standing prompt and schedule recurring assignments on its home machine.
---

A named agent is a specialist you can keep working with. Give it a job such as planning, reviewing code or maintaining documentation. It keeps a permanent conversation and can work with agents on other providers and machines. See [how to plan and run an agent team](/docs/teamwork/).

## Create a named agent

In an updated web console or desktop app:

1. Open **Agents** and choose **Add**.
2. Give the agent a name and a job. Select its home machine, coding CLI, model and permissions.
3. Write its **Standing instructions**. Describe its responsibilities, the project it should use and what a good result looks like. Use **Preview** to check the formatting.
4. Choose **Create**. Open its conversation from **Agents** to try an assignment.

Expand **Appearance** to [choose an icon](#choose-an-icon-for-apps-and-notifications). Add [schedules](#schedule-an-assignment) after creating the agent. Each schedule can have its own assignment; the standing instructions apply to every run.

A new agent defaults to **Full access**, or the most permissive mode its machine offers. Full access runs tools without approval; questions can still need your answer. Choose another permission mode if needed. Your **Default permissions** apply to ordinary sessions, not named agents. Existing agents keep their saved permissions.

A named agent has a permanent conversation on its home machine. For example, a release reviewer could use this standing prompt.

> Review changes since the last release in ~/work/client. Summarize user-facing changes and flag missing tests. Leave the working tree clean.

To use Gemini, install and sign in to a [compatible Antigravity CLI](/docs/#prepare-your-machine) on the home machine. The permission choices depend on your host and app versions. Host v0.1.406 or later adds restricted modes and planning; older hosts offer only **Full access**, which you must choose explicitly. See [Gemini permissions and updates](/docs/updates/#use-gemini-with-approvals).

Use **Agents → Add** to create a Gemini agent. Creating one through MCP also needs a service or local bridge that supports `harness: "antigravity"`; older versions accept only Claude Code and Codex.

For a Grok agent, first [connect Grok CLI on its home machine](/docs/grok/). Use the web console, desktop app or a native iOS build that offers Grok. It needs a supporting host and an enabled server.

## Change how an agent runs

In the web console or desktop app, open the agent’s conversation and choose **Session settings** beside the message box. On a supporting native iOS build, tap **+** beside the message box. Choose its **Model**, **Reasoning** level when offered, and **Permissions**.

These settings are saved for the agent, including future scheduled runs. For example, switching a scheduled reviewer to **Ask** can leave its next unattended run waiting for approval. The choices depend on the coding CLI and host; changing them needs steering access. Use **Edit agent** to change its standing prompt or schedule.

## Choose the working folder

Use an updated host and a supporting web, desktop or native iOS build. Turn on **Preferences → Labs → Agent migration**. In **Add an agent** or **Edit agent**, use the folder icon beside **Working folder** to browse the selected machine. Choose an existing folder or type its full path, such as `/home/alex/projects/client`. Leave the field blank to start in the machine user's home directory. This sets where the coding CLI starts. The CLI keeps its usual sign-in and settings.

To make a project folder first, use [**New folder** in the picker](/docs/files/#create-a-folder).

Wait until the agent is idle before changing folders. The Outpost chat remains readable and the next assignment starts a fresh CLI conversation. Check the standing prompt and scheduled tasks for paths that refer to the old folder.

## Back up or move an agent

Turn on **Preferences → Labs → Agent migration** and open **Agents** in the web console or desktop app. You need admin access and updated hosts. Let the agent finish its work first. When moving or restoring, the folder icon browses the destination machine. Changing the destination clears the folder selection.

- For a backup, open the agent's menu, choose **Back up to ZIP** and select **Save ZIP**. Keep the ZIP private. It is unencrypted and can contain private messages, tool output and approval details.
- To move, prepare the project folder and sign in to the same coding CLI on the destination. Keep both machines online. Choose **Move to machine**, select the destination and working folder, then choose **Move**. Outpost checks the saved copy before removing the original. It restores the schedule, future wakes and reminder under your account. Paused schedules stay paused.
- To restore a backup, choose **Restore** on the Agents page, pick a trusted ZIP and select the machine and folder. An existing agent with the same ID is never overwritten. Review the prompt and permissions, then use **Restore timers** in the agent menu to activate or discard saved timers.

The ZIP and move carry the agent's permanent ID, profile, prompt, Outpost chat and favorite status. The coding CLI starts fresh. Project files, attachments and CLI sign-ins stay behind. The ZIP limit is 64 MiB and the expanded limit is 128 MiB.

On hosts with [Inbox questions](/docs/inbox/#answer-a-named-agents-question), backups and moves also carry the agent’s questions and their history. They leave behind question snoozes, times to ask again and handovers to deciding agents. A restored snoozed question returns open; review it and set any new reminder or handover yourself.

If the connection drops or the source changes during a move, check both machines. The destination may show **Timers on hold**. Make sure only one copy will run scheduled work before restoring timers. To continue a regular coding session elsewhere, use [session handoff](/docs/teamwork/#continue-a-coding-session-on-another-machine).

## Choose an icon for apps and notifications

Open **Edit agent**, expand **Appearance**, and set **Icon URL** to a direct image URL. For an icon that works in the apps and iPhone notifications, use an HTTPS PNG, 256 × 256 pixels and under 512 KiB. The native iOS app only loads icons smaller than 512 KiB.

PNG and JPEG images can appear in notifications. SVG icons display in the web, desktop and iOS apps, but an SVG notification icon falls back to a plain alert. Export an SVG as a PNG and use that PNG’s URL if you want the same icon everywhere.

You can set **Icon color** for generated initials or an SVG icon URL. Choose **Reset** to restore the default icon color. PNG and JPEG images keep their own colors.

Phone alerts show the sender. This needs host v0.1.515 or later, a supporting iOS build and server support. Check the [notification icon limits and privacy details](/docs/notifications/#show-who-sent-an-iphone-notification).

## Keep decisions in Inbox

With **Inbox** enabled and supporting hosts and apps, ask your agent to [file a question in Inbox](/docs/inbox/#ask-an-agent-to-file-a-decision) when it needs a decision. It can finish its turn or continue independent work while the question waits. Your answer returns with the original context in a later turn.

For a scheduled reviewer, name the choices and what it should keep doing until you decide. An Inbox question does not grant a pending tool approval; those still appear in **Needs you**.

## Schedule an assignment

Choose **Edit agent** from its conversation menu, or edit it from **Agents**, then open **Triggers** (**Schedule** on older clients). Set **Repeat** to **Every day** or **Every X hours**. For a daily review, choose the time and time zone. For an hourly interval, check the upcoming run times. Use a [wake](#ask-a-session-to-check-again-later) for a one-off assignment.

Enter an assignment for the scheduled run, or leave it empty to use the standing prompt. Save the schedule and keep the home machine running. Read the result in the agent’s conversation.

Scheduled runs and one-off wakes use the agent’s saved permissions. An **Ask** agent can wait for approval and leave unattended work unfinished. Give each assignment a clear completion condition and check any unresolved requests in its conversation.

## Give one agent several schedules

Give a release reviewer a daily check and a weekly summary, each with its own assignment and timing. Both use the same agent and permanent conversation.

**Named schedules** starts off. It needs a supporting host, service and app; a newer desktop app alone does not update the host. Native iOS needs a supporting installed build. Check the [host upgrade requirements](/docs/updates/#prepare-a-host-for-named-schedules) before changing an existing schedule.

In the updated web console or desktop app:

1. Enable **Preferences → Labs → Named schedules**.
2. Open **Edit agent → Triggers**, choose **Add** and give the schedule a distinct name.
3. Choose **Every day**, **Every week** or **Every X hours**. Check the time zone; weekly schedules also need a weekday.
4. Enter the assignment, choose **When due** and select **Save**. Leave the assignment empty to use the standing prompt.

Each schedule saves separately from the **Profile** tab. **Cancel** discards that schedule's unsaved edits.

Choose what happens when the agent is busy:

- **Wait** keeps one run per schedule queued behind active work, background tasks, unanswered requests and other queued turns. Later occurrences record **Skipped · Already queued**.
- **Skip if busy** records a skipped run and waits for the next occurrence.

Schedules share the agent's saved permissions and run one turn at a time. A schedule cannot check or recover the same agent while it is stuck. Use a separate agent for a watcher that must inspect busy work.

Turning off the Labs option leaves existing schedules running and available to inspect, pause or remove. Enable it again to add, edit or resume a schedule. One-off wakes stay on the global **Triggers** page and are independent of recurring schedules.

## Review scheduled runs

Open **Run history** under a named schedule, or **Recent runs** for all the agent's schedules. History records due times, queueing, skips and turn outcomes on the home machine. Reading it needs steering access. Expand **Details** to read the assignment and timing, or follow **Conversation** when a run has a turn.

Use **Cancel queued run** to remove an occurrence that has not started. It leaves the recurring schedule in place and does not interrupt active work. **Completed** means the turn finished. Check that an email was sent or a publication went live before treating the work as complete.

After downtime, one late catch-up represents the latest missed occurrence. If a restart interrupts a named run that may have started, history records **Outcome unknown**. Queued named work waits for you to inspect the results and send a message or answer in the conversation. Check any external effects before asking it to repeat an action.

An existing schedule keeps its timing until its first named-schedule change. That change starts named-schedule history and permanently requires an updated client for schedule edits. Earlier work remains in the conversation.

## Compact after a scheduled run

After scheduled work, Outpost can summarize a Claude Code agent’s conversation for its next run. For example, a daily reviewer can retain its findings and open commitments without rereading every old tool result.

Enable **Compact after run** in that agent’s schedule. It starts off. The control needs host v0.1.517 or later, steering access and a supporting web, desktop or native iOS build.

After a successful scheduled run, the host waits one minute. It compacts only if the conversation remains idle and unchanged, has no pending question or background work, and uses at least 100,000 context tokens by default. A message or wake does not trigger this. Other coding tools, including Pi, do not use this automatic compaction.

Compaction asks Claude to retain the latest assignment and report, open commitments and current instructions. Keep durable records, such as a release checklist or completed-review cutoff, in files too. A summary is not a permanent archive.

## See what will run

Open **Triggers** in the web console, desktop app or a supporting native iOS build. **Schedules** lists named agents’ recurring assignments and next run times. **Pending wakes** lists their one-off follow-ups and messages. Open a schedule to edit it, or use a wake’s menu to **Cancel wake**. Supporting clients also show the latest run result and open per-schedule history.

| Choose | What happens |
| --- | --- |
| Schedule | A named agent receives a recurring assignment |
| Wake | A session receives a one-off follow-up message |
| [Reminder](/docs/web-console/#set-a-reminder-for-yourself) | You receive a notification; the agent does not start work |

Schedule details need a connected host and steering access. For machines it cannot read, Triggers shows only the timer count and next due time. Names, assignments and wake messages remain on the host and reach your app through its encrypted connection.

## Ask a session to check again later

An ordinary coding session can arrange a one-off follow-up through its local Outpost tools. For example:

> Check the build again in 20 minutes. Read its result and report here. Do not retry a deployment that already succeeded.

This needs host v0.1.391 or later. The session can add, list or cancel its own wakes; it cannot set a recurring schedule. Use a named agent for recurring work.

Keep the host running and the project folder available. A wake waits behind a question that still needs your answer; it does not answer for you. Marking the ordinary session complete or deleting it cancels its pending wakes. External MCP clients still need a named agent as the wake target.

Updated web, desktop and native iOS clients label wake messages **Outpost / Wake**. The message explains what the agent was asked to check. Copying or sharing it uses the reminder text.

## Pause the schedule

In **Triggers**, switch the schedule off to pause it while keeping its assignment and timing. Switch it on again to resume at the next future occurrence. An hourly schedule keeps its original interval; resuming does not replay missed runs.

Pausing requires host v0.1.428 or later. An older host shows a disabled switch with an update note. Host updates follow the operator’s release target, so a newer desktop app alone does not enable this control.

For a named schedule, pausing also cancels its queued occurrences. To remove it, expand the schedule and choose **Remove schedule**, then confirm **Remove**. Removal cancels future and queued occurrences but keeps run history. Neither action interrupts work already running.

In the older single-schedule editor, choose **Turn off** from its menu or set **Repeat** to **Off**. Pausing or removing a recurring schedule leaves separate one-off wakes in place; cancel those from **Pending wakes** if needed. You can still message the agent.

## Keep favorite agents close

Choose **Favorite** from an agent’s conversation menu. On the web, you can also open its three-dot menu in **Agents**. On iOS, press and hold the agent and choose **Favourite**. A filled star appears beside its name.

In the updated web console and desktop app, all favorites appear under **Agents**, above Activity, in rows of three. Other working, waiting or failed agents stay visible below them. Use the chevron to show or hide idle agents. Opening an idle agent reveals it there; it does not make the agent active.

Supporting native iOS builds show every favorite in rows of three too. Older builds keep up to three sidebar shortcuts; additional favorites remain in **Agents**. See [native navigation](/docs/ios/#find-work-and-send-a-prompt).

Favorites are stored on each agent’s home machine and sync to connected web, desktop and iOS clients through the encrypted channel. Changing a favorite requires admin access and a host that supports favorites. The full **Agents** directory continues to list every agent.

## Manage an agent through MCP

`agent_create`, from an external MCP client or `outpost-local`, starts the agent in **Full access** unless you ask for another mode with `permissions`. An external client needs **Allow steering**. If the machine doesn't allow full access, the agent gets the most permissive mode it does allow. Check the returned `permissions` and any `note`. Existing agents keep their permissions.

Both `agent_create` and `agent_profile` accept `folder` and `model` through hosted MCP and `outpost-local`. `folder` sets the coding CLI's actual working folder on the agent's home machine. Use an existing absolute path; **Preferences → Labs → Agent migration** must be on. `model` selects a model for the agent's existing harness. Both need a host and MCP service or local bridge that support these settings. An older host reports that it needs updating; an older MCP tool may not offer the fields at all.

For an existing agent, use `agent_profile` with `action: "get"` to read its stored profile and revision. Then use `action: "set"` with that revision and any of `prompt`, `folder` or `model`. Omitted fields stay unchanged. An empty `folder` resets to the machine user's home; an empty `model` resets to the harness default. A supplied prompt replaces the whole standing prompt. On creation, omitted or empty folder/model use those defaults. A creation retry returns the existing agent; use `agent_profile` to change it.

A folder change requires an idle agent with no pending requests, queued messages or background work. It keeps the Outpost conversation, schedule and wakes, but starts a fresh CLI conversation in the selected folder. Model changes take effect on the next safe harness resume. A stale revision is refused: read again and reapply the edit. Renaming also requires the revision and preserves the conversation and timers. Job, icon, harness, permission mode and plan keep their existing restrictions. Edit the stored profile instead of its generated `AGENT.md` copy. The folder is omitted from profile reads when Agent migration is off or the host is too old to expose it.

`agent_delete` first returns a preview without deleting anything. Deletion requires the exact agent name and that preview’s revision. It permanently removes the profile, conversation, schedule and wakes.

## Manage schedules through MCP

With supporting host and service versions, `agent_schedules` lists, creates, updates, pauses, resumes or removes individual schedules. New configuration needs **Named schedules** in Labs. Both local and hosted MCP require steering access, including for reading schedules and run history.

Call `agent_schedules` with `action: "list"` first. Every edit to an existing schedule needs its `schedule_id` and current `revision`. Creation and edits also need a unique `request_id`; retry the same request unchanged after a lost response. For `action: "update"`, put only the fields to change in `patch`. If the revision conflicts, read again before applying the change.

Use `agent_schedule_runs` to list or inspect history. Its `cancel-queued` action needs the `run_id` and run `revision`; it cannot stop an active turn. There is no replay or run-now action. Use `agent_wake` with `action: "list"` for separate one-off wakes. The older `agent_schedule` cannot overwrite an agent's migrated schedule list.
