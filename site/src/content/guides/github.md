---
title: Run a session against a GitHub repository
nav: GitHub and worktrees
group: Work with agents
order: 6
description: Connect GitHub, choose a repository and branch, and let an agent build and test in a worktree on your machine.
---

## Connect GitHub

Open **Preferences** in the hosted web console. Under **Integrations**, choose **Connect GitHub** and complete the GitHub authorization. Return to the console with the machine you plan to use online.

## Start from a repository

1. Open **Activity** and choose **New**. Select the machine and coding agent.
2. Under **Work in**, select **GitHub**. Search for the repository and choose the branch you want to start from.
3. Set **New branch** to a name for this change and create the session.
4. Send your assignment. Agent Outpost prepares a working copy on the selected machine, where the agent can edit files and run your project’s tests.

Try “Add a test for a request that times out on the third attempt.” Open **Changes** to inspect the diff before asking the agent to commit or push.

The suggested new branch starts with `outpost/session-`. Replace it with a name that describes the work if you prefer. For a long branch list, open the picker and type in its filter; filtering does not change the selected branch. The current iOS app also offers searchable repository and branch pickers.

## Use a checkout you already have

Choose **Folder** under **Work in** and select the local repository. Turn on **New worktree** to isolate the session from your current checkout. Under **Start from**, choose a local branch or the latest published commit when an upstream is available.

On installations without the GitHub integration, you can clone the repository on the machine first and use this folder workflow.
