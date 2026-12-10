---
title: Continue a CLI conversation in Outpost
nav: Import a conversation
group: Work with agents
order: 4.7
description: Import a closed Claude Code, Codex, Gemini or Grok conversation from a host and continue it in Outpost.
---

Bring a conversation you started in a terminal into Outpost, then follow it from your browser or desktop app. The coding tool and project stay on the original host.

For example, finish a Codex turn in your workstation’s terminal and close that CLI session. Import it to continue from another device.

## Choose a closed conversation

Close the CLI conversation on its host before importing it.

1. In the web console or desktop app, open **Preferences → Labs** and turn on **Import sessions**.
2. Under **Machines**, open the host where the CLI conversation took place and choose **Import**.
3. Choose the coding tool under **Harness**. Search by title, or paste its native conversation ID.
4. Select a conversation and check its working folder. Choose **Import** to continue it in Outpost.

Import supports Claude Code, Codex, Gemini through Antigravity CLI, and Grok. Gemini imports need a Mac or Linux host; they are unavailable on Windows hosts. OpenCode has no importer yet.

You need steering access, host v0.1.507 or later, and a supporting web or desktop client. Native iOS does not yet offer the import dialog.

Outpost lists conversations from the host user’s CLI history. It hides those it can detect as still open elsewhere, and excludes sessions already managed by Outpost. On Windows, an open Codex or Grok conversation can still appear; close it in the CLI first.

If a row says **Folder gone**, restore its original working folder before importing.

## Resume or fork

**Import** resumes the original native conversation. **Fork** copies it when the coding tool supports that operation; Gemini does not currently support import forks.

Both choices use the original project folder. Forking the conversation does not create an isolated Git worktree. Avoid concurrent edits from another session in that folder.

The new Outpost session uses your saved **Default permissions**, subject to the host’s supported modes. Check them before asking it to act.

## Read the imported history

Outpost copies up to the last 200 user and assistant messages for display. It does not import the old tool steps. If reading that history fails, the displayed conversation may be empty even though the coding tool can resume its native context.

After import, use the usual [console controls](/docs/web-console/) to send a prompt, review changes and answer requests. Keep the host running when you leave the app.
