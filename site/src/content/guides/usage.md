---
title: Track subscription usage
nav: Subscription usage
group: Work with agents
order: 7
description: Read your coding agents’ usage windows and choose an agent by available subscription capacity.
---

## Read usage and reset times

Select the **Usage** icon at the bottom of the web console sidebar or phone drawer. It opens a panel with all your accounts. Each signed-in account shows the limits its provider reports, the percentage used and the next reset time where available. A short usage window and a weekly window can reset at different times.

While the page is visible, the web console checks your online machines for readings every five minutes. The host also caches readings, so usage can be about 10 minutes old. Machines signed into the same provider seat share one row showing the freshest reading. When a host cannot identify the seat, its reading stays separate. If usage is missing, check that a machine is online and its CLI is authenticated.

Gemini uses the account signed in to Antigravity CLI. Its usage separates Gemini quotas from partner-model quotas. These pools can have different limits and reset times.

Grok reports one weekly plan window when available. With host v0.1.442 or later, the same interactive Grok sign-in on several machines shares one usage row. An API-key account without a plan window has no subscription reading. Grok usage appears in the web console, desktop app and supporting native iOS builds.

## Use another subscription on the same machine

The usual CLI sign-in appears as **Default sign-in**. Claude Code and Codex support extra subscription profiles. Gemini, Grok, OpenCode and Pi use their usual CLI sign-in.

To add a subscription, create a directory named for it under the host's configuration directory and sign in there. On macOS or Linux, use the commands below for a profile called **Work**. Run the commands for the provider you use.

```sh
state_dir="${OUTPOST_CONFIG_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/outpost-host}"

mkdir -p "$state_dir/profiles/codex/Work"
CODEX_HOME="$state_dir/profiles/codex/Work" codex login

mkdir -p "$state_dir/profiles/claude/Work"
CLAUDE_CONFIG_DIR="$state_dir/profiles/claude/Work" claude auth login
```

Restart the Outpost host after adding a directory. Choose **Subscription** when starting a session on web or iOS. The host uses that sign-in for the model list, usage, session, and forks. Keep the directory name when resuming existing sessions. MCP clients can discover names with `machines_list` and pass `profile` to `session_start`.

## Choose a default coding agent

In **Preferences → New sessions start with**, set **Agent** to your preferred coding tool or **Most headroom**. Updated clients offer all available tools, including OpenCode and Pi when enabled in Labs. If the selected machine lacks your saved choice, Outpost falls back to the same selection used by Most headroom. Check the choice before starting.

OpenCode and Pi have no subscription reading. Neither outranks a tool with reported allowance when Outpost selects by headroom.

## Delegate new work by headroom

In **Preferences**, find **New sessions start with** and set **Agent** to **Most headroom**. On web and iOS, Outpost compares Claude Code and Codex subscription profiles with the native Gemini quota on the selected machine. For Gemini it uses the lower of the remaining five-hour and weekly allowances. When Gemini wins, the picker selects your last native Gemini model if available, or another native model from the machine. You can change the model before starting.

The web console, desktop app and supporting native iOS builds also include Grok when the machine offers it, using its reported plan allowance.

**Most headroom** favors allowance you can use before it resets. It compares the time left with allowance above a 10% reserve. A plan with room to spare and a reset soon can outrank a less-used plan whose reset is days away. A tight short-term limit still reduces that plan’s ranking. Claude’s model-specific limits and extra-spend budget are excluded.

New session shows the tightest window’s remaining percentage and reset time when available. A known allowance takes priority over an unknown reading. If every plan has 10% or less remaining, Outpost chooses the one with the most left; remaining ties follow the picker’s order. An existing conversation stays with the agent that started it.

When delegating through MCP, the caller selects the coding agent explicitly. It can [check capacity with `usage_read`](/docs/mcp/#check-capacity-before-delegating) before making that choice. The app’s Usage panel does not depend on that tool.
