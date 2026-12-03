---
title: Monitor a machine while your agents work
nav: Machine performance
group: Manage machines
order: 9.5
description: Inspect processor use, memory, load and network traffic on an online host from the Agent Outpost web console.
---

## Read the live charts

Open **Machines** and select the Mac or Linux host running your session. Its performance tiles show processor use, memory use, load average and network traffic. Select a tile to expand the charts and see the available readings from the last five minutes.

A slow build is a good reason to look at several readings together. If the processor is busy and the machine has memory to spare, check which process is using the CPU. If memory is nearly full, inspect swap use before sending another job to that host.

## Inspect the machine

The machine page also lists storage volumes and busy processes when the host reports them. The readings describe the whole machine, including work outside Agent Outpost. An offline host cannot stream new samples.

Before starting another session, you can also check which coding CLI versions are installed on this host. See [how to update a harness from the web console](/docs/updates/#update-claude-code-or-codex).
