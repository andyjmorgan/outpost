---
title: Use the web console on Android and desktop
nav: Android and desktop
group: Get started
order: 2
description: Start a session in a desktop browser and continue it on Android while your coding agent works on the same host.
---

## Open the web console

Open the [Agent Outpost web console](https://dash.agentoutpost.app/) in your Android or desktop browser. Sign in with the account you used to connect your machine. Under **Activity**, open an existing session or choose **New**.

Under **Machines**, you can see every host connected to your account. Choose a host when you create a session. The browser is your client. Your coding CLI runs on the connected host, using its repositories, tools and signed-in account. If this is your first session, [connect a machine](/docs/).

For a native window on macOS, Windows or Linux, [install the desktop app](/docs/desktop/). It uses the same web client and connected machines.

## Organize the sidebar

At desktop width, Activity lists every open session. On a phone, it shows the latest 10. Folded Agents, Terminals and Usage sections keep their saved state when the sidebar narrows to icons. Select the terminal icon to show machines, or the usage gauge to open account usage.

You can [star named agents](/docs/agents/#keep-favorite-agents-close) to keep up to three shortcuts above Activity.

## Move between desktop and Android

Start a task in your desktop browser, then open the web console on Android with the same account. Select the same session under **Activity** to read the response, review **Changes** or answer a pending approval. Closing the browser leaves the agent running on the host.

On desktop, you can also [open a shell or attach to tmux](/docs/terminal/). For iPhone access, see [connect from iPhone](/docs/ios/).

## Work in the session canvas

Ask the agent for a diagram, a screenshot or a chart and inspect it in the conversation. You can also fork a reply to try a different approach. See [diagrams, images and session forks](/docs/session-canvas/).

If a CLI opens a sign-in URL or an MCP tool asks for input, the session gives you a place to act on it. See [sign-in links and tool requests](/docs/sign-ins-and-requests/).

## Pick a command or skill

Type `/` at the start of a message to open the command picker. In Codex, type `$` within a message to find an enabled workspace skill. Select a suggestion and add any arguments before sending it.

Claude Code and Gemini supply their command lists through their CLIs. Codex offers `/compact`, `/review` and `/goal` alongside skills. A recognized slash command sent during a running turn waits for its own turn.

## Follow repository work

**Activity** and the session’s **Details** show repositories touched by the session and associated pull requests. Open a PR link to inspect its current status on GitHub.

## Reload after configuration changes

After changing MCP servers, skills or plugins, open the session menu and choose **Reload harness**. This restarts the coding CLI while keeping the conversation, settings and draft. First finish or stop the active turn and background work, and answer or dismiss pending requests.

When the web console shows **Outpost was updated**, choose **Reload** to load the new web app. That reload refreshes the browser page; it does not reload the coding CLI.
