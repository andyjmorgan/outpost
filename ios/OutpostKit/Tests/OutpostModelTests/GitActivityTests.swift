import Testing
@testable import OutpostModel

private func read(_ command: String, _ output: String, _ status: String = "completed") -> [GitActivity]? {
    GitActivity.read(command: command, output: output, status: status)
}

private func one(_ command: String, _ output: String, _ status: String = "completed",
                 sourceLocation: SourceLocation = #_sourceLocation) -> GitActivity {
    let all = read(command, output, status)
    #expect(all?.count == 1, sourceLocation: sourceLocation)
    return all?.first ?? GitActivity(op: .commit, label: "missing", tone: .danger)
}

@Suite struct GitSegmentsTests {
    @Test func splitsAChainAndKeepsQuotedTextWhole() {
        #expect(GitActivity.segments(#"cd web && git commit -m "a; b && c" ; git push"#)
            == [["cd", "web"], ["git", "commit", "-m", "a; b && c"], ["git", "push"]])
    }

    @Test func skipsAHeredocBody() {
        let cmd = "git add -A && git commit -m \"$(cat <<'EOF'\nFix it; really\n\nCo-Authored-By: x\nEOF\n)\" && git push"
        #expect(GitActivity.segments(cmd).map { $0[1] } == ["add", "commit", "push"])
    }

    @Test func readsABareHeredocAsStdin() {
        #expect(GitActivity.segments("git commit -F - <<EOF\nline; one\nEOF\ngit push") == [["git", "commit", "-F", "-"], ["git", "push"]])
    }
}

@Suite struct GitActivityTests {
    @Test func leavesAnythingButGitToTheCommandRow() {
        #expect(read("npm test && git commit -m x", "[main abc1234] x") == nil)
        #expect(read("git status", "On branch main") == nil)
        #expect(read("git log --oneline", "abc1234 x") == nil)
        #expect(read("ls", "") == nil)
        #expect(read("git commit -m x", "[main abc1234] x", "interrupted") == nil)
        #expect(read("git commit -m x", "[main abc1234] x", "declined") == nil)
    }

    @Test func readsACommit() {
        #expect(one(#"git add -A && git commit -m "Add n and b""#, "[main 1478878] Add n and b\n 2 files changed, 2 insertions(+)\n create mode 100644 n.txt\n")
            == GitActivity(op: .commit, label: "Commit", tone: .ok, sha: "1478878", subject: "Add n and b", branch: "main",
                           files: 2, additions: 2, deletions: 0))
        let a = one("git commit --amend --no-edit", "[feature/x c0ffee1] Show cards\n Date: Mon Dec 1 10:00:00 2026 +0000\n 4 files changed, 51 insertions(+), 9 deletions(-)\n")
        #expect(a.label == "Amend" && a.sha == "c0ffee1" && a.files == 4 && a.additions == 51 && a.deletions == 9)
        #expect(one("git commit -m first", "[main (root-commit) 432b944] first\n 1 file changed, 1 insertion(+)").branch == "main")
        #expect(one("git commit -m x", "[detached HEAD 432b944] x\n 1 file changed, 1 deletion(-)").branch == nil)
    }

    @Test func readsACommitMadeWithAHeredocMessageThroughBash() {
        let cmd = "/bin/bash -lc 'git commit -m \"$(cat <<EOF\nShip it\nEOF\n)\"'"
        #expect(one(cmd, "[main 9f1e3b2] Ship it\n 1 file changed, 3 insertions(+), 1 deletion(-)").subject == "Ship it")
    }

    @Test func saysWhyACommitFailed() {
        let out = "Exit code 1\nOn branch main\nYour branch is ahead of 'origin/main' by 1 commit.\n  (use \"git push\" to publish your local commits)\n\nnothing to commit, working tree clean"
        let a = one("git commit -m nothing", out, "failed")
        #expect(a.label == "Commit failed" && a.tone == .danger && a.error == "nothing to commit, working tree clean")
    }

    @Test func readsAPush() {
        let a = one("git push", "To ../remote.git\n   432b944..1478878  main -> main\n")
        #expect(a.label == "Push" && a.tone == .ok && a.from == "main" && a.to == "remote" && a.range == "432b944..1478878")
        #expect(one("git push", "To github.com:acme/outpost.git\n   432b944..1478878  main -> main\n").to == "acme/outpost")
        #expect(one("git push", "To https://github.com/acme/outpost\n   432b944..1478878  main -> main\n").to == "acme/outpost")
        let b = one("git push origin f2:main", "To github.com:acme/outpost.git\n   1478878..bfd5161  f2 -> main\n")
        #expect(b.from == "f2" && b.to == "origin/main")
        let c = one("git push -u origin HEAD", "To github.com:acme/outpost.git\n * [new branch]      HEAD -> feature/x\nbranch 'feature/x' set up to track 'origin/feature/x'.")
        #expect(c.from == "feature/x" && c.to == "origin" && c.fresh && c.note == "New branch, tracking origin")
        let d = one("git push", "Everything up-to-date")
        #expect(d.label == "Push" && d.note == "Already up to date")
    }

    @Test func showsAForcedPushAndARejectedOneInDanger() {
        let a = one("git push --force-with-lease", "To github.com:acme/outpost.git\n + 2cab0a4...77ab912 main -> main (forced update)")
        #expect(a.label == "Force push" && a.tone == .danger && a.range == "2cab0a4...77ab912")
        let out = "Exit code 1\nTo ../remote.git\n ! [rejected]        main -> main (non-fast-forward)\nerror: failed to push some refs to '../remote.git'\nhint: Updates were rejected because the tip of your current branch is behind"
        let b = one("git push origin main", out, "failed")
        #expect(b.label == "Push rejected" && b.tone == .danger && b.from == "main" && b.to == "origin"
            && b.error == "! [rejected]        main -> main (non-fast-forward)")
    }

    @Test func readsCommitAndPushTogether() {
        let out = "[main 9f1e3b2] Ship it\n 3 files changed, 42 insertions(+), 7 deletions(-)\nTo github.com:acme/outpost.git\n   2cab0a4..9f1e3b2  main -> main"
        #expect(read(#"git add -A && git commit -m "Ship it" && git push"#, out)?.map(\.label) == ["Commit", "Push"])
        let rejected = "[main 9f1e3b2] Ship it\n 1 file changed, 1 insertion(+)\nTo x.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'x.git'"
        #expect(read(#"git commit -am "Ship it" && git push"#, rejected, "failed")?.map(\.label) == ["Commit", "Push rejected"])
    }

    @Test func readsAPull() {
        let a = one("git pull origin main", "From ../remote\n * branch            main       -> FETCH_HEAD\nAlready up to date.")
        #expect(a.from == "origin/main" && a.note == "Already up to date")
        let ff = "From github.com:acme/outpost\n * branch            main       -> FETCH_HEAD\nUpdating 2cab0a4..9f1e3b2\nFast-forward\n a.txt | 1 +\n 6 files changed, 120 insertions(+), 33 deletions(-)"
        let b = one("git pull", ff)
        #expect(b.label == "Pull" && b.from == "acme/outpost/main" && b.range == "2cab0a4..9f1e3b2" && b.files == 6 && b.additions == 120 && b.deletions == 33)
        let plain = "From github.com:acme/outpost\n   2cab0a4..9f1e3b2  main       -> origin/main\nUpdating 2cab0a4..9f1e3b2\nFast-forward\n 1 file changed, 1 insertion(+)"
        let c = one("git pull", plain)
        #expect(c.from == "origin/main" && c.range == "2cab0a4..9f1e3b2")
        let conflict = "Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nAutomatic merge failed; fix conflicts and then commit the result."
        let d = one("git pull", "Exit code 1\n" + conflict, "failed")
        #expect(d.label == "Pull conflict" && d.tone == .warn && d.conflicts == ["a.txt"])
    }

    @Test func readsASwitch() {
        let a = one("git checkout -b feature/x", "Switched to a new branch 'feature/x'")
        #expect(a.label == "Switch" && a.to == "feature/x" && a.fresh)
        let b = one("git switch main", "Switched to branch 'main'\nYour branch is up to date with 'origin/main'.")
        #expect(b.to == "main" && !b.fresh)
        let c = one("git checkout main", "Already on 'main'")
        #expect(c.to == "main" && c.note == "Already there")
        let d = one("git checkout nope", "Exit code 1\nerror: pathspec 'nope' did not match any file(s) known to git", "failed")
        #expect(d.label == "Switch failed" && d.to == "nope" && d.error == "pathspec 'nope' did not match any file(s) known to git")
        #expect(read("git checkout -- a.txt", "") == nil)
        #expect(read("git checkout a.txt", "Updated 1 path from the index") == nil)
    }

    @Test func readsAMergeAndCallsOutItsConflicts() {
        let a = one("git merge feature/x", "Updating 1478878..b3ce154\nFast-forward\n a.txt | 1 +\n 1 file changed, 1 insertion(+)")
        #expect(a.label == "Merge" && a.from == "feature/x" && a.note == "Fast-forward" && a.files == 1 && a.additions == 1)
        let out = "Exit code 1\nAuto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nCONFLICT (modify/delete): b.txt deleted in HEAD and modified in feature/x.\nAutomatic merge failed; fix conflicts and then commit the result."
        let b = one("git merge feature/x", out, "failed")
        #expect(b.label == "Merge conflict" && b.tone == .warn && b.conflicts == ["a.txt", "b.txt"])
        let c = one("git merge --abort", "")
        #expect(c.label == "Merge" && c.note == "Aborted")
    }

    @Test func readsARebase() {
        let a = one("git rebase origin/main", "Successfully rebased and updated refs/heads/feature/x.")
        #expect(a.label == "Rebase" && a.from == "feature/x" && a.to == "origin/main" && a.joiner == .onto)
        let b = one("git rebase main", "Current branch f2 is up to date.")
        #expect(b.from == "f2" && b.note == "Already up to date")
        let out = "Exit code 1\nRebasing (1/1)Auto-merging a.txt\nCONFLICT (content): Merge conflict in a.txt\nerror: could not apply bfd5161... conflict\nhint: Resolve all conflicts manually"
        let c = one("git rebase main", out, "failed")
        #expect(c.label == "Rebase conflict" && c.tone == .warn && c.to == "main" && c.conflicts == ["a.txt"])
        #expect(read("git rebase -i HEAD~3", "") == nil)
    }

    @Test func readsAStash() {
        let a = one("git stash", "Saved working directory and index state WIP on main: b3ce154 feature work")
        #expect(a.label == "Stash" && a.subject == "WIP on main: b3ce154 feature work")
        #expect(one(#"git stash push -m "my wip""#, "Saved working directory and index state On main: my wip").subject == "On main: my wip")
        let b = one("git stash pop", "On branch main\n\tmodified:   a.txt\nDropped refs/stash@{0} (4b100543652379806a5a2c58da7b0465227fb932)")
        #expect(b.label == "Stash pop" && b.from == "stash@{0}")
        let c = one("git stash drop", "Dropped refs/stash@{0} (c70456c93bea7b1345779ceb5d3371bb7025481c)")
        #expect(c.label == "Stash drop" && c.sha == "c70456c")
        #expect(read("git stash list", "stash@{0}: WIP") == nil)
    }

    @Test func readsATag() {
        let a = one("git tag v0.42.0", "")
        #expect(a.label == "Tag" && a.from == "v0.42.0" && a.fresh)
        let b = one(#"git tag -a v1 -m "Release" 9f1e3b2"#, "")
        #expect(b.from == "v1" && b.sha == "9f1e3b2")
        let c = one("git tag -d v1", "Deleted tag 'v1' (was b3ce154)")
        #expect(c.label == "Tag deleted" && c.from == "v1" && c.sha == "b3ce154")
        let d = one("git tag v1", "Exit code 128\nfatal: tag 'v1' already exists", "failed")
        #expect(d.label == "Tag failed" && d.error == "tag 'v1' already exists")
        #expect(read("git tag", "v1\nv2") == nil)
        #expect(read(#"git tag -l "v*""#, "v1") == nil)
    }

    @Test func saysWhatIsUnderWayFromTheCommandAlone() {
        #expect(read(#"git commit -m "Ship it""#, "", "running") == [GitActivity(op: .commit, label: "Commit", tone: .ok, subject: "Ship it")])
        let a = read("git push origin main", "", "running")?.first
        #expect(a?.label == "Push" && a?.from == "main" && a?.to == "origin")
    }

    @Test func pinsAFailureInAChainOnTheStepGitNames() {
        #expect(read("git tag v1 && git push origin v1", "Exit code 128\nfatal: tag 'v1' already exists", "failed")?.map(\.label) == ["Tag failed"])
        #expect(read("git tag v1 && git push origin v1", "Exit code 1\nTo x.git\n ! [rejected]        v1 -> v1 (already exists)\nerror: failed to push some refs to 'x.git'", "failed") == nil)
        #expect(read("git commit -m x && git fetch", "[main abc1234] x\n 1 file changed, 1 insertion(+)\nExit code 128\nfatal: unable to access 'https://x/': Could not resolve host: x", "failed") == nil)
        #expect(read("git add nope && git commit -m x", "Exit code 128\nfatal: pathspec 'nope' did not match any files", "failed") == nil)
        let a = read("git add -A && git commit -m x", "Exit code 1\nOn branch main\nnothing to commit, working tree clean", "failed")?.first
        #expect(a?.label == "Commit failed" && a?.error == "nothing to commit, working tree clean")
    }

    @Test func fallsBackForTwoStepsOfAKindAndForADryRun() {
        #expect(read("git commit -m A && git commit --allow-empty -m B", "[main aaaaaaa] A\n 1 file changed, 1 insertion(+)\n[main bbbbbbb] B") == nil)
        #expect(read("git push --dry-run origin main", "To x.git\n   432b944..1478878  main -> main") == nil)
        #expect(read("git push -n", "To x.git\n   432b944..1478878  main -> main") == nil)
    }

    @Test func leavesAFetchAndABackgroundStepToTheCommandRow() {
        #expect(read("git fetch origin && git push origin main", "From x\n + 1111111...2222222 main -> origin/main (forced update)\nEverything up-to-date") == nil)
        #expect(read("git tag v1 & npm test", "") == nil)
        #expect(read("git push origin main 2>&1", "To x.git\n   2cab0a4..9f1e3b2  main -> main")?.first?.label == "Push")
    }

    @Test func readsTheCasesAReviewFound() {
        #expect(read("git push -fn origin main", "To x.git\n + 1111111...2222222 main -> main (forced update)") == nil)
        #expect(read("git tag -n1 'v*'", "v1  Release") == nil)
        let a = one("git rebase --onto=newbase oldbase feature", "Successfully rebased and updated refs/heads/feature.")
        #expect(a.from == "feature" && a.to == "newbase")
        let b = one("git push --tags", "To x.git\n * [new tag]         v1 -> v1\nerror: failed to push some refs to 'y.git'", "failed")
        #expect(b.label == "Push failed" && b.tone == .danger && b.error == "failed to push some refs to 'y.git'")
    }

    @Test func readsTheCasesASecondReviewFound() {
        #expect(read("git merge --squash feature", "Updating a1b2c3d..e4f5a6b\nFast-forward\nSquash commit -- not updating HEAD\n 1 file changed, 1 insertion(+)") == nil)
        #expect(read("git tag v1 &", "fatal: tag 'v1' already exists") == nil)
        #expect(read("git tag -ln1 'v*'", "v1  Release") == nil)
        let c = one("git commit -m x", "[main abc1234] Document the '2 files changed' summary\n 5 files changed, 9 insertions(+), 3 deletions(-)")
        #expect(c.files == 5 && c.additions == 9 && c.deletions == 3)
    }

    @Test func readsTheCasesAThirdReviewFound() {
        #expect(read("git constructor", "") == nil)
        #expect(read("git toString", "") == nil)
        #expect(read("git tag 2>&1", "v1\nv2") == nil)
        #expect(one("git push 2>&1", "To x.git\n   2cab0a4..9f1e3b2  main -> main").to == "x")
        #expect(one("git push origin main > /tmp/log 2>&1", "To x.git\n   2cab0a4..9f1e3b2  main -> main").to == "origin")
        #expect(one("git -C../other commit -m x", "[main abc1234] x\n 1 file changed, 1 insertion(+)").elsewhere)
    }

    @Test func readsTheCasesAFourthReviewFound() {
        #expect(read("git rebase --autostash main", "Successfully rebased and updated refs/heads/f.\nApplying autostash resulted in conflicts.\nYour changes are safe in the stash.") == nil)
        #expect(read("git commit -m x && cd /nonexistent", "[main abc1234] x\n 1 file changed, 1 insertion(+)\nExit code 1\n/bin/bash: line 1: cd: /nonexistent: No such file or directory", "failed") == nil)
    }

    @Test func readsTheCasesAFifthReviewFound() {
        #expect(read("git add missing.txt | git commit --allow-empty -m x", "fatal: pathspec 'missing.txt' did not match any files\n[main abc1234] x") == nil)
        #expect(read("git tag # list existing tags", "v1") == nil)
        #expect(read("git commit -m x # done && git tag v1", "[main abc1234] x\n 1 file changed, 1 insertion(+)")?.map(\.label) == ["Commit"])
        #expect(read("git pull --squash origin main", "Updating a1b2c3d..e4f5a6b\nFast-forward\nSquash commit -- not updating HEAD\n 1 file changed, 1 insertion(+)") == nil)
        #expect(one("git commit -m 'fix #12'", "[main abc1234] fix #12\n 1 file changed, 1 insertion(+)").subject == "fix #12")
    }

    @Test func doesNotReadAPushUpToDateAsAMerge() {
        let out = "Everything up-to-date\nUpdating a1b2c3d..e4f5a6b\nFast-forward\n 1 file changed, 1 insertion(+)"
        #expect(read("git push origin main && git merge feature", out)?.map(\.note) == ["Already up to date", "Fast-forward"])
    }

    @Test func seesABackgroundStepPastItsComment() {
        #expect(read("git tag v1 >/tmp/tag.log 2>&1 & # background", "") == nil)
        #expect(read("git tag v1 &\n", "") == nil)
        #expect(read("git tag v1 # mark it", "")?.first?.from == "v1")
    }

    @Test func readsTheCasesASixthReviewFound() {
        let a = one("git push origin HEAD:main", "To x.git\n   2cab0a4..9f1e3b2  HEAD -> main")
        #expect(a.from == "HEAD" && a.to == "origin/main")
        let b = one("git stash apply 4b10054", "On branch main\n\tmodified:   a.txt")
        #expect(b.label == "Stash apply" && b.from == "4b10054")
        #expect(one("git stash apply 1", "On branch main").from == "stash@{1}")
        let out = "Exit code 1\nCONFLICT (content): Merge conflict in src/my file.txt\nCONFLICT (modify/delete): docs/old notes.md deleted in HEAD and modified in feature.\nAutomatic merge failed; fix conflicts and then commit the result."
        #expect(one("git merge feature", out, "failed").conflicts == ["src/my file.txt", "docs/old notes.md"])
    }

    @Test func trustsAPipeOnlyOutOfStagingAndReadsTagMessagesAsMessages() {
        #expect(read("git tag v1 | git push origin v1", "To x.git\n * [new tag]         v1 -> v1") == nil)
        #expect(read("git pull && git push", "Updating 2cab0a4..9f1e3b2\nFast-forward\n 1 file changed\nEverything up-to-date") == nil)
        #expect(one(#"git tag --message "Release v1" v1"#, "").from == "v1")
        #expect(one(#"git tag -am "Release v1" v1"#, "").from == "v1")
        #expect(one("GIT_DIR=/o/.git GIT_WORK_TREE=/o git commit -m x", "[main abc1234] x\n 1 file changed, 1 insertion(+)").elsewhere)
    }

    @Test func trustsOnlyAnAndChain() {
        let out = "[main abc1234] x\n 1 file changed, 1 insertion(+)"
        #expect(read("git commit -m x || git tag v1", out) == nil)
        #expect(read("git commit -m x; git tag v1", out) == nil)
        #expect(read("git commit -m x\ngit tag v1", out) == nil)
        #expect(read("git commit -m x &&\n  git tag v1", out)?.map(\.label) == ["Commit", "Tag"])
        #expect(read("git add -A | git commit -m x", out)?.map(\.label) == ["Commit"])
    }

    @Test func doesNotReadOneStepsLinesAsAnothers() {
        #expect(read("git pull && git merge feature", "Already up to date.\nUpdating a1b2c3d..e4f5a6b\nFast-forward\n 1 file changed, 1 insertion(+)") == nil)
        #expect(read("git pull && git commit -m x", "Updating a1b2c3d..e4f5a6b\nFast-forward\n 3 files changed\n[main abc1234] x\n 1 file changed, 1 insertion(+)") == nil)
    }

    @Test func showsAForcedRefAmongSeveralPushed() {
        let out = "To x.git\n   2cab0a4..9f1e3b2  main -> main\n + 1111111...2222222 feature -> feature (forced update)"
        let a = one("git push --force --all origin", out)
        #expect(a.label == "Force push" && a.from == "feature" && a.tone == .danger)
    }

    @Test func marksAStepRunInAnotherFolder() {
        let out = "[main abc1234] x\n 1 file changed, 1 insertion(+)"
        #expect(one("cd ../other && git commit -m x", out).elsewhere)
        #expect(one("git -C ../other commit -m x", out).elsewhere)
        #expect(one("git --git-dir=/o/.git --work-tree=/o commit -m x", out).elsewhere)
        #expect(!one("git commit -m x", out).elsewhere)
        #expect(one("git commit -m x", out).opensCommit)
        #expect(!one("git -C ../other commit -m x", out).opensCommit)
    }

    @Test func fallsBackWhenTheOutputIsNotUnderstood() {
        #expect(read("git commit -m x", "something new") == nil)
        #expect(read("git push", "something new") == nil)
    }

    @Test func errorLinePrefersGitsErrorOverItsHints() {
        #expect(GitActivity.errorLine("hint: a\nerror: Your local changes would be overwritten by checkout:\n\ta.txt\nAborting") == "Your local changes would be overwritten by checkout:")
        #expect(GitActivity.errorLine("hint: only hints\nsomething plain") == "something plain")
    }
}
