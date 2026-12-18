---
title: Plan with an expert and put your agents to work
nav: Agent teamwork
group: Work with agents
order: 4.5
description: Give agents dedicated jobs, coordinate Claude Code, Codex and Gemini across machines, and bring their results back to one conversation.
---

Start with an expert you can plan with. Give it a goal, agree on the approach and ask it to divide the work. It can send assignments to other agents, read their results and follow up before returning to you.

Your team can mix Claude Code, Codex, Gemini, Grok, OpenCode and Pi. An agent's provider does not have to match the provider of the agent it talks to. Each runs on the host you choose, with that machine's projects, coding tools and signed-in accounts.

## Run a design table

Give your expert a problem that benefits from several perspectives. It can start a chairing agent, which asks other agents for independent proposals before comparing their answers.

> Form a design table with Claude Code, Codex and Gemini. Check which machines have each tool installed. Have each agent write a first proposal without seeing the others. Then challenge the differences and return a recommendation, unresolved disagreements and decisions for me. Produce a draft design only.

The chair can use fresh sessions or [dedicated agents](/docs/agents/) with standing jobs. For independent first proposals, give each the same problem and relevant evidence, and hold back the other agents' answers. Once those proposals are ready, the chair reads them and sends targeted questions and findings back to each participant.

This creates a team across providers and machines: an agent swarm formed through assignments and messages. Each session has its own conversation. Sharing context is an explicit handoff; the agents do not gain shared memory or automatically reach agreement.

### A design discussion that changed the answer

In a real Outpost session, a coordinating agent organized a design table for presence and notification routing. A Claude chair and Codex worked on one host. Gemini ran on another host where its CLI was installed. All three developed separate initial proposals.

The discussion changed two of those proposals.

Codex proposed a new account message channel. The chair asked whether a simpler protocol could do the job. Codex revised its proposal to HTTP presence check-ins and an acknowledgement.

Gemini proposed suppressing phone alerts while a user was active. The chair challenged that with broken connections and muted desktop notifications. Gemini revised its proposal: hold the alert briefly, then send it to the phone unless the app confirmed it was seen.

The chair returned a draft design with trade-offs, remaining disagreements and decisions for the owner. The [design-table record in PR #219](https://github.com/andyjmorgan/outpost/pull/219) documents that discussion. The animation shows the proposals at that point. For the behavior implemented since, see [current notification routing](/docs/notifications/).

When the lead could no longer authenticate on its host, the coordinator saved the draft to a branch. It started a replacement lead on another machine and passed it the draft and outstanding work. That recovery used an explicit handoff, rather than moving a running session or assuming shared context.

### Give the team a clear stopping point

Ask for the recommendation and the evidence behind it. Keep unresolved disagreements visible. Several providers can still share a mistaken assumption, so agreement alone does not establish that a design works.

Check the proposal against the project and its requirements. Decide whether to proceed, then assign implementation and review as separate tasks with their own completion conditions.

## Set up the machines and agents

The [Outpost host](/docs/) is the background service that runs agents on a computer. Install it wherever work will happen. The [desktop app](/docs/desktop/), browser and iOS app are ways to control those hosts. Installing the desktop app alone does not set up a host.

Create [named agents](/docs/agents/#create-a-named-agent) for jobs you want to keep. Each gets a standing prompt, a home machine and a permanent conversation. A team for a new feature might include:

| Agent | Job | Example provider and machine |
| --- | --- | --- |
| Planner | Agree on the design, assign work and check results | Claude Code on your main host |
| Builder | Implement the change and run tests | Codex on a Linux workstation |
| Reviewer | Challenge the approach, then review the final diff | Claude Code on a Mac |
| Writer | Draft the guide and check it against the finished behavior | Gemini on Windows |

These are choices, not fixed roles. Use the provider and machine that suit each task. Check [Gemini’s CLI requirements](/docs/#prepare-your-machine) and the [permission modes your host supports](/docs/updates/#use-gemini-with-approvals).

In each standing prompt, describe the job, project folder, permitted actions and completion condition. For a reviewer, that might mean reporting findings without editing files. For a writer, it might mean a documentation PR with checked links.

Agents receive Outpost's local tools automatically. To let the planner reach other machines, set its home machine's level to **Steer** under **Preferences → Device security** and confirm the machine there. Apply the same setting to other agents' home machines if they need to send cross-machine follow-ups. See [local tool access](/docs/mcp/#use-the-local-tools-inside-outpost) for the scope of each level.

## Continue a coding session on another machine

Turn on **Preferences → Labs → Agent migration**. In an ordinary Git session, type `/handoff` followed by the destination machine and your instructions. For example,

> /handoff devbox Commit the client changes on a new branch, push it to origin and continue the failing tests on devbox.

Use an updated source host with local tools and [Steer access](/docs/mcp/#use-the-local-tools-inside-outpost). Both machines must be online. Sign in to the same coding CLI and subscription profile on the destination. For a GitHub branch, connect GitHub in Outpost. If the destination already has the commit, you can give the agent the full path of that clone instead.

The built-in skill asks the agent to review and commit the task changes, run checks and publish the branch when authorized. Unrelated or sensitive changes that prevent a clean checkout should be resolved first. Outpost prepares a separate worktree on a new destination branch. It checks both checkouts against the same commit before sending a new session the goal, constraints, progress, test results and next steps.

With host v0.1.594 or later on the source machine, the destination keeps the coding tool, permission mode, plan setting, model and subscription profile. A **Full access** session continues in **Full access**, so check the source permissions before handing it off. If the destination cannot use that permission mode, the handoff stops. Older source hosts start the destination in **Ask**.

The destination appears in **Activity** automatically. The source agent gets a chat link and finishes its turn. The original conversation stays on the source machine under completed sessions. You can reopen it. The new session starts with the handover prompt and the checked-out code. Local files outside Git, running processes, credentials and native CLI history stay behind.

A pending wake, reminder, background task or new message keeps the source open. If a transfer times out, check the destination in Activity before retrying. A prepared session can exist even if its first message never arrived. For a permanent named agent, use [Move to machine](/docs/agents/#back-up-or-move-an-agent).

## Plan before sending assignments

For short tasks inside one conversation, you can also [inspect and message a subagent](/docs/tasks-and-subagents/#open-a-subagents-conversation). Named agents are useful when the role should persist beyond that session.

Open your planner's conversation and describe the outcome, constraints and decisions you want to keep. Ask it to read the relevant project before proposing the split.

> Help me plan search for this project. Ask the reviewer to check the proposed design. Once we agree on it, send implementation to the builder and a guide draft to the writer. Use separate branches. Bring me the tests, review findings and remaining decisions before publication.

Independent tasks can run at the same time. Work that depends on a result should wait for that result. A writer can draft from an agreed design, but must check the final behavior before publishing it.

The agents run on your machines while you leave the app closed. Keep those hosts online. The [Usage panel](/docs/usage/) helps you choose a provider with allowance available.

## Make each handoff concrete

An assignment should include the project, branch or commit, expected result and what the agent may change. The planner can use `session_send` for an existing agent or `session_start` for a fresh session. It reads progress and results with `session_read`.

Messages from another Outpost session show the sender’s name and machine. Messages from an external MCP client are marked **MCP**. This helps you distinguish an agent’s handoff from your own instruction.

For a local `session_send` handoff, the planner can set `reply: true` to request one outcome back. Without it, the recipient is told not to reply. Give the worker a clear completion condition, and use `session_read` to check progress when needed.

Each worker has its own conversation and files. Agents do not automatically share full context or a working tree. Send the relevant brief and findings; use a pushed branch or commit when another machine needs the code. Give concurrent editors separate worktrees to avoid overwriting one another.

For example, the builder returns a commit and test results. The planner passes that exact commit to the reviewer, then sends any corrections to the builder. The writer checks the finished change. Your planner returns the combined result, with unresolved work explicit.

## Hear back from a new session

Turn on **Preferences → Labs → Session replies** to let a local agent hear when a session it starts finishes, fails or stops making progress. The service and caller’s host must support this feature. It is off by default and applies only to `outpost-local`, including assignments sent to another machine.

For example, ask your planner:

> Start a fresh Codex review session on devbox for the builder’s exact commit. Ask for findings without edits, and request an automatic outcome with `session_start` and `reply: true`. Read its findings before deciding what to do next.

The caller receives an agent message with an outcome:

| Outcome | What it means |
| --- | --- |
| `done` | The first assignment ended and the session is idle. The message includes up to 2,000 characters of final assistant text and any captured PR links. |
| `failed` | The session failed, its preparation failed or was cancelled, or the session no longer exists. |
| `stalled` | A working session made no visible progress for 30 minutes, including time waiting for your answer. Read the session to see what it needs. |

A stalled report does not stop the work. A later done or failed report can still arrive. The outcome describes session state; read the result and check the evidence before treating the assignment as successful.

Keep the caller’s host running. It remembers the watch only until it restarts, for at most 24 hours. Each outcome is attempted once; failed delivery is not retried. A completed or deleted caller receives no reply. If no reply arrives, use `session_read` before repeating work that might already have finished.

This differs from `session_send` with `reply: true`, which asks an existing agent to send an answer itself. The automatic watch covers only a newly started session’s first assignment. Hosted MCP clients such as ChatGPT and Claude have no calling session for this reply; they can read progress with `session_read`.

## Steer the team from another assistant

Connect Outpost to [ChatGPT or Claude through MCP](/docs/mcp/#connect-an-external-agent). Ask that assistant to send a message to your planner or read its latest result. You can change direction from that conversation while the coding agents continue on their hosts.

You can also use [ChatGPT Live](/docs/mcp/#steer-agents-by-voice) with the connected Outpost tools. Try “Ask my planner what is blocked” or “Tell the writer to wait until the review is finished.”

## Keep recurring work moving

Give specialists [scheduled assignments](/docs/agents/#schedule-an-assignment) for jobs such as daily reviews, release checks or documentation upkeep. Scheduled work uses the agent's saved permissions. An **Ask** agent can stop for approval, so keep unfinished requests visible.

With the native iOS app and notifications enabled, ask an agent to [send you a push notification](/docs/ios/#use-native-app-notifications) when it needs attention. Open the alert to reach its conversation. Keep notification text free of private details.

Hosts [update automatically from signed releases](/docs/updates/). The desktop app checks for updates and asks before installing one. Access settings and required approvals still apply after updates.

## Keep control of access

Connections from the Outpost app or browser to a host are end-to-end encrypted. Cross-machine local tools also use encrypted channels. The cloud relay cannot read their session content.

When you connect ChatGPT or Claude, the hosted MCP service decrypts the information it returns to that assistant. Coding providers receive the requests made by their CLIs. Push notification messages travel separately. See [encryption and its boundaries](/docs/security/) before choosing what to share.
