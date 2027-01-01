---
title: Install the desktop app
nav: Desktop app
group: Get started
order: 2
description: Download Outpost for macOS, Windows or Linux and follow your coding sessions in a native desktop window.
---

The desktop app is your interface to Outpost. It shows conversations, changes and requests from connected hosts; it does not run the coding tools itself.

The host is a separate background service on each computer where agents work. You can install both on one computer, or use the app to control hosts elsewhere. Closing the app does not stop them.

## Download Outpost

After you sign in, the app offers to install the host on this computer when it does not already have one. The host downloads from Outpost, then this computer needs its own approval: open the page and confirm the code. That approval is separate from the app's sign-in. You can skip it and install later from **Machines → Add a machine → Install on this computer**, or add a different computer instead.

Choose your operating system and processor from the [desktop downloads on the home page](/#download-desktop). Each desktop release includes `SHA256SUMS` for checking the downloaded files, and `SHA256SUMS.sig`, the release key's signature over it.

## Install for your operating system

### macOS

Open the universal DMG and move Outpost to Applications. The same download supports Intel and Apple silicon. The app and DMG are signed and notarized. A ZIP is also available.

### Windows

Run the Intel / AMD installer for an x64 PC, or the Arm64 installer for Windows on Arm. It installs for your user account.

The installers are unsigned. If SmartScreen warns about the package from the linked Outpost release, choose **More info**, then **Run anyway**.

### Linux

Install the DEB or RPM for your processor with your distribution’s package manager. Choose amd64 for Intel or AMD, or Arm64 for a 64-bit Arm system.

On Ubuntu, choose the DEB. Ubuntu 24.04 and later restrict the user namespaces that WebKitGTK needs for its sandbox. The package installs an app-specific AppArmor profile to allow them, while preserving administrator changes.

The x86_64 AppImage is an option for Intel and AMD systems without that restriction. Make it executable before opening it. It does not start on Ubuntu 24.04 or later while the restriction is enabled; use the DEB there. Keep the system security settings and WebKitGTK sandbox enabled.

Linux packages are unsigned and use GTK 4 and WebKitGTK 6.0.

## Sign in and choose a machine

Open Outpost and sign in. The app opens your system browser for authentication, then returns you to the desktop window.

While you finish in the browser, the app shows **Finish signing in in your browser**. If you close that tab, select your sign-in provider again. Use **Reopen** if that button is shown.

The app uses the same account and connected machines as the web console. If this computer already has an enrolled host, **Machines** marks it **This machine** and selects it first for a new session.

Web links and tool sign-in links open in your system browser. Return to Outpost after finishing a sign-in. If a remote tool ends at a localhost callback, [paste that final address back into Outpost](/docs/sign-ins-and-requests/#sign-in-to-an-mcp-server).

Choose a machine under **Activity → New** to start a session. See [using the console](/docs/web-console/) for the sidebar, commands and session controls.

The first connection to a host may send you through sign-in again. The host checks fresh proof linking your account to the app’s encryption key before trusting it. This is part of establishing the end-to-end encrypted connection, even on the same computer. Use the same account and return to the app. See [why a new host may ask for another sign-in](/docs/security/#why-a-new-host-may-ask-you-to-sign-in-again).

## Connect to the host on this computer

When both the desktop app and local host support it, session traffic goes directly between them on your computer. Other hosts still connect through Outpost Cloud. The local connection uses the same device authentication and end-to-end encryption as a relayed connection.

If the local connection cannot open, the app can use the relay instead. An older host may need an [update](/docs/updates/) to support the direct path. If you skipped the offer at sign-in, install the host from **Machines**. An installed host that is not running is offered a start, not a second install.

This is not a fully offline mode. The app still needs the server’s machine list, and first pairing needs the identity provider. A local session connection can remain open while the relay reconnects.

## Close or quit the app

Closing the window keeps Outpost in the system tray, or the menu bar on macOS. Choose **Quit Outpost** there to exit. Opening the app again brings its existing window forward.

Your host agents keep running when you close or quit the app. While Outpost stays in the tray, it can send system notifications for approvals and questions when you are using the computer. Quitting the app stops its notifications.

## Get notified on this computer

Allow Outpost notifications in your operating system. **Preferences → Notifications → Notify me on this computer** controls them for this computer and is on by default.

Select an alert to open its session, then review and answer the request. With desktop v0.1.384 or later, your phone is alerted only if you do not open the session within 20 seconds. See [when desktop and phone alerts appear](/docs/notifications/) for activity rules and Linux support.

## Update the app

Outpost checks for a newer release every few hours and verifies its signature before installing it.

On macOS, Sparkle offers the update, installs it and relaunches Outpost. Choose **Outpost → Check for Updates…** to check immediately; the tray menu has the same command. Its window lists what is new. Sparkle also lets you skip a release or come back later. Older copies that still open a disk image need one final install by dragging Outpost onto Applications; subsequent updates use Sparkle.

On Windows and Linux, the tray menu shows **Update to v0.1.N…** and you get one notification. The notification and the confirmation say what is new, and **Release notes** opens the full notes on GitHub. Nothing installs until you choose to update. Windows runs the installer. A Linux AppImage replaces itself and restarts; a `.deb` or `.rpm` opens in your software installer. You can also install a newer package from the [desktop release list](https://github.com/andyjmorgan/outpost/releases?q=desktop).

On Windows and Linux, **Check for updates…** stays in the tray menu even while **Update to v0.1.N…** is shown. Both actions check the latest release again, as does choosing to download from an open confirmation, so an older offer does not make you update twice.

Desktop releases use tags such as `desktop-v0.1.N`. GitHub’s **Latest** release is for host agents, so use the desktop list to find app updates.

For source, build instructions and the desktop connection design, see the repository’s [notes for contributors](https://github.com/andyjmorgan/outpost/blob/main/AGENTS.md#desktop-app).
