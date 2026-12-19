---
title: Work with Grok
nav: Grok
group: Work with agents
order: 4.05
description: Connect Grok CLI, choose permissions and follow its work from Outpost.
---

Use Grok alongside your other coding agents. It runs on your host, using that machine’s Grok sign-in and project files.

For example, ask Grok to review a proposed database change, then have a Codex agent test the migration in a separate worktree. Give each a clear assignment and decide what to ship after comparing their findings. See [working with an agent team](/docs/teamwork/).

## Connect Grok on your machine

1. Install Grok CLI 2.0.15 or later on the computer where it will work.
2. As the user who runs the Outpost host, run `grok login --device-code`. Follow the sign-in link and confirm the code.
3. Check that the CLI can answer a short prompt. Open **Machines** in Outpost and check that Grok appears in the host’s software list.
4. Open **Activity → New**, choose that machine and select **Grok** from the agent menu. Choose a project folder, model and permissions before sending your assignment.

Use host v0.1.438 or later for the background-task and fork support described here. Keep the desktop app updated too. If Grok is missing, check its installed version, the host’s sign-in and the [host update status](/docs/updates/).

Grok needs no server setting. Use the web console, desktop app or a native iOS build that offers Grok. On an older iOS build, use the web console instead.

Starting Grok through a local agent has a separate requirement: the host’s `outpost-local` service still checks `OUTPOST_FEATURE_GROK` in that host’s environment. If the local tools do not offer Grok, start it in the app or use a supporting [hosted MCP connection](/docs/mcp/#connect-an-external-agent).

## Choose a model and permissions

The model list comes from the machine’s CLI. Outpost offers Auto and the Grok and Composer models it reports. Other providers’ models that require separate access are left out. A reasoning-effort choice appears when the selected model supports it.

Grok supports **Ask**, **Accept edits**, **Auto**, **Full access** and **Plan**. Full access allows tools without approval. Use the session’s permission controls to choose how it may work.

Switching into or out of Accept edits or Auto needs a coding-process restart. Outpost waits until the turn and background work finish before replacing that process. The conversation remains.

In Plan, read the proposal and choose **Approve**, **Keep planning** with feedback, or **Abandon the plan**. Questions and supported MCP forms appear in the conversation. MCP requests to open a URL are not yet supported for Grok; Outpost cancels them and shows a notice.

## Follow a goal

When Grok works toward a goal, one step shows its objective and current state. Expand it to see the counts the CLI reports. **Goal complete**, **Goal paused** and **Goal cleared** mark changes in the conversation. These are Grok’s reports; check the result and supporting tests before treating the work as verified.

## Follow background work

Grok’s background commands appear in [tasks](/docs/tasks-and-subagents/) with output and a result when reported. You can stop a command separately. When background work finishes, Grok can start a follow-up turn; Outpost shows its reply in the conversation.

Subagent cards show each child’s text, reasoning and tool calls. You can inspect and stop a child, and answer its tool-approval requests. You cannot send it a message. Its questions and MCP forms are cancelled automatically, and its plans are abandoned; they do not wait for your answer. Subagent token usage is unavailable.

## Keep working with the same agent

Create a [named agent](/docs/agents/) with Grok to give it a standing job and schedule. Through MCP, choose `grok` only when `machines_list` offers it on the target machine.

To try another approach, [fork the latest completed reply](/docs/session-canvas/#fork-from-a-reply) while the session is idle. Grok copies the whole conversation; it cannot fork an earlier reply. Both sessions share the working folder, so use separate worktrees when their edits need isolation.

The [Usage view](/docs/usage/) shows Grok’s weekly plan allowance when its sign-in reports one. An API-key account without a plan window has no subscription reading.
