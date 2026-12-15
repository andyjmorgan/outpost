---
title: Move files to and from a host
nav: Files
group: Manage machines
order: 9.5
description: Create folders and upload, download, rename and delete files on a connected host.
---

Use Files to bring an agent’s result back to your computer or send it material to work with. For example, download a generated report from your workstation, or upload a reference image into its project folder.

The files live on the selected [Outpost host](/docs/). Upload sends a file from the device using Outpost; download brings a host file to that device.

<span id="turn-on-file-actions"></span>

## Open files

1. In **Machines**, select an online host and open **Files**. You can also open Files from a session’s panes or menu.
2. Browse to the folder you want to use. Check the path before changing anything.

The actions need a supporting host and access to its files. Use host v0.1.491 or later and an updated client. If a control is missing, check the [host and app versions](/docs/updates/) and your device’s access.

## Create a folder

Use an updated web or desktop app, or a supporting native iOS build. **New folder** appears when the host supports folder creation and your device has file access.

In **Files** or when choosing a working folder for a session or agent, select the parent folder. Check the path, then choose **New folder** (the folder with a plus sign). Enter one name and choose **Create**.

Outpost creates the folder on the host and selects it. In a folder picker, select **Choose** or tap the checkmark to use it. Cancelling the picker leaves the folder on the host.

## Download or upload a file

Uploads and downloads support files up to 64 MiB each. Transfers stream through the encrypted connection and check the file’s checksum.

In the web console or desktop app, open a file row’s three-dot menu and choose **Download**. Folders do not have a download action.

Updated web and desktop clients accept Windows drive paths and UNC shares as well as Mac and Linux paths. If a Windows folder cannot be selected or an upload does not start, reload the web console or update the desktop app.

To upload, use the upload button or drop files into the file panel. Outpost sends them to the folder currently shown.

If the folder already contains a file with that name, Outpost asks before replacing it. Choose **Cancel** to keep the existing file.

## Rename or delete

Use the row’s three-dot menu to choose **Rename…** or **Delete…**. On a supporting native iOS build, press and hold a row in Files for these actions. Native iOS does not yet offer file uploads or downloads through this menu.

Renaming keeps the item in the same folder. It refuses a name already used there.

Deletion is permanent. Deleting a folder removes its contents too; nothing goes to a trash folder. Review the confirmation and any warning about sessions using that folder before choosing **Delete**. [Completing a session](/docs/tasks-and-subagents/#finish-a-session) is a separate action.

## Check access before changing files

Reading or downloading needs view access. Creating folders, uploading, renaming and deleting need file access on the host. These actions do not grant permissions the host has not given.

The hosted MCP service does not expose these file actions directly. Agents running on your machines have their own [local tool access rules](/docs/mcp/#use-the-local-tools-inside-outpost).
