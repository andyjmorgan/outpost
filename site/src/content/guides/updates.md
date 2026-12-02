---
title: Check host updates
nav: Host updates
group: Manage machines
order: 10
description: Understand when Agent Outpost installs a signed host release and check update status from the machine.
---

## How automatic updates work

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
