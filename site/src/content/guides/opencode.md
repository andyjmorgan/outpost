---
title: Use OpenCode
nav: OpenCode
group: Work with agents
order: 4.06
description: Run OpenCode sessions and named agents from the browser, desktop app or iOS.
---

Turn on **OpenCode** under **Preferences → Labs**. It starts off. Your choice follows your account
across devices and applies to hosted MCP and local MCP on updated hosts. Turning it off keeps
existing chats accessible. If the switch is missing, your administrator may have set
`OUTPOST_FEATURE_OPENCODE` on the server to choose for everyone.

Install OpenCode 1.19.6 or later (1.x or 2.x) as the user who runs your Outpost host. With npm,
the official package is `opencode-ai`. Check the installation with `opencode --version` and
list your available models with `opencode models`. Use `opencode auth login` on the machine
for a provider that needs a sign-in. [OpenCode installation instructions](https://opencode.ai/docs/)

OpenCode 2.x needs Outpost host v0.1.603 or later. Check **Outpost agent** under **Machines**
and [update the host](/docs/updates/#update-a-host-from-the-app) if needed. Updating the desktop
app alone does not update the host.

Open **Machines** to see the CLI version and available updates. Choose **Activity → New**,
select the machine and choose **OpenCode**. The model picker uses provider-qualified names.
With OpenCode 1.x, effort choices come from the selected model's variants. OpenCode 2.x lists
model IDs without display names or effort choices.

The conversation shows token and context usage when the provider reports them. OpenCode uses
the machine's provider sign-ins. Its subscription limits are unavailable in Outpost.

| Permission | What OpenCode can do |
| --- | --- |
| Ask | Read and search the workspace. Ask before edits, shell commands and external tools. |
| Accept edits | Also edit workspace files. Shell commands still need approval. |
| Auto | Also fetch web pages. Shell commands and other external tools still need approval. |
| Full access | Use tools, native commands and foreground sub-agents without Outpost approvals. |
| Plan | Inspect the workspace and propose a plan. Select a working mode to implement it. |

Changing permissions resumes the conversation with fresh approval rules. Interrupt stops the
current turn. A message sent while OpenCode is working waits for the next turn. You can fork
from the latest completed reply. Foreground sub-agents appear as steps. The ACP connection
offers no separate list of detached jobs or control for stopping one.

Under **Agents → Add**, choose OpenCode to give a named agent a job, standing instructions,
wakes and a recurring schedule. Regular chats and named agents can use the on-device
`outpost-local` tools when enabled. Session details list the servers Outpost configured.
[Named agents and schedules](/docs/agents/)

## Update OpenCode

Outpost checks npm's `opencode-ai` package for newer versions. If npm trails OpenCode's other
release channels, **Machines** can omit a newer 2.x release. Follow [OpenCode's installation
instructions](https://opencode.ai/docs/) for your chosen release channel. Confirm the installed
version with `opencode --version`. Start a new session to use the update.
