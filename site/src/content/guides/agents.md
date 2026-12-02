---
title: Give an agent a job and a schedule
nav: Personas and schedules
group: Work with agents
order: 4
description: Create a dedicated Claude Code or Codex agent with a standing prompt and schedule recurring assignments on its home machine.
---

## Create a named agent

1. Open **Agents** and choose **Create agent**.
2. Give the agent a name and a job. Select its home machine, coding CLI, model and permissions.
3. Write a **Standing prompt**. Describe its responsibilities, the project it should use and what a good result looks like.
4. Save the agent. Open its conversation from **Agents** to try an assignment.

A named agent has a permanent conversation on its home machine. For example, a release reviewer could use this standing prompt.

> Review changes since the last release in ~/work/client. Summarize user-facing changes and flag missing tests. Leave the working tree clean.

## Schedule an assignment

Edit the agent and open **Schedule**. Set **Repeat** to **Once**, **Every day** or **Every X hours**. For a daily review, choose the time and time zone. For an hourly interval, check the upcoming run times.

Enter an assignment for the scheduled run, or leave it empty to use the standing prompt. Save the schedule and keep the home machine running. Read the result in the agent’s conversation.

## Pause the schedule

Set **Repeat** to **Off** and save. You can still send the agent a message or edit its standing prompt.
