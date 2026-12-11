---
title: Use Pi
nav: Pi
group: Work with agents
order: 4.07
description: Run Pi sessions and named agents from the browser, desktop app or iOS.
---

Turn on **Pi** under **Preferences → Labs**. It starts off. Your choice follows your account
across devices and applies to hosted MCP and local MCP on updated hosts. Turning it off keeps
existing chats accessible. If the switch is missing, your administrator may have set
`OUTPOST_FEATURE_PI` on the server to choose for everyone.

Use host v0.1.519 or later and an updated web console, desktop app or supporting native iOS build.
The host runs Pi; updating the app alone does not install or update either tool on your machine.

Install Pi 1.9.1 or a later 1.x release as the user who runs your Outpost host, with
`npm install -g @earendil-works/pi-coding-agent`. The older `@mariozechner/pi-coding-agent`
package is deprecated and too old. Check the installation with `pi --version`. Sign in or set
provider keys in Pi itself: run `pi`, then `/login`, or edit Pi's `models.json`.
[Pi on GitHub](https://github.com/earendil-works/pi)

Open **Machines** to see the CLI version and available updates. Choose **Activity → New**,
select the machine and choose **Pi**. The model picker lists the models Pi reports. Effort sets
Pi's thinking level. Outpost uses Pi's default profile (`~/.pi/agent`) and its sign-ins. Usage
and subscription limits are unavailable in Outpost.

Pi has no permissions of its own. Outpost asks the host before every Pi tool call, and the
session's permission decides.

| Permission | What Pi can do |
| --- | --- |
| Ask | Read and search the workspace. Ask before everything else. |
| Accept edits | Also edit and write files in the session's folder, except under `.git`, `.pi` and `.agents`. |
| Auto | Also use MCP tools that declare themselves non-destructive. Shell commands still need approval. |
| Full access | Run every tool without Outpost approvals. |
| Plan | Read and search only, including read-only MCP tools. Everything else is refused. |

A permission change applies to the next tool call. Interrupt stops the current turn. A message
sent while Pi is working steers the current turn. Compact uses Pi's own compaction, which refuses
a conversation too short to summarise. You can fork from the latest completed reply. Pi has no
background tasks. A question from one of your own Pi extensions appears as a question in the chat.

With host v0.1.527 or later and **Import sessions** also on in Labs, you can continue a conversation you had in the Pi CLI.
Outpost shows its current branch, the one Pi would reopen, and its name when you gave it one.
Quit Pi in that folder first. [Continue a CLI conversation](/docs/import-sessions/)

Under **Agents → Add**, choose Pi to give a named agent a job, standing instructions, wakes and a
recurring schedule. Every Pi chat Outpost starts gets the on-device `outpost-local` tools. Servers
in Pi's own `mcp.json` still load.
[Named agents and schedules](/docs/agents/)
