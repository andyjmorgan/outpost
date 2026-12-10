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

Install OpenCode 1.19.6 or a later 1.x release as the user who runs your Outpost host. With npm,
the official package is `opencode-ai`. Check the installation with `opencode --version` and
list your available models with `opencode models`. Use `opencode auth login` on the machine
for a provider that needs a sign-in. [OpenCode installation instructions](https://opencode.ai/docs/)

Open **Machines** to see the CLI version and available updates. Choose **Activity → New**,
select the machine and choose **OpenCode**. The model picker uses provider-qualified names.
The effort choices come from the selected model's variants. The conversation shows token and
context usage when the provider reports them. OpenCode uses the machine's provider sign-ins.
Its subscription limits are unavailable in Outpost.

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
