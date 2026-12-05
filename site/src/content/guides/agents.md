---
title: Give an agent a job and a schedule
nav: Named agents and schedules
group: Work with agents
order: 4
description: Give a Claude Code, Codex or Gemini agent a standing prompt and schedule recurring assignments on its home machine.
---

A named agent is a specialist you can keep working with. Give it a job such as planning, reviewing code or maintaining documentation. It keeps a permanent conversation and can work with agents on other providers and machines. See [how to plan and run an agent team](/docs/teamwork/).

## Create a named agent

1. Open **Agents** and choose **Add**.
2. Give the agent a name and a job. Select its home machine, coding CLI, model and permissions.
3. Write a **Standing prompt**. Describe its responsibilities, the project it should use and what a good result looks like.
4. Save the agent. Open its conversation from **Agents** to try an assignment.

A named agent has a permanent conversation on its home machine. For example, a release reviewer could use this standing prompt.

> Review changes since the last release in ~/work/client. Summarize user-facing changes and flag missing tests. Leave the working tree clean.

To use Gemini, install and sign in to a [compatible Antigravity CLI](/docs/#prepare-your-machine) on the home machine. Select **Full access** explicitly when adding the agent. Create Gemini agents through this dialog; the MCP `agent_create` tool supports Claude Code and Codex only.

You can set **Icon color** for generated initials or an SVG icon URL. Choose **Reset** to follow the theme accent again. This setting does not recolor bitmap images.

## Schedule an assignment

Edit the agent and open **Schedule**. Set **Repeat** to **Once**, **Every day** or **Every X hours**. For a daily review, choose the time and time zone. For an hourly interval, check the upcoming run times.

Enter an assignment for the scheduled run, or leave it empty to use the standing prompt. Save the schedule and keep the home machine running. Read the result in the agent’s conversation.

Scheduled runs and one-off wakes use the agent’s saved permissions. An **Ask** agent can wait for approval and leave unattended work unfinished. Give each assignment a clear completion condition and check any unresolved requests in its conversation.

## Pause the schedule

Set **Repeat** to **Off** and save. You can still send the agent a message or edit its standing prompt.

## Keep favorite agents close

Choose **Favorite** from an agent’s conversation menu. On the web, you can also open its three-dot menu in **Agents**. On iOS, press and hold the agent and choose **Favourite**. A filled star appears beside its name.

The three most recently starred agents appear above Activity. Additional favorites remain in the Agents list. Removing a shortcut makes room for the next most recently starred favorite.

Favorites are stored on each agent’s home machine and sync to connected web, desktop and iOS clients through the encrypted channel. Changing a favorite requires admin access and a host that supports favorites. The full **Agents** directory continues to list every agent.

## Manage an agent through MCP

An external MCP client’s `agent_create` uses your saved **Default permissions** where its access allows them. Otherwise, it starts the agent in **Ask**. Check the returned `permissions` and any `note`. Creation through `outpost-local` starts in **Ask**, because it cannot read the account default.

Use `agent_profile` to read the stored prompt, then save an edited prompt with the returned revision. Edit the stored profile instead of its generated `AGENT.md` copy. Renaming preserves the conversation, schedule and wakes.

`agent_delete` first returns a preview without deleting anything. Deletion requires the exact agent name and that preview’s revision. It permanently removes the profile, conversation, schedule and wakes.
