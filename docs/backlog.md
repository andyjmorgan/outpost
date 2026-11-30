# Later

Features asked for and not yet designed. UX items are in docs/ux.md.

## GitHub integration

Asked for on 2026-11-30.

- **Branches to and from a machine.** Pick a repository and branch from GitHub and have it cloned or
  fetched onto a machine to work on; push the session's branch back and open a pull request.
- **Issues as a starting point.** List a repository's issues and start a session from one, with the
  issue as the first prompt and a worktree named after it.
- Likely to follow: pull request status on a session (checks, reviews, merged), and waking a session
  when its pull request needs attention (T3 Code does this by polling every two minutes).

Open design questions:

- Where the GitHub token lives. The server must not hold content, so the natural home is the machine
  (its own `gh` login or a token in the agent's keychain), with the browser asking the machine to list
  issues and branches over the encrypted channel.
- Whether listing uses `gh` on the machine or the GitHub API directly from the agent.

## Parity with Fabric: what the 2026-11-30 audit found missing

An audit of Fabric's session UI against Outpost. Not yet built, most visible first. "Ready" means
the machine already has the data or the call.

1. Changes panel in a session: changed-file count, git status, per-file diffs (ready: `git.status`,
   `git.diff`, `git.revs`).
2. Files panel from inside a session, rooted at its folder (ready; the panel exists on the machine page).
3. Login links: when a CLI on the machine opens a URL (a sign-in), show it to the person, and replay
   the callback on the machine. The machine half exists (`internal/host/openurl`, `host.openUrl`,
   `http.loopbackGet`); the new session adapters do not mint its tokens and the web does not show it.
4. A request waiting on you pinned above the composer, with y / n keys.
5. Branch and worktree on list rows; live git state for any session, not only worktree ones.
6. Switching sessions from inside one, and a filter on the list.
7. Background task detail: elapsed, exit code, output, a count (needs host work for output).
8. Tokens and cost per turn and in the context meter (cost needs host work).
9. Copy buttons on commands, output and answers.
10. Live command output and per-step duration (`output.subscribe` is in the contract, not built).
11. Git commit and push cards in the conversation (ready).
12. A needs-you strip and in-app toast (the push half is step 8, notifications).
13. tmux sessions on the machine page (ready: `tmux.list`), with the floating terminal.
14. "Applies next turn" / "restarts the session" hints when settings change.
15. MCP servers that failed to connect.
16. Metrics and session counts on the Machines list.
17. File download, upload and git badges in the files panel.
18. Import a session started outside Outpost; pull request chips (GitHub integration, above).

Slash commands are parked (researched 2026-11-30: a `/` menu from Claude's command list, command
output, `/compact` for both agents, queueing, `/model` and `/clear` as Outpost's own, Codex skills).

## Fork a session from a reply (asked for 2026-11-30)

T3 Code lets you branch a conversation from any reply; the user called it "incredibly good". Each
agent can do it natively: Codex has `thread/fork`, Claude Code has `--fork-session` with `--resume`.
It needs a `session.fork` command in the contract (new session id, the item to fork from), each
adapter's fork call, and a fork button beside copy under an agent's reply.

## Update the Outpost agent from the web (asked for 2026-11-30)

The agent now updates itself (docs/releases.md). Still to add: an "update available" marker when a
machine's agent is older than the server ships, and an Update button that asks the agent to update now.
