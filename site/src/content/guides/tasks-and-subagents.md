---
title: Follow work inside a session
nav: Tasks and subagents
group: Work with agents
order: 4.15
description: Inspect background commands, message a subagent and stop or finish work without losing the conversation.
---

A session can keep a command running or ask another agent to help. In the web console and desktop app, the floating work control separates subagents from background tasks. Open the relevant side to inspect what is happening.

For example, your main agent might ask a reviewer to inspect a change while a test command runs in the background. The reviewer has a conversation; the command has output and an exit status. Each has its own controls.

## Follow Gemini’s checklist

On a supporting host, Gemini’s to-do updates appear as a checklist in the conversation. It keeps the latest list for each turn and marks finished steps complete. For example, a test fix can show investigation, implementation and verification as separate steps.

This is a progress report, not a request for approval or the **Plan** permission mode. Failed, interrupted or unrecognized updates remain tool steps. Older recorded turns keep their original tool rows; updating the host does not rewrite them.

## Inspect a background command

For Claude Code, Codex and supported [Grok sessions](/docs/grok/), open the background task list and select a command under **Running** or **Recent**. Its details show the command, status, elapsed time and retained output. The working folder and exit code appear when the coding tool reports them.

A wide pane shows the list beside the details. On a phone, details fill the screen; **All tasks** returns to the list. Current iOS builds also offer task details from the session’s task controls.

Follow the output as it arrives, pause following to read an earlier line, or use **Copy** and **Download**. These actions use the output the host kept. Outpost labels truncated output; older hosts may offer only the latest line. Keep important full logs in your project if you will need them later.

**Recent** keeps up to 12 ended tasks across reloads. **Outcome unknown** means the task disappeared without a confirmed result. It does not mean success. Inspect its output or ask the agent to check before repeating work that might already have finished.

Task details need host v0.1.392 or later for retained output and a supporting client. Gemini does not yet have this background-task adapter.

## Find background work on iPhone

Use **Background** to check background tests on one host and a review subagent on another. It needs no Labs switch on updated services. Your installed native app must include the panel; service availability alone does not add it to an older app.

While work is running, **Activity** shows a strip such as “3 in the background · 2 machines.” Tap it to open **Background**. Work is grouped by machine, with the longest-running item first in each group. Each row shows its session, status and any reported progress or duration.

Tap a command to read its retained output and use **Copy** or **Share**. Tap a subagent to open its conversation. **Session** opens the parent session or the named agent’s chat. Swipe a running row for **Stop** where supported. [Stopping a task](#stop-one-task) needs steering access.

Open **Recent** for up to 12 ended commands across those sessions, newest first. The strip disappears when no work is running. An open panel shows **Nothing in the background** and keeps any Recent entries.

Only background work reported by Outpost sessions appears. Completed sessions and disconnected machines are left out. Use the strip in compact layouts or the session’s task controls in wide iPad windows.

## Stop one task

Use **Stop** on a running task’s row or in its details. It targets that command, leaving other tasks alone. Stop is available when the coding tool can stop the task separately and you have steering access.

**Stopping…** means the request is in progress. Wait for the task’s status to confirm **Stopped**. If it continues running, Stop can become available again. A finished task has no Stop button.

## Open a subagent’s conversation

Select a subagent’s card to read its own conversation. On desktop, it opens beside the parent; on a phone, it opens full-screen. Back returns to the parent or agent list. Stop in that view targets the selected child.

The web and desktop composer tells you how a message will reach the child:

| Route | What happens |
| --- | --- |
| Direct input | A Codex child that supports it receives a new turn or a steering message. Images are supported. |
| Queued for agent | Text waits in a working native Codex child’s mailbox. Queued does not mean read. |
| Send via parent | The parent is asked to pass text to a Claude subagent or an idle native Codex child. Images are not supported on this route. |

A parent reply does not prove that the child received the message. Read the reply and the child’s progress. If delivery could not be confirmed, check before sending again; Outpost preserves the draft instead of silently resending it.

If the parent has an unanswered question, **Send via parent** is blocked and your draft stays in the composer. Answer or dismiss the question, then send it again. A completed session must be reopened first. These routes need host v0.1.393 or later and a supporting client; older hosts offer direct sends only.

These are children inside a coding session. A [named agent](/docs/agents/) has its own permanent conversation and standing job. Use named agents for an ongoing [team across machines](/docs/teamwork/).

Grok children support inspection, stopping and tool approvals, but cannot receive messages. Their questions and MCP forms are cancelled automatically; their plans are abandoned. See [Grok’s background-work limits](/docs/grok/#follow-background-work).

## Finish a session

Choose **Mark complete** from the session menu when its work is finished. On host v0.1.386 or later, this archives the session and stops its coding process. Pending requests, queued instructions and active work are interrupted. Conversation history and project files remain.

On hosts that support [Inbox](/docs/inbox/), completing the session removes all its saved Inbox notes. Save any reports you need before marking it complete.

To continue an ordinary Claude Code session in a terminal, [copy its resume command before completing it](/docs/web-console/#resume-claude-code-on-the-host).

Choose **Reopen** to use the session again. Reopening leaves it idle; your next message resumes the saved conversation in a fresh coding process. Check any external effects of interrupted work before asking it to repeat an action.

## Delete completed sessions automatically

In the web console or desktop app, open **Preferences → Completed sessions → Delete**. Choose **Never**, the default, or keep completed sessions for seven, 14, 30 or 90 days. The age starts when you mark a session complete.

The setting applies to supporting hosts when a trusted app or browser connects with admin access. Offline machines receive it on a later connection. Hosts before v0.1.460 do not support cleanup; update them before relying on the setting.

Each host checks about once a day while running, deleting at most 100 eligible sessions per check. It waits at least 24 hours after the setting changes. Reopened sessions, named agents and sessions still being set up are excluded.

Deletion removes the conversation from Outpost. It leaves the coding CLI’s own transcript, Git branches and commits. Choose Never to retain completed conversations, or reopen a session before it becomes due if you still need it.

## What happens to a deleted session’s worktree

On supporting hosts, deleting a session also tries to remove the worktree Outpost created for it. This applies to manual deletion and automatic cleanup. A folder you selected yourself is left alone.

Removal is never forced. A worktree with uncommitted changes, a lock or another session using it stays on disk. A session deleted while busy also leaves its worktree. The conversation is still deleted if the folder cannot be removed, so check the machine for leftover folders when reclaiming space.

Git branches and commits remain even when a clean worktree is removed. Keep important results in your repository before deleting a conversation.
