---
title: Open a terminal or attach to tmux
nav: Terminal and tmux
group: Work with agents
order: 8
description: Inspect your project in a shell and return to existing tmux sessions on your connected machines.
---

## Open a shell in the project

In the desktop web console, open the session and select **Terminal**. The shell opens in the session’s working directory, including its worktree if it has one. Run `git status` to see the branch and pending changes before running your usual commands.

For a machine-level shell, select the machine under **Machines** and choose **Terminal**. Your browser needs terminal access on that host. Commands run with the host user’s permissions.

## Attach to a tmux session

Install tmux on the host if you use it for long-running work. Start a named session in a host terminal.

```sh
tmux new -s build
```

Detach with Ctrl+B, then D. The desktop sidebar lists tmux sessions on online machines where you have terminal access. Select **build** to attach again and see the same processes and output.
