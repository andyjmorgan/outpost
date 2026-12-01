import { describe, expect, it } from 'vitest'
import { errorLine, gitActivity, segments } from './gitActivity'

// Outputs are as git 2.4x prints them (stdout and stderr together, as both agents report them).
const one = (command: string, output: string, status = 'completed') => {
  const all = gitActivity(command, output, status)
  expect(all).toHaveLength(1)
  return all![0]
}

describe('segments', () => {
  it('splits a chain and keeps quoted text whole', () => {
    expect(segments(`cd web && git commit -m "a; b && c" ; git push`)).toEqual([['cd', 'web'], ['git', 'commit', '-m', 'a; b && c'], ['git', 'push']])
  })
  it('skips a heredoc body', () => {
    const cmd = `git add -A && git commit -m "$(cat <<'EOF'\nFix it; really\n\nCo-Authored-By: x\nEOF\n)" && git push`
    expect(segments(cmd).map((w) => w[1])).toEqual(['add', 'commit', 'push'])
  })
  it('reads a bare heredoc as stdin', () => {
    expect(segments(`git commit -F - <<EOF\nline; one\nEOF\ngit push`)).toEqual([['git', 'commit', '-F', '-'], ['git', 'push']])
  })
})

describe('gitActivity', () => {
  it('leaves anything but git alone to the command row', () => {
    expect(gitActivity('npm test && git commit -m x', '[main abc1234] x', 'completed')).toBeNull()
    expect(gitActivity('git status', 'On branch main', 'completed')).toBeNull()
    expect(gitActivity('git log --oneline', 'abc1234 x', 'completed')).toBeNull()
    expect(gitActivity('ls', '', 'completed')).toBeNull()
    expect(gitActivity('git commit -m x', '[main abc1234] x', 'interrupted')).toBeNull()
    expect(gitActivity('git commit -m x', '[main abc1234] x', 'declined')).toBeNull()
  })

  it('reads a commit', () => {
    expect(one('git add -A && git commit -m "Add n and b"', '[main 1478878] Add n and b\n 2 files changed, 2 insertions(+)\n create mode 100644 n.txt\n')).toEqual({
      op: 'commit', label: 'Commit', tone: 'ok', branch: 'main', sha: '1478878', subject: 'Add n and b', files: 2, additions: 2, deletions: 0,
    })
    const a = one('git commit --amend --no-edit', '[feature/x c0ffee1] Show cards\n Date: Mon Dec 1 10:00:00 2026 +0000\n 4 files changed, 51 insertions(+), 9 deletions(-)\n')
    expect([a.label, a.sha, a.files, a.additions, a.deletions]).toEqual(['Amend', 'c0ffee1', 4, 51, 9])
    expect(one('git commit -m first', '[main (root-commit) 432b944] first\n 1 file changed, 1 insertion(+)').branch).toBe('main')
    expect(one('git commit -m x', '[detached HEAD 432b944] x\n 1 file changed, 1 deletion(-)').branch).toBeUndefined()
  })

  it('reads a commit made with a heredoc message, through bash -lc', () => {
    const cmd = `/bin/bash -lc 'git commit -m "$(cat <<EOF\nShip it\nEOF\n)"'`
    expect(one(cmd, '[main 9f1e3b2] Ship it\n 1 file changed, 3 insertions(+), 1 deletion(-)').subject).toBe('Ship it')
  })

  it('says why a commit failed, in git’s words', () => {
    const out = "Exit code 1\nOn branch main\nYour branch is ahead of 'origin/main' by 1 commit.\n  (use \"git push\" to publish your local commits)\n\nnothing to commit, working tree clean"
    expect(one('git commit -m nothing', out, 'failed')).toMatchObject({ label: 'Commit failed', tone: 'danger', error: 'nothing to commit, working tree clean' })
  })

  it('reads a push', () => {
    expect(one('git push', 'To ../remote.git\n   432b944..1478878  main -> main\n')).toMatchObject({ label: 'Push', tone: 'ok', from: 'main', to: 'remote', range: '432b944..1478878' })
    expect(one('git push', 'To github.com:acme/outpost.git\n   432b944..1478878  main -> main\n')).toMatchObject({ to: 'acme/outpost' })
    expect(one('git push', 'To https://github.com/acme/outpost\n   432b944..1478878  main -> main\n')).toMatchObject({ to: 'acme/outpost' })
    expect(one('git push origin f2:main', 'To github.com:acme/outpost.git\n   1478878..bfd5161  f2 -> main\n')).toMatchObject({ from: 'f2', to: 'origin/main' })
    expect(one('git push -u origin HEAD', "To github.com:acme/outpost.git\n * [new branch]      HEAD -> feature/x\nbranch 'feature/x' set up to track 'origin/feature/x'.")).toMatchObject({ from: 'feature/x', to: 'origin', fresh: true, note: 'New branch, tracking origin' })
    expect(one('git push', 'Everything up-to-date')).toMatchObject({ label: 'Push', note: 'Already up to date' })
  })

  it('shows a forced push and a rejected one in danger', () => {
    expect(one('git push --force-with-lease', 'To github.com:acme/outpost.git\n + 2cab0a4...77ab912 main -> main (forced update)')).toMatchObject({ label: 'Force push', tone: 'danger', range: '2cab0a4...77ab912' })
    const out = "Exit code 1\nTo ../remote.git\n ! [rejected]        main -> main (non-fast-forward)\nerror: failed to push some refs to '../remote.git'\nhint: Updates were rejected because the tip of your current branch is behind"
    expect(one('git push origin main', out, 'failed')).toMatchObject({ label: 'Push rejected', tone: 'danger', from: 'main', to: 'origin', error: '! [rejected]        main -> main (non-fast-forward)' })
  })

  it('reads commit and push together', () => {
    const out = '[main 9f1e3b2] Ship it\n 3 files changed, 42 insertions(+), 7 deletions(-)\nTo github.com:acme/outpost.git\n   2cab0a4..9f1e3b2  main -> main'
    expect(gitActivity('git add -A && git commit -m "Ship it" && git push', out, 'completed')?.map((a) => a.label)).toEqual(['Commit', 'Push'])
    const rejected = '[main 9f1e3b2] Ship it\n 1 file changed, 1 insertion(+)\nTo x.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to \'x.git\''
    expect(gitActivity('git commit -am "Ship it" && git push', rejected, 'failed')?.map((a) => a.label)).toEqual(['Commit', 'Push rejected'])
  })

  it('reads a pull', () => {
    expect(one('git pull origin main', 'From ../remote\n * branch            main       -> FETCH_HEAD\nAlready up to date.')).toMatchObject({ from: 'origin/main', note: 'Already up to date' })
    const ff = 'From github.com:acme/outpost\n * branch            main       -> FETCH_HEAD\nUpdating 2cab0a4..9f1e3b2\nFast-forward\n a.txt | 1 +\n 6 files changed, 120 insertions(+), 33 deletions(-)'
    expect(one('git pull', ff)).toMatchObject({ label: 'Pull', from: 'acme/outpost/main', range: '2cab0a4..9f1e3b2', files: 6, additions: 120, deletions: 33 })
    const plain = 'From github.com:acme/outpost\n   2cab0a4..9f1e3b2  main       -> origin/main\nUpdating 2cab0a4..9f1e3b2\nFast-forward\n 1 file changed, 1 insertion(+)'
    expect(one('git pull', plain)).toMatchObject({ from: 'origin/main', range: '2cab0a4..9f1e3b2' })
    const conflict = 'Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nAutomatic merge failed; fix conflicts and then commit the result.'
    expect(one('git pull', 'Exit code 1\n' + conflict, 'failed')).toMatchObject({ label: 'Pull conflict', tone: 'warn', conflicts: ['a.txt'] })
  })

  it('reads a switch', () => {
    expect(one('git checkout -b feature/x', "Switched to a new branch 'feature/x'")).toMatchObject({ label: 'Switch', to: 'feature/x', fresh: true })
    expect(one('git switch main', "Switched to branch 'main'\nYour branch is up to date with 'origin/main'.")).toMatchObject({ to: 'main', fresh: false })
    expect(one('git checkout main', "Already on 'main'")).toMatchObject({ to: 'main', note: 'Already there' })
    expect(one('git checkout nope', "Exit code 1\nerror: pathspec 'nope' did not match any file(s) known to git", 'failed')).toMatchObject({ label: 'Switch failed', to: 'nope', error: "pathspec 'nope' did not match any file(s) known to git" })
    expect(gitActivity('git checkout -- a.txt', '', 'completed')).toBeNull()
    expect(gitActivity('git checkout a.txt', 'Updated 1 path from the index', 'completed')).toBeNull()
  })

  it('reads a merge, and calls out its conflicts', () => {
    expect(one('git merge feature/x', 'Updating 1478878..b3ce154\nFast-forward\n a.txt | 1 +\n 1 file changed, 1 insertion(+)')).toMatchObject({ label: 'Merge', from: 'feature/x', note: 'Fast-forward', files: 1, additions: 1 })
    const out = 'Exit code 1\nAuto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nCONFLICT (modify/delete): b.txt deleted in HEAD and modified in feature/x.\nAutomatic merge failed; fix conflicts and then commit the result.'
    expect(one('git merge feature/x', out, 'failed')).toMatchObject({ label: 'Merge conflict', tone: 'warn', conflicts: ['a.txt', 'b.txt'] })
    expect(one('git merge --abort', '')).toMatchObject({ label: 'Merge', note: 'Aborted' })
  })

  it('reads a rebase', () => {
    expect(one('git rebase origin/main', 'Successfully rebased and updated refs/heads/feature/x.')).toMatchObject({ label: 'Rebase', from: 'feature/x', to: 'origin/main', joiner: 'onto' })
    expect(one('git rebase main', 'Current branch f2 is up to date.')).toMatchObject({ from: 'f2', note: 'Already up to date' })
    const out = 'Exit code 1\nRebasing (1/1)Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nerror: could not apply bfd5161... conflict\nhint: Resolve all conflicts manually'
    expect(one('git rebase main', out, 'failed')).toMatchObject({ label: 'Rebase conflict', tone: 'warn', to: 'main', conflicts: ['a.txt'] })
    expect(gitActivity('git rebase -i HEAD~3', '', 'completed')).toBeNull()
  })

  it('reads a stash', () => {
    expect(one('git stash', 'Saved working directory and index state WIP on main: b3ce154 feature work')).toMatchObject({ label: 'Stash', subject: 'WIP on main: b3ce154 feature work' })
    expect(one('git stash push -m "my wip"', 'Saved working directory and index state On main: my wip').subject).toBe('On main: my wip')
    expect(one('git stash pop', 'On branch main\n\tmodified:   a.txt\nDropped refs/stash@{0} (4b100543652379806a5a2c58da7b0465227fb932)')).toMatchObject({ label: 'Stash pop', from: 'stash@{0}' })
    expect(one('git stash drop', 'Dropped refs/stash@{0} (c70456c93bea7b1345779ceb5d3371bb7025481c)')).toMatchObject({ label: 'Stash drop', sha: 'c70456c' })
    expect(gitActivity('git stash list', 'stash@{0}: WIP', 'completed')).toBeNull()
  })

  it('reads a tag', () => {
    expect(one('git tag v0.42.0', '')).toMatchObject({ label: 'Tag', from: 'v0.42.0', fresh: true })
    expect(one('git tag -a v1 -m "Release" 9f1e3b2', '')).toMatchObject({ from: 'v1', sha: '9f1e3b2' })
    expect(one('git tag -d v1', "Deleted tag 'v1' (was b3ce154)")).toMatchObject({ label: 'Tag deleted', from: 'v1', sha: 'b3ce154' })
    expect(one('git tag v1', "Exit code 128\nfatal: tag 'v1' already exists", 'failed')).toMatchObject({ label: 'Tag failed', error: "tag 'v1' already exists" })
    expect(gitActivity('git tag', 'v1\nv2', 'completed')).toBeNull()
    expect(gitActivity('git tag -l "v*"', 'v1', 'completed')).toBeNull()
  })

  it('says what is under way from the command alone', () => {
    expect(gitActivity('git commit -m "Ship it"', '', 'running')).toEqual([{ op: 'commit', label: 'Commit', tone: 'ok', subject: 'Ship it' }])
    expect(gitActivity('git push origin main', '', 'running')?.[0]).toMatchObject({ label: 'Push', from: 'main', to: 'origin' })
  })

  it('pins a failure in a chain on the step git names, or falls back', () => {
    // The tag already existed: the push never ran.
    expect(gitActivity('git tag v1 && git push origin v1', "Exit code 128\nfatal: tag 'v1' already exists", 'failed')?.map((a) => a.label)).toEqual(['Tag failed'])
    // A tag that prints nothing cannot show it was made before a push failed.
    expect(gitActivity('git tag v1 && git push origin v1', "Exit code 1\nTo x.git\n ! [rejected]        v1 -> v1 (already exists)\nerror: failed to push some refs to 'x.git'", 'failed')).toBeNull()
    // The fetch failed, after the commit: no card says which.
    expect(gitActivity('git commit -m x && git fetch', "[main abc1234] x\n 1 file changed, 1 insertion(+)\nExit code 128\nfatal: unable to access 'https://x/': Could not resolve host: x", 'failed')).toBeNull()
    // Staging failed before the commit ran.
    expect(gitActivity('git add nope && git commit -m x', "Exit code 128\nfatal: pathspec 'nope' did not match any files", 'failed')).toBeNull()
    expect(gitActivity('git add -A && git commit -m x', 'Exit code 1\nOn branch main\nnothing to commit, working tree clean', 'failed')?.[0]).toMatchObject({ label: 'Commit failed', error: 'nothing to commit, working tree clean' })
  })

  it('falls back for two steps of a kind, and for a dry run', () => {
    expect(gitActivity('git commit -m A && git commit --allow-empty -m B', '[main aaaaaaa] A\n 1 file changed, 1 insertion(+)\n[main bbbbbbb] B', 'completed')).toBeNull()
    expect(gitActivity('git push --dry-run origin main', 'To x.git\n   432b944..1478878  main -> main', 'completed')).toBeNull()
    expect(gitActivity('git push -n', 'To x.git\n   432b944..1478878  main -> main', 'completed')).toBeNull()
  })

  it('leaves a fetch, and a step sent to the background, to the command row', () => {
    expect(gitActivity('git fetch origin && git push origin main', 'From x\n + 1111111...2222222 main -> origin/main (forced update)\nEverything up-to-date', 'completed')).toBeNull()
    expect(gitActivity('git tag v1 & npm test', '', 'completed')).toBeNull()
    expect(gitActivity('git push origin main 2>&1', 'To x.git\n   2cab0a4..9f1e3b2  main -> main', 'completed')?.[0].label).toBe('Push')
  })

  it('reads the cases a review found', () => {
    expect(gitActivity('git push -fn origin main', 'To x.git\n + 1111111...2222222 main -> main (forced update)', 'completed')).toBeNull()
    expect(gitActivity("git tag -n1 'v*'", 'v1  Release', 'completed')).toBeNull()
    expect(one('git rebase --onto=newbase oldbase feature', 'Successfully rebased and updated refs/heads/feature.')).toMatchObject({ from: 'feature', to: 'newbase' })
    expect(one('git push --tags', "To x.git\n * [new tag]         v1 -> v1\nerror: failed to push some refs to 'y.git'", 'failed')).toMatchObject({ label: 'Push failed', tone: 'danger', error: "failed to push some refs to 'y.git'" })
  })

  it('reads the cases a second review found', () => {
    expect(gitActivity('git merge --squash feature', 'Updating a1b2c3d..e4f5a6b\nFast-forward\nSquash commit -- not updating HEAD\n 1 file changed, 1 insertion(+)', 'completed')).toBeNull()
    expect(gitActivity('git tag v1 &', "fatal: tag 'v1' already exists", 'completed')).toBeNull()
    expect(gitActivity("git tag -ln1 'v*'", 'v1  Release', 'completed')).toBeNull()
    const c = one('git commit -m x', "[main abc1234] Document the '2 files changed' summary\n 5 files changed, 9 insertions(+), 3 deletions(-)")
    expect([c.files, c.additions, c.deletions]).toEqual([5, 9, 3])
  })

  it('reads the cases a third review found', () => {
    expect(gitActivity('git constructor', '', 'completed')).toBeNull()
    expect(gitActivity('git toString', '', 'completed')).toBeNull()
    expect(gitActivity('git tag 2>&1', 'v1\nv2', 'completed')).toBeNull()
    expect(one('git push 2>&1', 'To x.git\n   2cab0a4..9f1e3b2  main -> main').to).toBe('x')
    expect(one('git push origin main > /tmp/log 2>&1', 'To x.git\n   2cab0a4..9f1e3b2  main -> main').to).toBe('origin')
    expect(one('git -C../other commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBe(true)
  })

  it('reads the cases a fourth review found', () => {
    expect(gitActivity('git rebase --autostash main', 'Successfully rebased and updated refs/heads/f.\nApplying autostash resulted in conflicts.\nYour changes are safe in the stash.', 'completed')).toBeNull()
    expect(gitActivity('git commit -m x && cd /nonexistent', "[main abc1234] x\n 1 file changed, 1 insertion(+)\nExit code 1\n/bin/bash: line 1: cd: /nonexistent: No such file or directory", 'failed')).toBeNull()
  })

  it('reads the cases a fifth review found', () => {
    expect(gitActivity('git add missing.txt | git commit --allow-empty -m x', "fatal: pathspec 'missing.txt' did not match any files\n[main abc1234] x", 'completed')).toBeNull()
    expect(gitActivity('git tag # list existing tags', 'v1', 'completed')).toBeNull()
    expect(gitActivity('git commit -m x # done && git tag v1', '[main abc1234] x\n 1 file changed, 1 insertion(+)', 'completed')?.map((a) => a.label)).toEqual(['Commit'])
    expect(gitActivity('git pull --squash origin main', 'Updating a1b2c3d..e4f5a6b\nFast-forward\nSquash commit -- not updating HEAD\n 1 file changed, 1 insertion(+)', 'completed')).toBeNull()
    expect(one("git commit -m 'fix #12'", '[main abc1234] fix #12\n 1 file changed, 1 insertion(+)').subject).toBe('fix #12')
  })

  it('does not read a push’s up-to-date as a merge’s', () => {
    const out = 'Everything up-to-date\nUpdating a1b2c3d..e4f5a6b\nFast-forward\n 1 file changed, 1 insertion(+)'
    expect(gitActivity('git push origin main && git merge feature', out, 'completed')?.map((a) => a.note)).toEqual(['Already up to date', 'Fast-forward'])
  })

  it('sees a background step past its comment', () => {
    expect(gitActivity('git tag v1 >/tmp/tag.log 2>&1 & # background', '', 'completed')).toBeNull()
    expect(gitActivity('git tag v1 &\n', '', 'completed')).toBeNull()
    expect(gitActivity('git tag v1 # mark it', '', 'completed')?.[0].from).toBe('v1')
  })

  it('reads the cases a sixth review found', () => {
    expect(one('git push origin HEAD:main', 'To x.git\n   2cab0a4..9f1e3b2  HEAD -> main')).toMatchObject({ from: 'HEAD', to: 'origin/main' })
    expect(one('git stash apply 4b10054', 'On branch main\n\tmodified:   a.txt')).toMatchObject({ label: 'Stash apply', from: '4b10054' })
    expect(one('git stash apply 1', 'On branch main')).toMatchObject({ from: 'stash@{1}' })
    const out = 'Exit code 1\nCONFLICT (content): Merge conflict in src/my file.txt\nCONFLICT (modify/delete): docs/old notes.md deleted in HEAD and modified in feature.\nAutomatic merge failed; fix conflicts and then commit the result.'
    expect(one('git merge feature', out, 'failed').conflicts).toEqual(['src/my file.txt', 'docs/old notes.md'])
  })

  it('trusts a pipe only out of staging, and reads tag messages as messages', () => {
    expect(gitActivity('git tag v1 | git push origin v1', 'To x.git\n * [new tag]         v1 -> v1', 'completed')).toBeNull()
    expect(gitActivity('git pull && git push', 'Updating 2cab0a4..9f1e3b2\nFast-forward\n 1 file changed\nEverything up-to-date', 'completed')).toBeNull()
    expect(one('git tag --message "Release v1" v1', '').from).toBe('v1')
    expect(one('git tag -am "Release v1" v1', '').from).toBe('v1')
    expect(one('GIT_DIR=/o/.git GIT_WORK_TREE=/o git commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBe(true)
  })

  it('trusts only an && chain', () => {
    const out = '[main abc1234] x\n 1 file changed, 1 insertion(+)'
    expect(gitActivity('git commit -m x || git tag v1', out, 'completed')).toBeNull()
    expect(gitActivity('git commit -m x; git tag v1', out, 'completed')).toBeNull()
    expect(gitActivity('git commit -m x\ngit tag v1', out, 'completed')).toBeNull()
    expect(gitActivity('git commit -m x &&\n  git tag v1', out, 'completed')?.map((a) => a.label)).toEqual(['Commit', 'Tag'])
    // How Codex shows the steps of one command.
    expect(gitActivity('git add -A | git commit -m x', out, 'completed')?.map((a) => a.label)).toEqual(['Commit'])
  })

  it('does not read one step’s lines as another’s', () => {
    expect(gitActivity('git pull && git merge feature', 'Already up to date.\nUpdating a1b2c3d..e4f5a6b\nFast-forward\n 1 file changed, 1 insertion(+)', 'completed')).toBeNull()
    expect(gitActivity('git pull && git commit -m x', 'Updating a1b2c3d..e4f5a6b\nFast-forward\n 3 files changed\n[main abc1234] x\n 1 file changed, 1 insertion(+)', 'completed')).toBeNull()
  })

  it('shows a forced ref among several pushed', () => {
    const out = 'To x.git\n   2cab0a4..9f1e3b2  main -> main\n + 1111111...2222222 feature -> feature (forced update)'
    expect(one('git push --force --all origin', out)).toMatchObject({ label: 'Force push', from: 'feature', tone: 'danger' })
  })

  it('marks a step run in another folder', () => {
    expect(one('cd ../other && git commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBe(true)
    expect(one('git -C ../other commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBe(true)
    expect(one('git --git-dir=/o/.git --work-tree=/o commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBe(true)
    expect(one('git commit -m x', '[main abc1234] x\n 1 file changed, 1 insertion(+)').elsewhere).toBeUndefined()
  })

  it('falls back when the output is not understood', () => {
    expect(gitActivity('git commit -m x', 'something new', 'completed')).toBeNull()
    expect(gitActivity('git push', 'something new', 'completed')).toBeNull()
  })
})

describe('errorLine', () => {
  it('prefers git’s error over its hints', () => {
    expect(errorLine('hint: a\nerror: Your local changes would be overwritten by checkout:\n\ta.txt\nAborting')).toBe('Your local changes would be overwritten by checkout:')
    expect(errorLine('hint: only hints\nsomething plain')).toBe('something plain')
  })
})
