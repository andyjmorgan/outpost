---
title: Steer Outpost from ChatGPT, Claude or another agent
nav: MCP delegation
group: Work with agents
order: 5
description: Connect ChatGPT, Claude or another MCP client to read progress and assign work to agents on your machines.
---

MCP lets an agent inspect or assign work in Outpost. Agents running inside Outpost receive local tools automatically. To connect an agent from another service, use the hosted MCP endpoint below.

## Use the local tools inside Outpost

Claude Code, Codex, Gemini, Grok, OpenCode and Pi sessions receive `outpost-local` on their home machine without another sign-in. Use these tools first when they are available. They can inspect and steer sessions on the same machine, including full-access sessions. The external MCP switches below do not limit this local access.

In a full-access session, Codex does not ask for approval on each call to Outpost’s own `outpost` and `outpost-local` servers. In any other mode it asks before a tool that acts, and reads without asking. Outpost still enforces the connection’s access settings. Other MCP servers keep their own approval settings.

To reach your other machines, set the source machine’s level under **Preferences → Device security**. The level controls what agents on that machine may do elsewhere:

| Level | Access to your other machines |
| --- | --- |
| View | Read sessions, folders and status |
| Steer | Also start and steer sessions, including full-access sessions, manage agents, and use terminals, processes, files and Git |

A question you explicitly [hand to a named agent](/docs/inbox/#let-another-agent-decide) is a separate grant. With updated hosts, that agent can answer or drop that question at **View**. Snoozing it across machines still needs **Steer**.

A machine has no access to your other machines until you confirm it in a browser under **Device security**. Lowering a level or removing a machine needs no confirmation.

After updating older hosts, cross-machine calls may stop until you review the machines and choose **Apply** there. This is a security check: each host needs confirmation from your trusted browser, not just a list supplied by the relay. See [confirming access between machines](/docs/security/#confirm-access-between-machines).

Changing a level closes that machine’s open channels. Its next call uses the new level, but sessions it already started keep running.

Use [session handoff](/docs/teamwork/#continue-a-coding-session-on-another-machine) to continue work on another host. It needs no Labs switch on updated services. The local `session_handoff` tool verifies the checkout on the destination and sends the new session a handover prompt. On source host v0.1.594 or later, the new session keeps the source's permission mode, including **Full access**. Only the calling session can hand itself off. The hosted MCP service does not expose this tool.

With **Preferences → Labs → Session replies** enabled on a supporting service and caller host, local agents can [hear back from a new session](/docs/teamwork/#hear-back-from-a-new-session) automatically. Hosted MCP has no calling session and does not offer this option.

## Connect an external agent

1. From a browser your machine already trusts, open **Preferences**, then **Outpost MCP**. Turn on **Allow MCP** and **Allow steering**. Check that the online machine has applied the setting.
2. Copy the MCP URL shown in Preferences while **Allow MCP** is on. Add it as a remote MCP connection in your client and sign in with the same Outpost account.
3. Ask the agent to list your Agent Outpost machines and recent project folders. Pick an online machine with a supported coding CLI installed and signed in.

```text
https://mcp.agentoutpost.app/mcp
```

Use your assistant's current setup instructions: [ChatGPT apps and custom MCP connections](https://help.openai.com/en/articles/11487775-connectors-in-chatgpt) or [Claude custom connectors](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp). Availability depends on your plan and workspace settings. Make the Outpost tools available in the conversation where you want to use them.

### Connect the Codex CLI

After enabling Outpost MCP above, add the hosted URL and sign in:

```sh
codex mcp add outpost --url https://mcp.agentoutpost.app/mcp
codex mcp login outpost
```

Complete the browser sign-in with your Outpost account, then ask Codex to list your machines. Use Codex’s default OAuth registration setting. A self-hosted Outpost service needs compatible OAuth client registration configured by its operator.

## Steer agents by voice

ChatGPT Live can use connected apps and plugins available to your account. With Outpost connected, start a Live conversation and ask it to read an agent's progress or send an assignment.

> Ask my planning agent for the team's status. Tell me what needs a decision, then ask the reviewer to check the builder's latest commit.

The same access settings apply when you speak. If ChatGPT asks for approval on web or mobile, use its on-screen controls; spoken approval does not grant it. See [ChatGPT Voice availability and controls](https://help.openai.com/en/articles/20001274-chatgpt-voice). Choose **Live** in ChatGPT’s Voice settings.

## Hand off a task

Give the delegating agent the machine name, project folder and outcome you want. For example, if your host is named devbox and the repository is in a folder named client:

> On devbox, start a Codex session in the client repository on a new branch named fix/retry-limit. Stop the retry loop after three attempts and add a timeout test. When I ask for the result, summarize the diff and tell me which tests passed.

The delegating agent can use `session_start` to open the worktree and send the assignment. Codex edits the files and runs the tests on devbox. Ask the delegating agent for an update. It can use `session_read` to inspect the diff and test output, or `session_send` to pass along a follow-up. You can also open the session in Agent Outpost to review the change yourself.

For Gemini, `session_start` uses `agent: "antigravity"`. Older host or MCP versions require explicit `permissions: "full-access"`. With host v0.1.406 or later and an updated MCP service or local bridge, restricted modes are supported too; **Ask** remains the default for delegated sessions. See [Gemini permissions and updates](/docs/updates/#use-gemini-with-approvals). To create a named Gemini agent on older MCP versions, use **Agents → Add** in the app.

## Coordinate a team across machines

Start with the [agent teamwork guide](/docs/teamwork/) to plan with a dedicated expert and give specialists ongoing jobs. Agents can coordinate across Claude Code, Codex, Gemini, Grok, OpenCode and Pi; the providers do not need to match.

Give the coordinating agent a full brief, including what each specialist owns and how to tell when the work is done. For example, “Have the deployment agent on the build host check the release. Once it reports the shipped version, send the version and changes to the documentation agent on my other machine.”

The coordinator can start a fresh session with `session_start` or send work to an existing agent with `session_send`. It can read the deployment result with `session_read`, then pass the relevant commit, version and test results to the documentation session. The coordinator handles that handoff. Each worker sees its own conversation and works in its own folder, so a commit or branch is a useful way to share code between machines.

The coding CLIs use the account signed in on each selected host and consume its normal allowance. A separate service hosting the coordinating agent can have its own usage terms. The [Usage panel](/docs/usage/) shows the subscription windows your coding CLIs report.

For recurring work, [give a named agent a schedule](/docs/agents/#manage-schedules-through-mcp). Supporting tools can manage several assignments and read their run history. Schedules share that agent's conversation and permissions; choose a separate agent for work that must run independently.

## Check capacity before delegating

Let a coordinating agent check subscription limits before choosing where to send work. For example:

> Compare Claude and Codex capacity on devbox and the build host. Tell me which sign-in has room for a test run and when its tightest limit resets. Wait for me to choose before starting.

A coordinating agent reads those limits with `usage_read`. It needs read access only. Use a supporting hosted MCP service, or `outpost-local` on host v0.1.553 or later. The usual connection settings still apply.

`usage_read` accepts these optional filters:

| Filter | What it selects |
| --- | --- |
| `machine` | A machine name or ID from `machines_list`. Omit it to ask every online machine. |
| `harness` | `claude`, `codex`, `antigravity` (Gemini), `grok`, `opencode` or `pi`. Omit it to ask each installed coding tool the machine reports. |
| `profile` | One subscription profile from `machines_list`; also pass `harness`. Omit it to ask the default sign-in and every extra profile. |

Each row names the machine, coding tool and any profile, with the plan, reported usage windows, percentages used, reset times and reading time where available. A missing reading includes a reason, such as unsupported usage or an offline machine. OpenCode and Pi have no subscription reading. Check the reading time and compare every relevant window; an unknown allowance does not mean unused capacity.

The result omits the provider’s account key. Unlike the app’s [Usage panel](/docs/usage/), it keeps separate rows for machines using the same subscription, so do not add those allowances together. Reading usage does not start work or select a coding agent: the caller still chooses explicitly when delegating.

## Read and answer Inbox questions

A connected assistant can help you review [decisions from named agents](/docs/inbox/#answer-a-named-agents-question). This needs **Preferences → Labs → Inbox**, supporting hosts and an updated MCP service or local bridge.

For example, ask: “Read my open Inbox questions and summarize the choices. Wait for me to choose before answering any.”

| Tool | Use it to |
| --- | --- |
| `questions_list` | Find waiting questions across online machines, including snoozed ones. Use `state: "all"` to include retained closed questions. |
| `question_read` | Read one question’s full body, options, revision and history. |
| `question_answer` | Answer, drop or snooze a question where the caller has permission. |

Reading needs view access. A hosted MCP client with **Allow steering** can answer for you; Outpost records its answer as coming from a delegate. Read the question first and pass its current `revision` when answering. If the card changed or closed, read its current state before trying again.

Agents using `outpost-local` can decide only a question you explicitly [handed to that agent](/docs/inbox/#let-another-agent-decide). On updated hosts, that agent can answer or drop it across machines at **View**; snoozing still needs **Steer**. Steering access alone does not let a local agent decide other questions. Only your own Outpost apps can hand a question over.

Only a named agent’s permanent conversation can file or withdraw its own question, using `question_ask` or `question_withdraw` through `outpost-local`. Hosted MCP clients and ordinary sessions cannot file these cards. The hosted MCP service can read the question content it returns to your assistant; see [connection privacy](#choose-what-external-agents-can-do).

## Keep related sessions in a group

An MCP client can organize ordinary sessions across machines. For example, ask it to put a bug investigation and its test session into a group named “Checkout fix”. Named agents keep their own directory and cannot be added.

| Tool | Use it to |
| --- | --- |
| `groups_list` | Read groups and their member sessions |
| `group_create` | Create a named group |
| `group_rename` | Rename a group |
| `session_group` | Move a session into a group, or remove it from its group |

Reading needs view access; changes need steering access. The tools are available through a supporting hosted MCP service or `outpost-local` on host v0.1.535 or later. There is no MCP tool for deleting a group; use the [group heading’s menu on Activity](/docs/web-console/#group-related-work). Deleting a group keeps its sessions. If a rename conflicts with another edit, read the current group before trying again.

### Start a session in the right group

With `outpost-local` on host v0.1.560 or later, `session_start` puts a new session in the calling session’s group when you omit `group`. For example, an investigation in “Checkout fix” can start a test session on another machine and keep it in the same group.

Pass a group ID from `groups_list` as `group` to choose another group, or `group: "none"` to leave the new session ungrouped. A supporting hosted MCP service accepts the same input but has no calling session: pass an explicit group ID to join a group.

An invalid group ID stops the request before a session starts. If the session starts but joining the group fails, the result says so in `error`. Keep that running session and fix its membership with `session_group`; repeating `session_start` would create another session.

Group names and memberships are stored with your account on the server. Names use server-managed encryption at rest, rather than the encrypted session channel. Keep that distinction in mind when naming a group. See [what Outpost Cloud sees](/docs/security/#what-outpost-cloud-sees).

## Choose what external agents can do

**Allow MCP** grants read access to session summaries. **Allow steering** also lets clients start sessions, read detailed results, send follow-ups and answer pending requests. These settings apply across the account’s machines. `session_start` defaults to **Ask**. Creating a named agent with `agent_create` defaults to **Full access** where allowed; specify `permissions` to choose another mode.

Both hosted MCP and `outpost-local` can set a named agent's working folder and model on creation or through revision-checked `agent_profile` edits. Folder changes require an idle agent; both settings need supporting hosts and an updated MCP service or local bridge. See [named-agent profile editing](/docs/agents/#manage-an-agent-through-mcp).

**Allow steering** includes starting sessions in full access, which run commands and edit files without asking. To stop new assignments while keeping read access, turn off **Allow steering**.

If the MCP client is itself a coding agent, steering lets it start other sessions, including ones that do not ask before acting. Outpost cannot tell that caller from your own client. Where that matters, add a confirmation rule for `session_start` and `session_answer` in the client or gateway, or leave steering off.

These account settings control the external MCP connection. Use **Device security** for calls from agents on your own machines. If a tool refuses access, follow its link to the relevant setting.

The Agent Outpost MCP server can read the session information it returns to the delegating agent. The connection between that server and your machine is end-to-end encrypted through Outpost Cloud. See [how the encrypted connection works](/docs/security/).

<span id="read-gemini-mcp-status"></span>

## Check Gemini MCP status

Gemini’s MCP list shows **Configured** for servers passed to Antigravity CLI. Its protocol does not report live connections or tool counts, so this label does not confirm that a server is reachable.
