import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

private func note(_ id: String, at: String, read: String? = nil, session: String? = nil) -> InboxNote {
    InboxNote(id: id, sessionId: session, kind: .info, body: "Body \(id)", createdAt: at, readAt: read)
}

func question(_ id: String, state: QuestionState = .open, asked: String = "2026-12-18T10:00:00Z", session: String = "agent",
              parts: [QuestionPart]? = nil, freeText: Bool = true, delegate: QuestionDelegate? = nil,
              resolution: QuestionResolution? = nil) -> Question {
    Question(id: id, sessionId: session, key: id, revision: 2, state: state, title: "Question \(id)",
             options: parts == nil ? [QuestionOption(id: "a", label: "A"), QuestionOption(id: "b", label: "B")] : [],
             recommended: parts == nil ? "a" : nil, freeText: freeText, questions: parts, askedAt: asked, updatedAt: asked,
             delegate: delegate, resolution: resolution)
}

@MainActor
struct InboxTests {
    let now = Timestamp.parse("2026-12-18T12:00:00Z")!

    @Test func readNotesLeaveAfterSevenDays() {
        #expect(Inbox.visible(note("a", at: "2026-12-01T00:00:00Z"), now: now))
        #expect(Inbox.visible(note("b", at: "2026-12-01T00:00:00Z", read: "2026-12-12T12:00:01Z"), now: now))
        #expect(!Inbox.visible(note("c", at: "2026-12-01T00:00:00Z", read: "2026-12-11T12:00:00Z"), now: now))
    }

    @Test func itemsAreNewestFirstAndUnreadCanBeAlone() {
        let entries = [
            InboxEntry(hostId: "a", machine: "studio", note: note("1", at: "2026-12-18T09:00:00Z", read: "2026-12-18T10:00:00Z")),
            InboxEntry(hostId: "b", machine: "laptop", note: note("2", at: "2026-12-18T11:00:00Z")),
            InboxEntry(hostId: "a", machine: "studio", note: note("3", at: "2026-12-18T10:00:00Z")),
        ]
        #expect(Inbox.items(entries, now: now).map(\.note.id) == ["2", "3", "1"])
        #expect(Inbox.items(entries, unreadOnly: true, now: now).map(\.note.id) == ["2", "3"])
        #expect(Inbox.unreadCount(entries, now: now) == 2)
    }

    @Test func previewDropsMarkdown() {
        #expect(Inbox.preview("# Done\n\nSee [the PR](https://x) and `main`.\n```\ncode\n```\n![img](a.png)") == "Done See the PR and main.")
        #expect(Inbox.preview(String(repeating: "a", count: 300)).count == 200)
    }

    @Test func replyQuotesTheNote() {
        #expect(Inbox.reply(note: "Ready to merge?\r\n\nCI passed", reply: " Yes ") == "> Ready to merge?\n>\n> CI passed\n\nYes")
        #expect(Inbox.reply(note: "  ", reply: "Yes") == "Yes")
    }

    @Test func onlyIdleWorkersAreUnread() throws {
        var s = session("s", status: "idle", updated: "2026-12-18T10:00:00Z")
        s.unread = true
        #expect(s.unreadWorker)
        s.status = "running"
        #expect(!s.unreadWorker)
        s.status = "idle"
        s.archivedAt = "2026-12-18T11:00:00Z"
        #expect(!s.unreadWorker)
    }

    @Test func anUnreadIdleWorkerSaysUnreadAndRanksAfterPinsAndReminders() throws {
        var s = session("s", status: "idle", updated: "2026-12-18T10:00:00Z")
        s.unread = true
        #expect(SessionDisplayState(s, unread: true).label == "Unread")
        #expect(SessionDisplayState(s, unread: true).tone == .info)
        #expect(SessionDisplayState(s).label == "Idle")

        let row = { (id: String, unread: Bool) -> ActivityRow in
            var s = session(id, status: "idle", updated: "2026-12-18T10:00:00Z")
            s.unread = unread
            return ActivityRow(hostId: "a", machine: "m", stale: false, session: s, title: id, folder: "~")
        }
        let marks = SessionMarks(defaults: UserDefaults(suiteName: UUID().uuidString)!)
        let rows = [row("read", false), row("unread", true)]
        #expect(marks.ranked(rows).map(\.title) == ["read", "unread"])
        #expect(marks.ranked(rows, unread: true).map(\.title) == ["unread", "read"])
    }

    @Test func storeFollowsEachMachinesNotes() async {
        let a = FakeMachine(hostId: "a", sessions: [])
        a.capabilities.append("inbox.watch")
        a.notes = [note("1", at: "2026-12-18T09:00:00Z")]
        let b = FakeMachine(hostId: "b", sessions: [])
        b.notes = [note("ignored", at: "2026-12-18T09:00:00Z")]
        let store = ActivityStore(backend: FakeBackend([a, b]))
        await store.load()
        await until { store.notes.count == 1 }
        #expect(store.notes.first?.machine == "studio-a")
        #expect(store.hosts.first { $0.hostId == "a" }?.inbox == true)
        #expect(store.hosts.first { $0.hostId == "b" }?.inbox == false)

        a.push("inbox.events", InboxEventsParams(sub: "i-a", events: [
            InboxEvent(type: .noteAdded, id: "2", note: note("2", at: "2026-12-18T10:00:00Z")),
            InboxEvent(type: .noteRemoved, id: "1"),
        ]))
        await until { store.notes.map(\.note.id) == ["2"] }
        #expect(store.notes.map(\.note.id) == ["2"])
    }

    @Test func questionsLeadAllAndTheirAlertNoteIsHidden() {
        let notes = [
            InboxEntry(hostId: "a", machine: "studio", note: note("n1", at: "2026-12-18T11:00:00Z")),
            InboxEntry(hostId: "a", machine: "studio", note: InboxNote(id: "alert", kind: .steer, body: "Asked", questionId: "q1",
                                                                         createdAt: "2026-12-18T11:30:00Z")),
        ]
        let questions = [
            InboxQuestionEntry(hostId: "a", machine: "studio", question: question("q1", asked: "2026-12-18T09:00:00Z")),
            InboxQuestionEntry(hostId: "a", machine: "studio", question: question("q2", state: .snoozed)),
            InboxQuestionEntry(hostId: "a", machine: "studio", question: question("q3", state: .answered)),
            InboxQuestionEntry(hostId: "b", machine: "laptop", question: question("q4", asked: "2026-12-18T10:30:00Z")),
        ]
        let ids = { (f: InboxFilter) in Inbox.list(notes: notes, questions: questions, filter: f, now: now).map(\.id) }
        #expect(ids(.all) == ["question:b\nq4", "question:a\nq1", "note:a\nn1"])
        #expect(ids(.questions) == ["question:b\nq4", "question:a\nq1", "question:a\nq2", "question:a\nq3"])
        #expect(ids(.unread) == ["note:a\nn1"])
        let waiting = Inbox.waiting(notes: notes, questions: questions, now: now)
        #expect(waiting.questions == 2 && waiting.unread == 1)
        #expect(Inbox.badge(100) == "99+")
    }

    @Test func aSingleQuestionTakesAnOptionOrWordsAndACardNeedsEveryPart() {
        let one = question("q").parts
        #expect(Question.answer(one, picked: [:], typed: [:], note: "  ") == nil)
        #expect(Question.answer(one, picked: ["": "a"], typed: [:], note: "") == InboxAnswer(option: "a"))
        #expect(Question.answer(one, picked: [:], typed: [:], note: "Neither") == InboxAnswer(text: "Neither"))
        #expect(Question.answer(question("q", freeText: false).parts, picked: [:], typed: [:], note: "Neither") == nil)

        let card = question("c", parts: [
            QuestionPart(id: "when", header: "When", text: "When?", options: [QuestionOption(id: "now", label: "Now")]),
            QuestionPart(id: "how", header: "How", text: "How?", options: [QuestionOption(id: "fast", label: "Fast")], freeText: false),
        ]).parts
        #expect(Question.answer(card, picked: ["how": "fast"], typed: [:], note: "") == nil)
        let answer = Question.answer(card, picked: ["how": "fast"], typed: ["when": "Later"], note: "ok")
        #expect(answer == InboxAnswer(answers: [.init(id: "when", text: "Later"), .init(id: "how", option: "fast")], text: "ok"))
        #expect(answer?.args["answers"] == .array([.object(["id": "when", "text": "Later"]), .object(["id": "how", "option": "fast"])]))
    }

    @Test func statusNamesWhoHasTheQuestion() {
        #expect(question("q").status.label == "Open")
        #expect(question("q", delegate: QuestionDelegate(hostId: "h", sessionId: "s", name: "Reviewer", at: "x")).status.label == "With Reviewer")
        let byDelegate = QuestionResolution(by: "delegate", via: "Reviewer", at: "x")
        #expect(question("q", state: .answered, resolution: byDelegate).status.label == "Answered by Reviewer")
        #expect(question("q", state: .answered, resolution: byDelegate).outcome == "Reviewer, for you answered")
        #expect(question("q", state: .superseded).status.label == "Replaced")
        #expect(QuestionEvent(seq: 1, at: "x", type: "handed_over", actorKind: "user", actorName: "iPhone", detail: "to Reviewer").label == "Handed to Reviewer")
        #expect(QuestionEvent(seq: 1, at: "x", type: "handed_over", actorKind: "user", actorName: "iPhone").actor == "you, on iPhone")
    }

    @Test func storeFollowsEachMachinesQuestions() async {
        let a = FakeMachine(hostId: "a", sessions: [])
        a.capabilities += ["inbox.watch", "questions.answer", "questions.snooze"]
        a.questions = [question("q1")]
        let store = ActivityStore(backend: FakeBackend([a]))
        await store.load()
        await until { store.questions.count == 1 }
        let host = store.hosts.first
        #expect(host?.answerQuestions == true && host?.snoozeQuestions == true && host?.delegateQuestions == false)

        a.push("inbox.events", InboxEventsParams(sub: "i-a", events: [
            InboxEvent(type: .questionAdded, id: "q2", question: question("q2")),
            InboxEvent(type: .questionRemoved, id: "q1"),
        ]))
        await until { store.questions.map(\.question.id) == ["q2"] }
        #expect(store.questions.map(\.question.id) == ["q2"])
    }

    @Test func aQuestionAskCallReadsAsTheQuestionItFiled() {
        let input: JSONValue = ["title": "Switch tonight?", "recommended": "a", "askAgainAfter": "2026-12-20T09:00:00Z",
                                "options": [["id": "a", "label": "Switch"], ["id": "b", "label": "Wait"]]]
        let item = SessionItem(id: "i", sessionId: "s", turnId: "t", ordinal: 1, type: "tool", status: ItemStatus(rawValue: "completed"),
                               startedAt: "2026-12-18T10:00:00Z", body: ["name": "mcp__outpost-local__question_ask", "input": input])
        let asked = AskedQuestion.read(item)
        #expect(asked?.label == "Asked you" && asked?.title == "Switch tonight?")
        #expect(asked?.detail.hasPrefix("2 options · recommended Switch · asks again on ") == true)
        let other = SessionItem(id: "j", sessionId: "s", turnId: "t", ordinal: 2, type: "tool", status: ItemStatus(rawValue: "completed"),
                                startedAt: "2026-12-18T10:00:00Z", body: ["name": "question_read"])
        #expect(AskedQuestion.read(other) == nil)
    }

    @Test func anAnswerMessageSaysWhoClosedItAndWhatTheAgentReceived() {
        let body: JSONValue = ["text": "<outpost-answer question=\"q\">\nChose Switch.\n</outpost-answer>",
                               "origin": ["kind": "question", "title": "Switch?", "outcome": "answered", "by": "delegate", "via": "Reviewer",
                                          "answers": [["header": "", "question": "When?", "text": "Later"]]]]
        let outcome = QuestionOutcome.read(body)
        #expect(outcome?.verb == "Answer, for you" && outcome?.via == "Reviewer")
        #expect(outcome?.received == "Chose Switch.")
        #expect(outcome?.parts == [.init(header: "When?", answer: "Later", chosen: false)])
        #expect(QuestionOutcome.read(["text": "hello"]) == nil)
    }
}
