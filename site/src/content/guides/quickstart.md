---
title: Connect your first machine
nav: Quickstart
group: Get started
order: 1
description: Install the Outpost host on a Mac, Linux or Windows machine, then start a coding session from the app or web console.
---

Outpost has two parts: a host that runs your agents and an interface that lets you control them.

| Part | Where it runs | What it does |
| --- | --- | --- |
| Outpost host | Each computer where agents will work | Runs coding tools beside your projects and stores session history |
| Outpost app or web console | A computer, iPhone, iPad or browser | Shows the work and lets you send instructions or answer requests |

Install a host on each computer where agents will work. The desktop app can install one on this computer after you sign in. Closing the app leaves the host working.

## Prepare your machine

Use a Mac, Linux or Windows machine that can stay online while the agent works. Install a supported coding CLI for that operating system, then open it as your usual user. Sign in and send a short prompt to check that the CLI can reach its provider.

Outpost supports Claude Code, Codex, Gemini through Antigravity CLI, [Grok CLI](/docs/grok/), [OpenCode](/docs/opencode/) and [Pi](/docs/pi/). Install each tool you want to use on the host; installing the desktop app does not install these coding tools.

For Gemini, use Antigravity CLI 1.5.1 or later with ACP v1 support. Check the permission choices your host offers before starting. Older hosts require an explicit **Full access** choice, which allows commands and edits without asking. Host v0.1.406 or later adds restricted modes with a supporting app; see [Gemini permissions and updates](/docs/updates/#use-gemini-with-approvals).

<span id="add-a-machine"></span>

## Install on macOS or Linux

Run this command on the computer where your agents will work. For Windows, use the [Windows installation steps](#install-on-windows).

<div class="install-snippet">

```sh
curl -fsSL https://dash.agentoutpost.app/install.sh | sh
```

<button type="button" data-copy-command hidden>Copy install command</button>

</div>

Open the link the installer prints and sign in with your Outpost account. If you run your own Outpost server, use the install command from **Machines → Add** in its web console.

The installer runs the host as your user. The host connects out to Agent Outpost, so you can leave inbound ports closed. Check the service on the machine with the following command.

```sh
outpost-host status
```

### Linux without a user service

If installation warns that systemd user services are unavailable, it has written the service file but has not started the host. On a systemd machine, follow the warning to enable lingering for your user, log in directly as that user and run `outpost-host install` again.

In a container or workspace without systemd, run `outpost-host run` through its process manager or startup script. Keep the host’s configuration directory and project files across restarts. Installing the binary alone does not keep a host running.

<span id="add-a-windows-machine"></span>

## Install on Windows

Open PowerShell on the computer where your agents will work and run this command. If you run your own Outpost server, use the install command from **Machines → Add**, and choose **Windows**.

```powershell
irm https://dash.agentoutpost.app/install.ps1 | iex
```

Open the link the installer prints and sign in with your Outpost account. The host runs as your user through a Task Scheduler logon task named `outpost-host`. Installation does not need administrator rights. State and logs live under `%LOCALAPPDATA%\outpost-host`. Keep that user signed in for the task to run.

## Open Outpost

Open the [web console](https://dash.agentoutpost.app/) or [install the desktop app](/docs/desktop/) and sign in with the account you used above. Under **Machines**, check that your host is online.

Connecting to a new host may ask you to sign in again, even if Outpost already shows you as signed in. This is a security check for the end-to-end encrypted connection: the host needs fresh proof that this app or browser’s encryption key belongs to your account. Follow the sign-in prompt using the same account, then return to the machine. See [why a new host may need another sign-in](/docs/security/#why-a-new-host-may-ask-you-to-sign-in-again).

The desktop app is available for macOS, Windows and Linux. After you sign in it can install a host on that computer, and it connects to your other hosts.

On iPhone or iPad, [get Agent Outpost from the App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701) and sign in with the same account. You can also use Safari. See the [iPhone and iPad guide](/docs/ios/) for setup and notifications.

## Start a session

1. Open **Activity** and select **New**.
2. Choose your machine and the coding agent you signed in to. Select a project folder on that machine.
3. If the folder is a Git repository, turn on **New worktree** to give the session its own branch and working directory.
4. Create the session and send a first prompt, such as “Run the tests and tell me which ones fail.”

You can close the console while the agent works. Pick up the session in the [web console](/docs/web-console/), [desktop app](/docs/desktop/) or [on iPhone](/docs/ios/).

If the coding CLI does not become ready, follow [startup troubleshooting](/docs/updates/#if-the-cli-did-not-start-in-time).

For your next task, [start from a GitHub repository](/docs/github/) or [let another agent delegate work through MCP](/docs/mcp/).

## Add more machines

Install the host on each computer you want to use and sign in with the same account. **Machines** lists them together. Each host keeps its own tools, repositories and session history.

Each app or browser must establish trust with the new host. Be ready to sign in again on the device you use to control it. Pairing an iPhone does not also pair your desktop browser.

## If your machine is missing

Check that the host is online, that the installer finished signing in and that the console uses the same account. If the machine appears but an agent is unavailable, check that the host’s user can run that coding CLI and has signed in to it.

On an updated host, a coding CLI installed after the host started can appear without a restart. While a tool is missing, the host rechecks its login environment at most once a minute. Allow time for discovery, then check **Machines** again. If it stays missing, confirm the CLI is on the host user’s login `PATH`. New sessions use the refreshed environment.

If the host is listed but asks you to sign in again, finish that sign-in before retrying. On iPhone or iPad, use **Sign in again** on the machine page. This establishes trust with your device; it does not require reinstalling the host.

To work across providers and machines, [plan a task with a dedicated agent team](/docs/teamwork/).
