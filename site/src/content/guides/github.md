---
title: Run a session against a GitHub repository
nav: GitHub and worktrees
group: Work with agents
order: 6
description: Connect GitHub, choose a repository and branch, and let an agent build and test in a worktree on your machine.
---

## Connect GitHub

Open **Preferences** in the hosted web console. Under **Integrations**, choose **Connect GitHub** and complete the GitHub authorization. Return to the console with the machine you plan to use online.

The **Folder / GitHub** choice appears only when the integration is connected or needs reconnecting, and the server and host support it. If GitHub is missing, connect it in Preferences first. If it asks you to reconnect, finish that before choosing a repository.

## Start from a repository

1. Open **Activity** and choose **New**. Select the machine and coding agent.
2. Under **Work in**, select **GitHub**. Search for the repository and choose the branch you want to start from.
3. Set **New branch** to a name for this change and create the session.
4. Send your assignment. Agent Outpost prepares a working copy on the selected machine, where the agent can edit files and run your project’s tests.

Try “Add a test for a request that times out on the third attempt.” Open **Changes** to inspect the diff before asking the agent to commit or push.

The suggested new branch starts with `outpost/session-`. Replace it with a name that describes the work if you prefer. For a long branch list, open the picker and type in its filter; filtering does not change the selected branch. The current iOS app also offers searchable repository and branch pickers.

After a session starts, the web console or desktop app remembers your Folder or GitHub choice and the last repository on that device. The next GitHub session starts with the repository’s default branch selected; check it before creating the session.

## Use a checkout you already have

Choose **Folder** under **Work in** and select the local repository. Turn on **New worktree** to isolate the session from your current checkout. Under **Start from**, choose a local branch or the latest published commit when an upstream is available.

On installations without the GitHub integration, you can clone the repository on the machine first and use this folder workflow.

In the web console or desktop app, the folder picker’s recent-folders dropdown lets you return to a folder you used before.

In an updated web or desktop app, enter the full path in **Folder path** and press Enter to browse it. Use a path on the selected host, such as `C:\Users\me\source` on Windows or `/home/me/source` on Linux. Select **Choose** to use the folder. A missing folder shows an error in the listing.

## How GitHub access is stored

The Outpost server holds your GitHub connection so it can list repositories and branches. The hosted service encrypts its stored tokens in the database with a server-held key. This is separate from the end-to-end encryption of session content: the server can use the tokens, and a host receives one when it needs to clone or fetch.

The host passes that token to the Git command without saving it in the checkout. Pushing from a session uses the machine’s own Git credentials. **Disconnect** in Integrations removes the stored connection and asks GitHub to revoke its grant. If Outpost says GitHub could not confirm revocation, remove Outpost under **GitHub Settings → Applications** too.
