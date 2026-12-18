import OutpostWire
import Testing
@testable import OutpostModel

private func item(_ type: String, _ body: JSONValue = [:], status: String = "completed") -> SessionItem {
    SessionItem(id: "i", sessionId: "s", turnId: "t", ordinal: 0, type: type, status: ItemStatus(rawValue: status),
                startedAt: "2026-12-01T00:00:00Z", body: body)
}

private func command(_ c: String) -> SessionItem { item("command", ["command": .string(c)]) }

@Suite struct ToolIconsTests {
    @Test func findsTheProgramPastTheSceneSetting() {
        #expect(ToolIcons.program("python3 -m pytest") == "python3")
        #expect(ToolIcons.program("cd web && npm run build") == "npm")
        #expect(ToolIcons.program("FOO=1 sudo timeout 30 /usr/bin/git status") == "git")
        #expect(ToolIcons.program("export X=1; gh pr list") == "gh")
        #expect(ToolIcons.program("") == "")
        #expect(ToolIcons.program("cd \"my dir\" && python x") == "python")
        #expect(ToolIcons.program("echo \"a && python x\"") == "echo")
    }

    @Test func drawsACommandByItsProgramAndATerminalForTheRest() {
        let commands = ["python3.12 x.py", "uv run t", "git diff", "gh pr view", "rg -n foo | head", "kubectl get pods", "cat x",
                        "find . -name y", "until gh pr checks 35; do sleep 5; done", "timeout 900 codex review --base main",
                        "claude -p hi", "make", "npm test", "curl -s x", "go test ./...", "pip3 install x"]
        #expect(commands.map { ToolIcons.key(command($0)) } == [
            "python", "python", "git", "github", "text-search", "container", "read", "find", "wait", "codex", "claude",
            "terminal", "package", "globe", "go", "python",
        ])
    }

    @Test func usesAToolServersOwnIconOnlyWhenTheHostHandedItOver() {
        let tool = { (icon: JSONValue) in item("tool", ["name": "mcp__obsidian__list", "server": "obsidian", "icon": icon]) }
        #expect(ToolIcons.key(tool("data:image/svg+xml;base64,PHN2Zy8+")) == "mcp:obsidian")
        #expect(ToolIcons.key(tool("https://example.com/icon.svg")) == "tool")
        #expect(ToolIcons.key(item("tool", ["name": "Read", "server": nil])) == "read")
        #expect(ToolIcons.key(item("tool", ["name": "Grep"])) == "text-search")
        #expect(ToolIcons.key(item("tool", ["name": "Glob"])) == "find")
        #expect(ToolIcons.key(item("tool", ["name": "WebFetch"])) == "globe")
        #expect(ToolIcons.key(item("reasoning")) == nil)
        #expect(ToolIcons.key(item("file_change")) == "file_change")
        #expect(ToolIcons.key(item("web_search")) == "globe")
    }

    @Test func drawsGroksToolsByTheLabelItGivesThem() {
        let keys = ["Read", "Search", "List Files", "read_file", "grep", "glob", "Generate Image"]
            .map { ToolIcons.key(item("tool", ["name": .string($0), "server": nil])) }
        #expect(keys == ["read", "text-search", "find", "read", "text-search", "find", "tool"])
    }

    @Test func learnsAServersIconFromItsOtherSteps() {
        let first = item("tool", ["name": "mcp__github__list", "server": "github"])
        let later = item("tool", ["name": "mcp__github__get", "server": "github", "icon": "data:image/png;base64,AAAA"])
        let icons = ToolIcons.serverIcons([first, later])
        #expect(icons == ["github": ServerIcon(light: "data:image/png;base64,AAAA")])
        #expect(ToolIcons.picture(first, serverIcons: icons)?.light == "data:image/png;base64,AAAA")
        #expect(ToolIcons.key(first, serverIcons: icons) == "mcp:github")
    }

    @Test func keepsAServersDarkIcon() {
        let step = item("tool", ["server": "outpost", "icon": "data:image/svg+xml;base64,TA==", "iconDark": "data:image/svg+xml;base64,RA=="])
        let icon = ToolIcons.picture(step)
        #expect(icon?.uri(dark: true) == "data:image/svg+xml;base64,RA==")
        #expect(icon?.uri(dark: false) == "data:image/svg+xml;base64,TA==")
        #expect(ServerIcon(light: "data:image/png;base64,AAAA").uri(dark: true) == "data:image/png;base64,AAAA")
    }
}

@Suite struct RankToolsTests {
    private let keyOf = { (i: SessionItem) -> String? in ["command", "file_change", "web_search", "tool"].contains(i.type) ? i.type : nil }

    @Test func ordersToolsByUseMostUsedFirstAndKeepsThree() {
        let items = ["tool", "command", "command", "file_change", "web_search", "web_search", "web_search"].map { item($0) }
        #expect(rankTools(items, keyOf: keyOf).map { [$0.key, String($0.count)] } == [["web_search", "3"], ["command", "2"], ["tool", "1"]])
    }

    @Test func breaksATieInFavourOfTheToolUsedFirst() {
        let items = ["file_change", "command", "command", "file_change"].map { item($0) }
        #expect(rankTools(items, keyOf: keyOf).map(\.key) == ["file_change", "command"])
    }

    @Test func ignoresThinkingPlansAndApprovals() {
        #expect(rankTools(["reasoning", "plan", "request"].map { item($0) }, keyOf: keyOf).isEmpty)
    }

    @Test func rankingKeepsAsManyToolsAsAsked() {
        let items = ["a", "b", "c", "d", "e", "f"].map { item("command", ["command": .string($0)]) }
        #expect(rankTools(items, keyOf: { $0.body["command"]?.stringValue }).count == 3)
        #expect(rankTools(items, limit: 5, keyOf: { $0.body["command"]?.stringValue }).count == 5)
    }

    @Test func latestStepIsTheNewestCommandToolOrSearch() {
        #expect(StepText.latest([item("command", ["command": "go build ./...\necho done"]), item("reasoning")]) == "go build ./...")
        #expect(StepText.latest([item("tool", ["name": "Read", "input": ["file_path": "a/b.go"]])]) == "Read a/b.go")
        #expect(StepText.latest([item("web_search", ["query": "swift actors"])]) == "swift actors")
        #expect(StepText.latest([item("reasoning"), item("plan")]) == nil)
    }

    @Test func ranksUpToFifteenToolsForAWideRun() {
        let items = (0..<17).flatMap { n in Array(repeating: item("tool", ["name": .string("t\(n)")]), count: 17 - n) }
        let ranked = rankTools(items, limit: 15, keyOf: { $0.body["name"]?.stringValue })
        #expect(ranked.count == 15)
        #expect(ranked.first?.key == "t0" && ranked.first?.count == 17)
        #expect(ranked.last?.key == "t14")
    }
}

@Suite struct TerminalTextTests {
    @Test func stripsColourAndTitleSequences() {
        #expect(TerminalText.clean("\u{1B}[1;31mFAIL\u{1B}[0m ok") == "FAIL ok")
        #expect(TerminalText.clean("\u{1B}]0;title\u{07}after") == "after")
        #expect(TerminalText.clean("\u{1B}]8;;https://x\u{1B}\\link\u{1B}]8;;\u{1B}\\") == "link")
        #expect(TerminalText.clean("\u{1B}(Bplain") == "plain")
    }

    @Test func appliesCarriageReturnsLikeATerminal() {
        #expect(TerminalText.clean("10%\r50%\r100%\ndone") == "100%\ndone")
        #expect(TerminalText.clean("abcdef\rXY") == "XYcdef")
        #expect(TerminalText.clean("line one\r\nline two") == "line one\nline two")
    }

    @Test func leavesPlainTextAlone() {
        #expect(TerminalText.clean("ok  \tpkg\t0.4s") == "ok  \tpkg\t0.4s")
    }
}

@Suite struct StepTextTests {
    @Test func readsTheFirstLine() {
        #expect(StepText.firstLine("\n  go test\n./...") == "go test")
        #expect(StepText.firstLine("") == "")
    }

    @Test func writesTheExitLine() {
        #expect(StepText.exitLine(exitCode: 0, truncated: false) == nil)
        #expect(StepText.exitLine(exitCode: nil, truncated: false) == nil)
        #expect(StepText.exitLine(exitCode: 1, truncated: false) == "Exit code 1")
        #expect(StepText.exitLine(exitCode: nil, truncated: true) == "Only the end of the output is kept.")
        #expect(StepText.exitLine(exitCode: 2, truncated: true) == "Exit code 2 · Only the end of the output is kept.")
    }

    @Test func writesTokenCounts() {
        #expect(StepText.tokens(812) == "812")
        #expect(StepText.tokens(1000) == "1.0k")
        #expect(StepText.tokens(1192) == "1.2k")
        #expect(StepText.tokens(27445) == "27.4k")
        #expect(StepText.tokens(167000) == "167k")
        #expect(StepText.compactionSizes(before: 27445, after: 1192) == "· 27.4k → 1.2k tokens")
        #expect(StepText.compactionSizes(before: 27445, after: nil) == nil)
        #expect(StepText.compactionSizes(before: 0, after: 10) == nil)
    }

    @Test func wordsAModelSwitch() {
        #expect(StepText.modelSwitch(["from": "claude-opus-5-5", "fromName": "Opus 5.5", "to": "claude-opus-4-8", "toName": "Opus 4.8", "scope": "session"])
                == "Switched from Opus 5.5 to Opus 4.8 after a flagged message")
        #expect(StepText.modelSwitch(["from": "claude-opus-5-5", "fromName": "Opus 5.5", "to": "claude-opus-4-8", "toName": "Opus 4.8", "scope": "local"])
                == "A background task switched from Opus 5.5 to Opus 4.8 after a flagged message")
        #expect(StepText.modelSwitch(["to": "claude-opus-4-8"]) == "Switched to claude-opus-4-8 after a flagged message")
    }

    @Test func namesATool() {
        #expect(StepText.toolLabel(name: "mcp__github__list_issues", server: "github") == "github · list_issues")
        #expect(StepText.toolLabel(name: "list_issues", server: "github") == "github · list_issues")
        #expect(StepText.toolLabel(name: "Read", server: nil) == "Read")
    }

    @Test func hintsFromTheInputInOrder() {
        #expect(StepText.toolHint(["pattern": "seal", "path": "Sources"]) == "Sources")
        #expect(StepText.toolHint(["file_path": 3, "path": "x"]) == "")
        #expect(StepText.toolHint("text") == "")
        #expect(StepText.toolHint(["owner": "a"]) == "")
    }

    @Test func countsUnknownShapes() {
        #expect(StepText.unknownWhat(where: "notification something/new", count: 8) == "notification something/new, 8 times")
        #expect(StepText.unknownWhat(where: "x", count: 1) == "x")
        #expect(StepText.unknownWhat(where: "x", count: nil) == "x")
    }
}

@Suite struct PrettyJSONTests {
    @Test func printsLikeStringify() {
        #expect(PrettyJSON.print(["b": [1, true, nil], "a": "x/y", "c": [:]]) == """
            {
              "a": "x/y",
              "b": [
                1,
                true,
                null
              ],
              "c": {}
            }
            """)
        #expect(PrettyJSON.print(.number(1.5)) == "1.5")
        #expect(PrettyJSON.print("a\"b\n") == #""a\"b\n""#)
    }

    @Test func reindentsKeepingKeyOrder() {
        #expect(PrettyJSON.reindent(#"{"z":1,"a":[],"m":{"k":"a, b: {c}"}}"#) == """
            {
              "z": 1,
              "a": [],
              "m": {
                "k": "a, b: {c}"
              }
            }
            """)
        #expect(PrettyJSON.reindent("not json …") == nil)
    }
}

@Suite struct PlanStepTests {
    @Test func readsStepsAndCountsTheDoneOnes() {
        let steps = PlanStep.steps(["steps": [["text": "Read", "status": "completed"], ["text": "Port", "status": "in_progress"],
                                              ["text": "Test", "status": "pending"], ["text": "Ship", "status": "odd"]]])
        #expect(steps.map(\.state) == [.done, .inProgress, .toDo, .toDo])
        #expect(PlanStep.summary(steps) == "1 of 4 done")
        #expect(PlanStep.summary(PlanStep.steps([:])) == "0 of 0 done")
    }
}

@Suite struct GoalStepTests {
    @Test func readsTheGoalsOwnStateInTheAgentsWords() {
        func label(_ body: JSONValue) -> String { GoalStep.state(body).label }
        #expect(label(["status": "active", "phase": "executing"]) == "Executing")
        #expect(label(["status": "active", "phase": "executing", "verifying": true]) == "Verifying")
        #expect(label(["status": "active", "phase": "idle"]) == "Active")
        #expect(label(["status": "user_paused", "phase": "idle"]) == "Paused")
        #expect(label(["status": "paused"]) == "Paused")
        #expect(label(["status": "budget_limited"]) == "Budget limited")
        #expect(label(["status": "a_new_word"]) == "A new word")
        #expect(label(["status": "complete"]) == "Complete")
        #expect(GoalStep.state(["status": "complete"]).tone == .success)
        #expect(GoalStep.state(["status": "active"]).tone == .accent)
        #expect(GoalStep.state(["status": "user_paused"]).tone == .muted)
    }

    @Test func listsOnlyWhatWasCounted() {
        let full = GoalStep.rows(["objective": "Ship it", "status": "active", "continuations": 2, "elapsedMs": 512000, "tokensUsed": 184220,
                                  "tokenBudget": 400000, "deliverables": ["done": 2, "total": 4], "rounds": ["worked": 3, "verified": 1]])
        #expect(full.map(\.label) == ["Objective", "Deliverables", "Rounds", "Continuations", "Time", "Tokens"])
        #expect(full.map(\.value) == ["Ship it", "2 of 4 done", "3 worked, 1 verified", "2", "8m 32s", "184k of 400k"])
        #expect(GoalStep.rows(["objective": "Ship it", "status": "active", "continuations": 0, "elapsedMs": 0, "tokensUsed": 0]).map(\.label) == ["Objective"])
    }

    @Test func writesTheEnd() {
        let done = GoalStep.end(["end": "complete", "elapsedMs": 2460000, "continuations": 3])
        #expect(done.title == "Goal complete" && done.time == "41m 00s" && done.turns == "3 continuations")
        let cleared = GoalStep.end(["end": "cleared", "elapsedMs": 0, "continuations": 0])
        #expect(cleared.title == "Goal cleared" && cleared.time == nil && cleared.turns == nil)
        #expect(GoalStep.end(["end": "paused", "elapsedMs": 60986, "continuations": 1]).turns == "1 continuation")
        #expect(GoalStep.took(3_900_000) == "1h 05m")
    }
}

@Suite struct FileChangeStepTests {
    @Test func namesOneChangeByItsKindAndCountsLines() {
        let step = FileChangeStep(["changes": [["path": "rpc.go", "kind": "update",
                                                "diff": "--- a/rpc.go\n+++ b/rpc.go\n@@ -1 +1 @@\n-old\n+new\n+more\n"]]])
        #expect(step.label == "Edited")
        #expect(step.summary == "rpc.go  +2 \u{2212}1")
        #expect(step.hasDetail(status: "completed"))
    }

    @Test func namesSeveralChangesByCount() {
        let step = FileChangeStep(["changes": [["path": "a", "kind": "add", "diff": ""], ["path": "b", "kind": "delete", "diff": ""]]])
        #expect(step.label == "Changed")
        #expect(step.summary == "2 files")
        #expect(step.changes.map(\.label) == ["New", "Deleted"])
        #expect(step.hasDetail(status: "running"))
    }

    @Test func opensOnlyWhenThereIsSomethingToShow() {
        let one = FileChangeStep(["changes": [["path": "a", "kind": "move"]]])
        #expect(one.label == "Moved")
        #expect(!one.hasDetail(status: "running"))
        #expect(!one.hasDetail(status: "declined"))
        #expect(one.hasDetail(status: "completed"))
        #expect(!FileChangeStep(["changes": []]).hasDetail(status: "completed"))
        #expect(FileChangeStep(["changes": [["path": "a", "kind": "x"]], "error": "denied"]).hasDetail(status: "failed"))
        #expect(FileChangeStep(["changes": [["path": "a", "kind": "x"]]]).label == "Changed")
    }
}

@Suite struct NoticeToneTests {
    @Test func dangerWinsThenWarning() {
        #expect(NoticeTone.of(["tone": "danger", "level": "warning"]) == .danger)
        #expect(NoticeTone.of(["level": "warning"]) == .warning)
        #expect(NoticeTone.of(["level": "info"]) == .muted)
        #expect(NoticeTone.of(["level": "error"]) == .muted)
    }
}
