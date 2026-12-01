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

## Update the Outpost agent from the web (asked for 2026-11-30)

The agent now updates itself (docs/releases.md). Still to add: an "update available" marker when a
machine's agent is older than the server ships, and an Update button that asks the agent to update now.

## Direct mode: one machine, no control plane (discussed 2026-11-30, undecided)

The agent serves the web app itself and speaks the session contract over a local WebSocket, as a
second mode (`outpost-host serve`) beside the enrolled one. Open questions: how a browser is trusted
without the sign-in server (a one-time code printed by the agent is the simplest, and is a pairing
step), and HTTPS for anything but localhost (a certificate on the machine, or Tailscale). Across
machines, WebRTC with the control plane introducing the two ends was the alternative.

## Approve MCP access inside the OAuth flow (discussed 2026-11-30, undecided)

Today claude.ai signs in, then is sent to /grant for the machine key. To make it one flow the MCP
service would front OAuth itself: sign in at Keycloak, then /grant, then the code goes back. Cheaper
first steps: remember the last choice on /grant, and longer idle and hard limits.

## Found 2026-11-30

- The agent on easternkingdoms did not update itself from v0.1.71; it reported that as the latest
  just after v0.1.75 was published. Not diagnosed.
- Fork, restart survival mid-turn, the sign-in link and Codex Auto are tested against stand-ins only.
- minigpu is enrolled but has neither Claude Code nor Codex installed.

## Left open by the review of 2026-12-01

Five Codex reviews (session core, adapters, web client, machine access control, server and
rendering) found about 70 defects; all but these were fixed.

- Agent updates are not signed. The checksum comes from the server that serves the binary. Needs
  a signed manifest checked against a public key built into the agent, and a signing key in CI.
- A machine's socket has no deadline tied to its token; closing on expiry would drop healthy
  machines during an identity-provider outage, so it needs a grace rule.
- A shell whose `terminal.open` reply was lost and whose tab then closed is left running. The
  machine should end shells nobody attached to after a grace period.
- The token-kind check lets a token with no `typ` through. Check a live Keycloak access token, and
  make the check strict if it carries `typ: Bearer`.
- The iPhone keyboard fix (shell follows the visible viewport) has not been seen on a device.
- A lost answer after a restart ends the turn. It could be re-delivered if adapters reported that
  the agent's request survived.
- Sharing a live thread with Codex Desktop's own daemon is not implemented.
- A delayed whole-conversation fork can pick up extra history if its source is deleted first.
- The raw `claude.spawn`, `codex.attach` and `codex.detach` methods have no callers; remove them.
- CLI error output is logged as it comes. Logs are on the owner's machine; revisit if they travel.
- The login card no longer adopts a CLI's only loopback listener when a link names no port.
