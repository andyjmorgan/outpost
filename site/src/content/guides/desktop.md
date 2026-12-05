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

The desktop app connects to computers that already run the Outpost host. To run coding agents on this computer, [set up its host first](/docs/). You can also use the app to control hosts on other computers.

Choose your operating system and processor from the [desktop downloads on the home page](/#download-desktop). The downloads come from GitHub Releases. Each desktop release includes `SHA256SUMS` for checking the downloaded files.

## Install for your operating system

### macOS

Open the universal DMG and move Outpost to Applications. The same download supports Intel and Apple silicon. The app and DMG are signed and notarized. A ZIP is also available.

### Windows

Run the Intel / AMD installer for an x64 PC, or the Arm64 installer for Windows on Arm. It installs for your user account.

The installers are unsigned. If SmartScreen warns about the package from the linked Outpost release, choose **More info**, then **Run anyway**.

### Linux

Install the DEB or RPM for your processor with your distribution’s package manager. Choose amd64 for Intel or AMD, or Arm64 for a 64-bit Arm system.

The x86_64 AppImage is another option for Intel and AMD systems. Make it executable before opening it. Linux packages are unsigned and use GTK 4 and WebKitGTK 6.0.

## Sign in and choose a machine

Open Outpost and sign in. The app opens your system browser for authentication, then returns you to the desktop window.

The app uses the same account and connected machines as the web console. If this computer already has an enrolled host, **Machines** marks it **This machine** and selects it first for a new session.

Choose a machine under **Activity → New** to start a session. See [using the console](/docs/web-console/) for the sidebar, commands and session controls.

## Close or quit the app

Closing the window keeps Outpost in the system tray, or the menu bar on macOS. Choose **Quit Outpost** there to exit. Opening the app again brings its existing window forward.

Your host agents keep running when you close or quit the app. The desktop app does not yet send native attention notifications.

## Update the app

Updates are manual. Install a newer package from the [desktop release list](https://github.com/andyjmorgan/outpost/releases?q=desktop).

Desktop releases use tags such as `desktop-v0.1.N`. GitHub’s **Latest** release is for host agents, so use the desktop list to find app updates.

For source, build instructions and the desktop connection design, see the repository’s [desktop app documentation](https://github.com/andyjmorgan/outpost/blob/main/docs/desktop.md).
