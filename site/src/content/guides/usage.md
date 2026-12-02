---
title: Track subscription usage
nav: Subscription usage
group: Work with agents
order: 7
description: Read Claude Code and Codex usage windows and choose the agent with the most subscription capacity for a new session.
---

## Read usage and reset times

Open **Usage** in the web console sidebar. Each signed-in account shows the limits its provider reports, the percentage used and the next reset time where available. A short usage window and a weekly window can reset at different times.

Agent Outpost asks your online machines for these readings because the coding CLIs are signed in there. If usage is missing, check that a machine is online and its CLI is authenticated.

## Choose an agent for new work

In **Preferences**, find **New sessions start with** and set **Agent** to **Most headroom**. When you select a machine for a new session, Agent Outpost compares its available coding agents and uses the reported limits to suggest one.

You can still choose Claude Code or Codex for an individual session. The preference applies when starting new work. An existing conversation stays with the agent that started it.
