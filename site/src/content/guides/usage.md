---
title: Track subscription usage
nav: Subscription usage
group: Work with agents
order: 7
description: Read Claude Code and Codex usage windows and choose the agent with the most subscription capacity for a new session.
---

## Read usage and reset times

Open **Usage** in the web console sidebar. Each signed-in account shows the limits its provider reports, the percentage used and the next reset time where available. A short usage window and a weekly window can reset at different times.

The web console asks your online machines for fresh readings every five minutes. Machines signed into the same provider seat share one row showing the freshest reading. When a host cannot identify the seat, its reading stays separate. If usage is missing, check that a machine is online and its CLI is authenticated.

## Delegate new work by headroom

In **Preferences**, find **New sessions start with** and set **Agent** to **Most headroom**. When you select a machine for a new web-console session, Agent Outpost compares the installed, supported coding agents and preselects the one with the most reported headroom. You can send your task straight to that agent or choose the other one.

Outpost compares each subscription’s fullest account-wide usage window. For example, if Claude is 20% through its five-hour allowance but 80% through its weekly allowance, its tightest window has 20% left. If Codex has at least 45% left in each window, Outpost selects Codex. Claude’s model-specific limits and extra-spend budget are excluded from this ranking.

An agent with a reported allowance takes priority over an unknown reading. Ties use the picker’s existing order. An existing conversation stays with the agent that started it. When [delegating through MCP](/docs/mcp/), the caller selects Claude Code or Codex explicitly.
