---
title: Keep Outpost and your coding tools up to date
nav: Software updates
group: Manage machines
order: 10
description: Update coding tools on a connected machine and check how the Outpost host and desktop app receive updates.
---

<span id="update-claude-code-or-codex"></span>
<span id="update-claude-code-codex-or-gemini"></span>

## Update your coding tools

Open **Machines** and select an online host. Find Claude Code, Codex, Gemini, Grok, OpenCode or Pi in its software list. If the host detects a newer release, choose **Update to** beside the installed version. Updating software requires owner access to that host.

The selected machine runs the CLI’s own updater (`claude update`, `codex update`, `agy update`, `grok update`, `opencode upgrade` or `pi update`) as the host user. Check the version on the machine page when it finishes. If the updater reports an error, the page shows its message. A running session keeps its current version. Start a new session to use the update.

If Gemini, Grok, OpenCode or Pi is missing from this list, update the Outpost host and client. [OpenCode](/docs/opencode/), [Pi](/docs/pi/) and [Grok](/docs/grok/) need no Labs switch on updated services. The installed version remains visible when the release service cannot be reached.

For OpenCode, the available update comes from npm's `opencode-ai` package. It can lag behind other release channels. See [checking OpenCode 2.x updates](/docs/opencode/#update-opencode) if **Machines** offers no newer version.

## Update CLIs when idle

Open a machine under **Machines** and enable **Update CLIs when idle** in its **Software** list. The machine's setting starts off and requires owner access to change. You need a supporting service, host and web, desktop or iOS app. Updated services no longer require a Labs switch.

If you left a machine's setting on but turned the Labs option off, automatic CLI updates can resume after the service update. To stop updates, turn that machine’s setting off.

The host can update a coding tool once a newer version has remained the newest version it has seen for 24 hours. That wait starts when this host discovers the version, and survives a restart. Checks begin five minutes after the host starts, then run roughly every hour.

Before updating, the host checks its Outpost sessions for that coding tool. Starting a session, running a turn or background task, or waiting for your input holds the update back. For example, a busy Claude Code session delays Claude Code's update while an idle Codex can still update.

Automatic updates use the same CLI updater as **Update to**. If an update fails and the CLI is still behind, its software row shows a failure notice. Web and desktop also show any error details. Retries wait at least six hours, then 12 hours, then 24 hours after each further failure. Check the installed version and any error details before updating by hand.

Turn off the machine's switch to stop its future automatic CLI updates. There is no longer an account-wide Labs switch for this. The [host](#how-automatic-host-updates-work) and [desktop app](#update-the-desktop-app) have separate update settings.

## Update a host from the app

Open **Machines** and select an online machine. The web console shows **Update to** beside **Outpost agent** when the server offers that machine a newer release. Choose it to update the background host service. Your [desktop app updates separately](/docs/desktop/#update-the-app).

Confirming installs the release offered to that machine and restarts it immediately, even while sessions are busy. Running work is interrupted, and pending approvals, plans and forms are lost. Finish that work first if you need to preserve it.

After installation the page shows the new version while the agent restarts. If the agent is already current, the button disappears. If the connection drops before you get a result, check the installed version when the machine reconnects before trying again.

This needs owner access, host v0.1.510 or later and a supporting web, desktop or iOS client. Older hosts can update automatically or [by hand](#update-or-roll-back-by-hand) before you use this action. Release targets and machine pins still apply.

## How automatic host updates work

A release build of the host checks for updates after startup and roughly every four hours. It verifies the release signature against a built-in key and checks the downloaded binary against the signed checksum before installing it.

Published macOS host binaries from v0.1.602 also carry the AndrewMorgan Ltd. Developer ID signature and are notarized by Apple. This is separate from Outpost's release-signature and checksum checks. The host runs your coding tools; the [desktop app](/docs/desktop/) is a separate installation with its own updates.

A pending approval or other request for your input holds the restart until you answer. An active turn or a background task, such as a background shell or subagent, can delay the restart for up to 12 hours. Development builds skip automatic updates.

The server operator chooses the host release offered to machines and can pin a machine to a specific release. A newer GitHub release may therefore differ from the version your host is offered. Hosts do not automatically install an older or equal version. Operators can follow the repository’s [host release procedure](https://github.com/andyjmorgan/outpost/blob/main/AGENTS.md#shipping-an-agent).

Updated hosts recheck the offered release during a long wait and immediately before installing it. A changed offer replaces the waiting version; a withdrawn offer is not installed. If the final check cannot reach the source, installation waits for a later update check.

## Update the desktop app

The desktop app checks for newer releases and asks before installing one. These updates are separate from host updates. Follow the [desktop update instructions](/docs/desktop/#update-the-app) for your operating system.

## Prepare a host for named schedules

[Named schedules](/docs/agents/#give-one-agent-several-schedules) need a supporting host, service and app. Host v0.1.596 adds the compatibility safeguard; it does not add named schedules itself. Install it before upgrading to a host with named schedules. This leaves a rollback copy that understands storage compatibility.

Updated services no longer require **Named schedules** in Labs. An existing single schedule appears as **Schedule**, with **When due** set to **Wait**. Reading it does not change its storage or next run.

The first named-schedule change updates the agent's schedule storage. An older client can no longer edit that agent's schedules, even after you remove them all. The host checks its saved rollback binary before allowing this change.

If the host reports that the fallback binary has no store guard, check the installed version and release offered by your server operator. A later compatible host update replaces the older fallback. Updating the desktop app alone does not fix this host requirement.

Once the storage has changed, manual and automatic rollback refuse an incompatible host. Keep the existing session data and install a compatible host release if an older binary refuses to open it.

## If machines appear online but will not open

Reload an old browser tab, or update your desktop app or [iPhone and iPad app from the App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701). The hosted service now requires the shared relay connection supported by desktop v0.1.385 and later and updated native iOS builds. Older clients may list machines correctly but fail whenever you open one.

If the problem remains after updating, check the [machine’s connection and sign-in status](/docs/web-console/#when-a-machine-cannot-reconnect).

## If Files, Import or Compact after run is missing

These features no longer have Labs switches. Older installed apps may still hide them after the service update. Reload the web console, update the [desktop app](/docs/desktop/#update-the-app), or check the [App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701) for an iOS update. Updating the host alone does not update your apps.

Each feature still needs a supporting host, app and access level. Check the requirements for [Files](/docs/files/), [importing a CLI session](/docs/import-sessions/) or [compacting after a scheduled run](/docs/agents/#compact-after-a-scheduled-run). Availability on iPhone still depends on the installed native build.

## If New session or Groups looks like the old layout

The new session layout and groups on Activity no longer have Labs switches. They are on for every account. Older installed apps may still show the previous layout, or hide grouping, until you reload the web console, update the [desktop app](/docs/desktop/#update-the-app), or install an [iOS update from the App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701). Updating the host alone does not update your apps.

## If the CLI did not start in time

An updated host reports when a coding CLI starts but does not become ready before its time limit. Updated apps show **The CLI did not start in time**. Older apps may show **The turn failed** with the same details.

Read the CLI name, time limit and any **It last printed** text. Claude Code, Codex and Pi may include a short excerpt of startup output, with common credential patterns masked. Other coding tools may have no excerpt.

On the host computer, open the same CLI as the host’s user. Check for an unfinished sign-in, a CLI update or a stalled MCP server. Finish that setup, then resend your instruction in Outpost.

With a supporting service and host, Outpost automatically tries opening the CLI once more after a startup timeout. Updated services no longer require a Labs switch. This retries only startup timeouts, not a running turn or other failures. If both starts time out, the message reports two attempts.

## If a Claude session keeps showing Starting

On older hosts, sending a slash command such as `/btw` during a running turn could leave later messages queued behind a turn that never starts. Host v0.1.475 fixes this. Update the host, stop any stuck turn, then choose [Reload harness](/docs/web-console/#reload-after-configuration-changes) once it is idle. Check pending work before resending an instruction.

## Use Gemini with approvals

With host v0.1.406 or later and a supporting app, Gemini offers **Ask**, **Accept edits**, **Full access** and **Plan**. **Auto** also needs Antigravity CLI 1.5.4 or later. Ordinary sessions use your saved **Default permissions** when the host supports that choice. New [named agents](/docs/agents/#create-a-named-agent) default to Full access where available. Full access runs tools without approval; choose it only when that is what you intend.

The desktop app supports these choices from v0.1.406. Web and iOS clients need the corresponding update too. An older host may offer only Full access. It does not silently turn a restricted default into Full access; update the host and app to use approvals instead.

Host updates follow the operator’s release target. Installing a new desktop package alone does not update the host. A host still offered an earlier release will need to wait for that target to change.

## Check the installed version

Run these commands on the host. In Windows PowerShell, use `.\outpost-host.exe` from its installation folder in place of `outpost-host`.

```sh
outpost-host version
outpost-host status
outpost-host update --check
```

The `updates:` line in the status output explains whether an update is waiting, was installed or was refused.

## Update or roll back by hand

Host v0.1.607 or later waits for running turns and background tasks before a manual update. Older hosts do not offer this wait; finish work before updating them.

```sh
# Wait up to 30 minutes
outpost-host update

# Wait up to two hours
outpost-host update --wait 2h

# Refuse if work is running
outpost-host update --wait 0

# Interrupt work and restart
outpost-host update --force

# Restore the saved version
outpost-host update --rollback
```

The command shows what it is waiting for. Press Ctrl-C to stop waiting. Answer pending requests first: a request already waiting for you when the command checks prevents the update from proceeding. Requests that arrive during the wait also hold it up.

New work can start during the download, so the command checks again before restarting. Both waits share one time limit. If the first wait expires, nothing is installed. If the final check prevents a restart, the new binary may already be installed while the old service keeps running. Read the result and check `outpost-host status` before retrying; the service can restart into the installed version at a later quiet update check.

`--force` skips the wait and can interrupt running work or discard a pending approval, plan or form. The app’s [Update to action](#update-a-host-from-the-app) also forces a restart; it does not use this command’s wait.

A new version is on probation until it connects to Outpost. If it keeps crashing, or has not connected within five minutes, the host tries to restore the previous version. The saved version must support the current session storage; an incompatible rollback is refused. After a successful rollback, the host skips the failed version until a newer one is published. A network outage during probation can also cause this. Check the status output if the host cannot recover.

To turn automatic updates off, install with `OUTPOST_UPDATE=off outpost-host install`, or run the host in the foreground with `outpost-host run --no-update`.

## Check the release keys

On first install, compare the fingerprints in `outpost-host status` with the [published release keys](https://github.com/andyjmorgan/outpost#check-the-host-agents-release-keys).

## Remove the host installation

Run `outpost-host uninstall` on the machine to remove its service and installed binaries, including rollback and partial-update files. Host v0.1.490 or later performs this cleanup. It keeps the configuration directory; uninstalling is not account deletion.

Run `outpost-host unenrol` to remove the local enrolment and sign-in credentials. It removes the service and tries to revoke the sign-in. It keeps the binaries, session history and machine’s encryption key.

Unenrolling does not remove the machine’s row from Outpost. If the command reports that revocation failed, remove the machine under **Machines** to cut off its access.
