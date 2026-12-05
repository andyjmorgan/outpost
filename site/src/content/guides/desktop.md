---
title: Install the desktop app
nav: Desktop app
group: Get started
order: 2.1
description: Download Outpost for macOS, Windows or Linux and follow your coding sessions in a native desktop window.
---

## Download Outpost

Choose your operating system and processor from the [desktop downloads on the home page](/#download-desktop). The downloads come from GitHub Releases. Each desktop release includes `SHA256SUMS` for checking the downloaded files.

Desktop releases use tags such as `desktop-v0.1.N`. GitHub’s **Latest** release is for host agents, so use the [desktop release list](https://github.com/andyjmorgan/outpost/releases?q=desktop) when checking for a newer app.

## Install for your operating system

| System | Installation |
| --- | --- |
| macOS | Open the universal DMG and move Outpost to Applications. It supports Intel and Apple silicon. The published macOS app and DMG are signed and notarized. A ZIP is also available. |
| Windows | Run the installer for amd64 or Arm64. It installs for your user account. The installers are unsigned; if SmartScreen warns, choose **More info**, then **Run anyway** for the package you downloaded from the linked Outpost release. |
| Linux | Install the DEB or RPM for amd64 or Arm64 with your distribution’s package manager. An AppImage is available for x86_64; make it executable before opening it. Linux packages are unsigned and use GTK 4 and WebKitGTK 6.0. |

## Sign in and choose a machine

Open Outpost and sign in. The app opens your system browser for authentication, then returns you to the desktop window.

The app uses the same account and connected machines as the web console. If this computer already has an enrolled host, **Machines** marks it **This machine** and selects it first for a new session.

The desktop app does not yet bundle or install the host agent. To run coding agents on this computer, [install the host separately](/docs/). You can also use the app to work with hosts on other computers.

## Close or quit the app

Closing the window keeps Outpost in the system tray, or the menu bar on macOS. Choose **Quit Outpost** there to exit. Opening the app again brings its existing window forward.

Your host agents keep running independently of the desktop window. Automatic desktop-app updates and native attention notifications are not yet available. To update, install a newer package from the desktop release list.

For source, build instructions and the desktop connection design, see the repository’s [desktop app documentation](https://github.com/andyjmorgan/outpost/blob/main/docs/desktop.md).
