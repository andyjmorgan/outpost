---
title: Monitor a machine while your agents work
nav: Machine performance
group: Manage machines
order: 9.5
description: Check an online host’s processor, memory and network activity before starting more work.
---

## Read the live charts

Open **Machines** and select the host running your session. Its performance tiles show the readings available on that operating system, such as processor, memory and network activity. Select a tile to expand the charts and see the available readings from the last five minutes.

A slow build is a good reason to look at several readings together. If the processor is busy and the machine has memory to spare, check which process is using the CPU. If memory is nearly full, inspect swap use before sending another job to that host.

## Inspect the machine

The machine page also lists storage volumes and busy processes when the host reports them. The readings describe the whole machine, including work outside Agent Outpost. An offline host cannot stream new samples.

On updated macOS hosts, the storage list omits volumes hidden by Finder and local read-only mounts such as disk images. The root volume remains visible. This avoids counting the same system storage twice or showing a mounted installer as an almost-full disk.

Before starting another session, you can also check which coding CLI versions are installed on this host. See [how to update a coding CLI](/docs/updates/#update-claude-code-codex-or-gemini).
