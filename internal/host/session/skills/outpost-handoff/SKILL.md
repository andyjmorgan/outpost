---
name: outpost-handoff
description: Continue the current Outpost coding session on another of the user's machines when they request a handoff. Use for ordinary Git sessions with outpost-local.
---

# Hand off this session

Use the user's destination and instructions below. Check `machines_list` first. The destination must be online, allow steering from this machine, and have the same coding CLI. Resolve an ambiguous destination with the user before publishing anything.

Check Git status, including untracked paths, and review staged and unstaged changes for this task. Avoid opening secrets such as .env files. If unrelated changes prevent a clean checkout, stop before committing or publishing, explain what remains and keep this session open. Preserve the user's index and working files. Never reset, stash or discard work to make the tree clean.

Preserve all task work on a uniquely named handoff branch. Reuse an existing clean, published task branch when possible. Otherwise stage the task files explicitly and commit only those changes, including required generated files. Leave credentials and local settings out. Review the outgoing commits and diff, check for sensitive or unrelated content and run the repository's required checks before pushing.

Publish the branch to the project's intended Git remote only when the user's request authorizes that push. Use a normal push without force and verify the remote branch points to the local HEAD. Do not merge or open a pull request as part of the transfer.

Call `outpost-local.session_handoff` with the destination machine ID, the pushed GitHub repository as owner/name, the published branch, the full commit hash, and a handover prompt. For an existing destination clone that already has the commit, supply its full folder path in place of the GitHub repository. The prompt should give the user's goal and constraints, decisions, changed files, checks run and their results, remaining risks and the next concrete step. Include important user instructions. Omit secrets and private reasoning.

On success, tell the user the branch, commit and returned chat link, then finish this turn. Outpost marks the source complete after a successful turn if nothing new is waiting. Do not call session_complete yourself. If the result is uncertain, use sessions_list on the destination and session_read with the returned ID or matching branch to see whether the prompt arrived. Do not retry until you know it did not arrive. Leave the source available on failure and report what happened.
