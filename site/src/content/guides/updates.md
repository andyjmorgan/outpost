---
title: Update the coding tools and the Outpost host
nav: Software updates
group: Manage machines
order: 10
description: Update Claude Code or Codex on a connected machine from the web console and check how the Outpost host updates itself.
---

## Update Claude Code or Codex

Open **Machines** in the web console and select an online host. Find Claude Code or Codex in its software list. If the host detects a newer release, choose **Update to** beside the installed version. Your browser needs steering access to that host.

The selected machine runs the CLI’s own updater (`claude update` or `codex update`) as the host user. Check the version on the machine page when it finishes. If the updater reports an error, the page shows its message. A running session keeps its current version. Start a new session to use the update.

## How automatic host updates work

A release build of the host checks for updates after startup and roughly every four hours. It verifies the release signature against a built-in key and checks the downloaded binary against the signed checksum before installing it.

A pending approval or other request for your input holds the restart until you answer. An active turn can delay the restart for up to 12 hours. Development builds skip automatic updates.

## Check the installed version

Run these commands on the machine that runs the host.

```sh
outpost-host version
outpost-host status
outpost-host update --check
```

The `updates:` line in the status output explains whether an update is waiting, was installed or was refused.

## Check the release keys

On first install, compare the fingerprints in `outpost-host status` with the [published release keys](https://github.com/andyjmorgan/outpost#check-the-host-agents-release-keys). The [release guide](https://github.com/andyjmorgan/outpost/blob/main/docs/releases.md) covers manual updates and rollback.
