---
title: Delegate a coding task through MCP
nav: MCP delegation
group: Work with agents
order: 5
description: Connect another agent to the Agent Outpost Model Context Protocol server so it can start a coding session on your machine and bring back the results.
---

## Connect your agent

1. From a browser your machine already trusts, open **Preferences**, then **Outpost MCP**. Turn on **Allow MCP** and **Allow steering**. Check that the online machine has applied the setting.
2. In your agent’s MCP client, such as Claude.ai, add a remote MCP server. Use the hosted endpoint below and sign in with the same Agent Outpost account.
3. Ask the agent to list your Agent Outpost machines and recent project folders. Pick an online machine with Claude Code or Codex installed and signed in.

```text
https://mcp.agentoutpost.app/mcp
```

## Hand off a task

Give the delegating agent the machine name, project folder and outcome you want. For example, if your host is named devbox and the repository is in a folder named client:

> On devbox, start a Codex session in the client repository on a new branch named fix/retry-limit. Stop the retry loop after three attempts and add a timeout test. When I ask for the result, summarize the diff and tell me which tests passed.

The delegating agent can use `session_start` to open the worktree and send the assignment. Codex edits the files and runs the tests on devbox. Ask the delegating agent for an update. It can use `session_read` to inspect the diff and test output, or `session_send` to pass along a follow-up. You can also open the session in Agent Outpost to review the change yourself.

## Coordinate a team across machines

Give the coordinating agent a full brief, including what each specialist owns and how to tell when the work is done. For example, “Have the deployment agent on the build host check the release. Once it reports the shipped version, send the version and changes to the documentation agent on my other machine.”

The coordinator can start a fresh session with `session_start` or send work to an existing agent with `session_send`. It can read the deployment result with `session_read`, then pass the relevant commit, version and test results to the documentation session. The coordinator handles that handoff. Each worker sees its own conversation and works in its own folder, so a commit or branch is a useful way to share code between machines.

Claude Code and Codex run under the account signed in on each selected host and consume its normal allowance. A separate service hosting the coordinating agent can have its own usage terms. The [Usage panel](/docs/usage/) shows the subscription windows your coding CLIs report.

## Choose what other agents can do

**Allow MCP** grants read access to session summaries. **Allow steering** also lets clients start sessions, read detailed results, send follow-ups and answer pending requests. These settings apply across the account’s machines. A delegated session starts in **Ask** mode by default.

**Allow full access** is a separate permission for sessions that can run commands and edit files without asking. You can leave it off for the example above. To stop new assignments while keeping read access, turn off **Allow steering**.

The Agent Outpost MCP server can read the session information it returns to the delegating agent. The connection between that server and your machine is end-to-end encrypted through Outpost Cloud. See [how the encrypted connection works](/docs/security/).
