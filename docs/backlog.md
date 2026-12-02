# Later

Features asked for and not yet designed. UX items are in docs/ux.md.

## GitHub integration

Asked for on 2026-11-30. Starting a session from a GitHub repository and branch shipped on
2026-12-02. The server keeps the OAuth token, and the machine clones into `~/outpost/repos`
(README, "Start a session from GitHub"). Still to do:

- **Push back and open a pull request** with the server's token. Today the session pushes with the
  machine's own Git credentials.
- **Git LFS in private repositories.** The clone and fetch carry the token, but the checkout's LFS
  smudge does not, so a private LFS repository needs the machine's own GitHub credentials.
- **Issues as a starting point.** List a repository's issues and start a session from one, with the
  issue as the first prompt and a worktree named after it.
- Likely to follow: pull request status on a session (checks, reviews, merged), and waking a session
  when its pull request needs attention (T3 Code does this by polling every two minutes).

Decided: the token lives on the server (an account setting, not session content), and listing uses
the GitHub API from the server.

## Parity with Fabric: what the 2026-11-30 audit found missing

An audit of Fabric's session UI against Outpost, trued up 2026-12-01. What is still left, most
visible first. Done since the audit:
the changes panel, the files panel in a session, login links, tmux, failed MCP servers, the request
waiting on you pinned above the composer (answerable with y and n), the needs-you strip and in-app
toast, and git commit and push cards in the conversation.

1. Copy buttons on commands and their output (messages have one).
2. Branch and a worktree mark on list rows: on Activity, and on the phone (the session header
   already shows live git for any session).
3. A filter on the session list; the sidebar lists only ten current sessions.
4. Live command output and per-step duration (needs host work: the contract has no live output for
   a running command; only a folded run of steps shows how long it took).
5. Background task detail: exit code and full output (needs host work: a task carries its start
   and latest line of output, which the Agents sheet shows, but not how it ended).
6. Tokens per turn in the conversation, and cost anywhere (cost needs host work; Details shows
   last-turn and session tokens).
7. "Applies next turn" / "restarts the session" hints when settings change.
8. Metrics and session counts on the Machines list.
9. File download, upload and git badges in the files panel (`DirectoryTree` takes a `badge`).
10. Import a session started outside Outpost (the machine has `claude.sessions.import`; the web
    does not call it); pull request chips (GitHub integration, above).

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
