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
