---
title: Connect your first machine
nav: Quickstart
group: Get started
order: 1
description: Connect a Mac or Linux machine to Agent Outpost and run your first Claude Code or Codex session from the web console.
---

## Prepare your machine

Use a Mac or Linux machine that can stay online while the agent works. Install Claude Code or Codex, then open the CLI as your usual user. Sign in and send a short prompt to check that the CLI can reach its provider.

## Connect the host

1. Open the [web console](https://dash.agentoutpost.app/) in an Android or desktop browser and sign in.
2. Open **Machines**, choose **Add a machine** and copy the install command.
3. Run the command in a terminal on the machine that will run your agent. Follow the installer’s sign-in link using the same Agent Outpost account.
4. Return to **Machines** and check that your machine appears online.

The installer runs the host as your user. The host connects out to Agent Outpost, so you can leave inbound ports closed. Check the service on the machine with the following command.

```sh
outpost-host status
```

## Add more machines

Repeat the installation on each Mac or Linux host you want to use. Sign in with the same account each time. **Machines** lists all your hosts, and each keeps its own tools, repositories and session history.

## Start a session

1. Open **Activity** and select **New session**.
2. Choose your machine and the coding agent you signed in to. Select a project folder on that machine.
3. If the folder is a Git repository, turn on **New worktree** to give the session its own branch and working directory.
4. Create the session and send a first prompt, such as “Run the tests and tell me which ones fail.”

You can close the console while the agent works. Pick up the session in the [Android or desktop web console](/docs/web-console/) or the [iOS app](/docs/ios/).

For your next task, [start from a GitHub repository](/docs/github/) or [let another agent delegate work through MCP](/docs/mcp/).

## If your machine is missing

Check that the host is online, that the installer finished signing in and that the console uses the same account. If the machine appears but an agent is unavailable, check that the host’s user can run that coding CLI and has signed in to it.
