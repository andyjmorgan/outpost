---
title: Connect your first machine
nav: Quickstart
group: Get started
order: 1
description: Connect a Mac, Linux or Windows machine to Agent Outpost and run your coding agents from the web console or desktop app.
---

## Prepare your machine

Use a Mac, Linux or Windows machine that can stay online while the agent works. Install a supported coding CLI for that operating system, then open it as your usual user. Sign in and send a short prompt to check that the CLI can reach its provider.

You can use the [web console](https://dash.agentoutpost.app/) or [download the desktop app](/#download-desktop) for macOS, Windows or Linux. The desktop app is a client. Install the Outpost host separately on each computer where agents will work, using the steps below.

Outpost labels Antigravity CLI as **Gemini**. It needs version 1.5.1 or later with ACP v1 support. Gemini sessions require you to select **Full access** explicitly. This lets the agent run commands and change files without asking.

## Add a machine

Run this command in a terminal on the Mac or Linux machine where you want your agents to work.

<div class="install-snippet">

```sh
curl -fsSL https://dash.agentoutpost.app/install.sh | sh
```

<button type="button" data-copy-command hidden>Copy install command</button>

</div>

Open the link the installer prints and sign in with your Agent Outpost account. In the [web console](https://dash.agentoutpost.app/), open **Machines** and look for the new host. You can also copy the command from **Machines → Add**. If you run your own Outpost server, use the command from its console.

The installer runs the host as your user. The host connects out to Agent Outpost, so you can leave inbound ports closed. Check the service on the machine with the following command.

```sh
outpost-host status
```

## Add more machines

Repeat the installation on each host you want to use. Sign in with the same account each time. **Machines** lists all your hosts, and each keeps its own tools, repositories and session history.

## Add a Windows machine

1. Open the [latest host-agent release](https://github.com/andyjmorgan/outpost/releases/latest). Download `outpost-host-windows-amd64.exe` for Intel or AMD, or `outpost-host-windows-arm64.exe` for Windows on Arm.
2. Keep the executable in a permanent folder under your user account and rename it `outpost-host.exe`.
3. Open PowerShell in that folder and run the commands below. Follow the enrollment link and confirm the displayed code.

```powershell
.\outpost-host.exe enrol
.\outpost-host.exe install
.\outpost-host.exe status
```

The host runs as your user through a Task Scheduler logon task named `outpost-host`. Installation does not need administrator rights. State and logs live under `%LOCALAPPDATA%\outpost-host`. Keep that user signed in for the task to run.

The [desktop downloads](/docs/desktop/) are separate from these host-agent executables.

## Start a session

1. Open **Activity** and select **New**.
2. Choose your machine and the coding agent you signed in to. Select a project folder on that machine.
3. If the folder is a Git repository, turn on **New worktree** to give the session its own branch and working directory.
4. Create the session and send a first prompt, such as “Run the tests and tell me which ones fail.”

You can close the console while the agent works. Pick up the session in the [web console](/docs/web-console/), [desktop app](/docs/desktop/) or [on iPhone](/docs/ios/).

For your next task, [start from a GitHub repository](/docs/github/) or [let another agent delegate work through MCP](/docs/mcp/).

## If your machine is missing

Check that the host is online, that the installer finished signing in and that the console uses the same account. If the machine appears but an agent is unavailable, check that the host’s user can run that coding CLI and has signed in to it.
