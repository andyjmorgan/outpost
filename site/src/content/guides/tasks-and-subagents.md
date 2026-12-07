---
title: Follow work inside a session
nav: Tasks and subagents
group: Work with agents
order: 4.15
description: Inspect background commands, message a subagent and stop or finish work without losing the conversation.
---

A session can keep a command running or ask another agent to help. In the web console and desktop app, the floating work control separates subagents from background tasks. Open the relevant side to inspect what is happening.

For example, your main agent might ask a reviewer to inspect a change while a test command runs in the background. The reviewer has a conversation; the command has output and an exit status. Each has its own controls.

## Inspect a background command

For Claude Code and Codex sessions, open the background task list and select a command under **Running** or **Recent**. Its details show the command, status, elapsed time and retained output. The working folder and exit code appear when the coding tool reports them.

A wide pane shows the list beside the details. On a phone, details fill the screen; **All tasks** returns to the list. Current iOS builds also offer task details from the session’s task controls.

Follow the output as it arrives, pause following to read an earlier line, or use **Copy** and **Download**. These actions use the output the host kept. Outpost labels truncated output; older hosts may offer only the latest line. Keep important full logs in your project if you will need them later.

**Recent** keeps up to 12 ended tasks across reloads. **Outcome unknown** means the task disappeared without a confirmed result. It does not mean success. Inspect its output or ask the agent to check before repeating work that might already have finished.

Task details need host v0.1.392 or later for retained output and a supporting client. Gemini does not yet have this background-task adapter.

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

## Finish a session

Choose **Mark complete** from the session menu when its work is finished. On host v0.1.386 or later, this archives the session and stops its coding process. Pending requests, queued instructions and active work are interrupted. Conversation history and project files remain.

Choose **Reopen** to use the session again. Reopening leaves it idle; your next message resumes the saved conversation in a fresh coding process. Check any external effects of interrupted work before asking it to repeat an action.
