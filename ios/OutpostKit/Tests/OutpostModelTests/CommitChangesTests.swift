import Testing
@testable import OutpostModel
import OutpostWire

@Suite struct CommitChangesTests {
    static let diff = [
        "diff --git a/plain.txt b/plain.txt",
        "index 1..2 100644",
        "--- a/plain.txt",
        "+++ b/plain.txt",
        "@@ -1 +1 @@",
        "-a",
        "+b",
        #"diff --git "a/caf\303\251.txt" "b/caf\303\251.txt""#,
        "new file mode 100644",
        "--- /dev/null",
        #"+++ "b/caf\303\251.txt""#,
        "@@ -0,0 +1 @@",
        "+x",
        "diff --git a/with space.txt b/with space.txt",
        "--- a/with space.txt\t",
        "+++ b/with space.txt\t",
        "@@ -1 +1 @@",
        "-y",
        "+z",
        "diff --git a/both.sh b/both.sh",
        "old mode 100644",
        "new mode 100755",
        "index 1..2",
        "--- a/both.sh",
        "+++ b/both.sh",
        "@@ -1 +1 @@",
        "-a",
        "+b",
        "diff --git a/run.sh b/run.sh",
        "old mode 100644",
        "new mode 100755",
        "diff --git a/old.txt b/new.txt",
        "similarity index 100%",
        "rename from old.txt",
        "rename to new.txt",
        "diff --git a/gone.txt b/gone.txt",
        "deleted file mode 100644",
        "--- a/gone.txt",
        "+++ /dev/null",
        "@@ -1 +0,0 @@",
        "-bye",
    ].joined(separator: "\n")

    @Test func findsEachFileByItsPathQuotedOrNot() {
        let parts = CommitDiff.split(Self.diff)
        #expect(Set(parts.keys) == ["plain.txt", "café.txt", "with space.txt", "both.sh", "run.sh", "new.txt", "gone.txt"])
        #expect(parts["café.txt"]?.kind == .added)
        #expect(parts["café.txt"]?.text == "new file mode 100644\n@@ -0,0 +1 @@\n+x")
        #expect(parts["both.sh"]?.text == "old mode 100644\nnew mode 100755\n@@ -1 +1 @@\n-a\n+b")
        #expect(parts["with space.txt"]?.text == "@@ -1 +1 @@\n-y\n+z")
        #expect(parts["run.sh"]?.kind == .modified)
        #expect(parts["run.sh"]?.text == "old mode 100644\nnew mode 100755")
        #expect(parts["new.txt"]?.kind == .renamed)
        #expect(parts["new.txt"]?.text == "similarity index 100%\nrename from old.txt\nrename to new.txt")
        #expect(parts["gone.txt"]?.kind == .deleted)
    }

    @Test func readsTheFilesInTheStatOrderWithKindsFromTheDiff() {
        let result = GitDiffResult(isRepo: true, diff: Self.diff + "\n", files: [
            GitDiffStat(path: "plain.txt", additions: 1, deletions: 1),
            GitDiffStat(path: "café.txt", additions: 1, deletions: 0),
            GitDiffStat(path: "new.txt", oldPath: "old.txt", additions: 0, deletions: 0),
            GitDiffStat(path: "gone.txt", additions: 0, deletions: 1),
        ])
        let commit = CommitChanges(result)
        #expect(commit.files.map(\.path) == ["plain.txt", "café.txt", "new.txt", "gone.txt"])
        #expect(commit.files.map(\.kind) == [.modified, .added, .renamed, .deleted])
        #expect(commit.additions == 2 && commit.deletions == 2)
        #expect(commit.known(commit.files[3]) == "deleted file mode 100644\n@@ -1 +0,0 @@\n-bye")
    }

    @Test func readsEachFileAloneWhenTheCommitWasTooLong() {
        let result = GitDiffResult(isRepo: true, diff: "diff --git a/a b/a\n@@ -1 +1 @@\n-a", truncated: true, files: [
            GitDiffStat(path: "a", additions: 1, deletions: 1),
            GitDiffStat(path: "b", oldPath: "c", additions: 0, deletions: 0),
        ])
        let commit = CommitChanges(result)
        #expect(commit.diffs == nil)
        #expect(commit.known(commit.files[0]) == nil)
        #expect(commit.known(commit.files[1]) == "Renamed from c. The commit is too long to show what changed in it.")
        #expect(CommitDiff.file(GitDiffResult(isRepo: true, diff: "diff --git a/a b/a\nindex 1..2\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-a\n", truncated: true))
            == "@@ -1 +1 @@\n-a\n… the rest is too long to show")
    }
}
