---
title: Continue a CLI conversation in Outpost
nav: Import a conversation
group: Work with agents
order: 4.7
description: Import a closed Claude Code, Codex, Gemini, Grok or Pi conversation from a host and continue it in Outpost.
---

Bring a terminal conversation into Outpost and continue it from another device. The coding tool and project stay on the original host.

For example, close a Codex conversation on your workstation. Import it from your phone to continue the work.

## Choose a closed conversation

Close the CLI conversation on its host before importing it.

1. Open **Preferences → Labs** and turn on **Import sessions**.
2. Under **Machines**, open the host where the CLI conversation took place.
3. On web or desktop, choose **Import**. On a supporting iOS build, open the machine’s three-dot menu and choose **Import Session…**.
4. Choose the coding tool under **Harness** on web or desktop, or **Agent** on iOS. Search by title, or paste its native conversation ID.
5. Select a conversation and check its working folder. Choose **Import** to continue it in Outpost.

Import supports Claude Code, Codex, Gemini through Antigravity CLI, Grok and Pi. Gemini imports need a Mac or Linux host; they are unavailable on Windows hosts. Pi also needs the **Pi** option in Labs. OpenCode has no importer yet.

You need steering access, host v0.1.507 or later (v0.1.527 or later for Pi), and a supporting web, desktop or native iOS client. If the import action is missing, check the Labs option and your [host and app versions](/docs/updates/). Updating the host alone does not update the iOS app.

Outpost lists conversations from the host user’s CLI history. It hides those it can detect as still open elsewhere, and excludes sessions already managed by Outpost. On Windows, an open Codex or Grok conversation can still appear; close it in the CLI first.

Pi does not mark the conversation it has open. While Pi runs in a folder, outside Outpost, Outpost hides every Pi conversation from that folder; quit Pi there to import one. Outpost cannot see a Pi that opened a conversation from another folder, and on Windows it sees no running Pi at all, so close Pi before importing.

If a row says **Folder gone**, restore its original working folder before importing.

## Resume or fork

**Import** resumes the original native conversation. **Fork** copies it when the coding tool supports that operation; Gemini does not currently support import forks.

Both choices use the original project folder. Forking the conversation does not create an isolated Git worktree. Avoid concurrent edits from another session in that folder.

The new Outpost session uses your saved **Default permissions**, subject to the host’s supported modes. Check them before asking it to act.

## Read the imported history

Outpost copies up to the last 200 user and assistant messages for display. It does not import the old tool steps. If reading that history fails, the displayed conversation may be empty even though the coding tool can resume its native context.

After import, use the usual [console controls](/docs/web-console/) to send a prompt, review changes and answer requests. Keep the host running when you leave the app.
