#if DEBUG
import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Debug-only: every state an Inbox row can show.
struct InboxGallery: View {
    @Environment(\.op) private var c

    var body: some View {
        List {
            ForEach(Self.cases, id: \.label) { item in
                Section {
                    InboxRow(entry: item.entry, row: item.row, now: .now) {}
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                } header: {
                    GalleryLabel(item.label)
                }
            }
            ForEach(Self.questions, id: \.label) { item in
                Section {
                    InboxQuestionRow(entry: item.entry, row: item.row, now: .now) {}
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                } header: {
                    GalleryLabel(item.label)
                }
            }
            ForEach(Self.cards, id: \.label) { card in
                Section {
                    Group {
                        if card.question.state == .open || card.question.state == .snoozed {
                            QuestionPanel(question: card.question) { _ in false }
                        } else {
                            QuestionOutcomeView(question: card.question, history: card.question.history)
                        }
                    }
                    .padding(.horizontal, OPSpace.gutter)
                    .padding(.bottom, 12)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                } header: {
                    GalleryLabel(card.label)
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(c.background)
        .navigationTitle("Inbox gallery")
        .gallerySearch()
        .navigationBarTitleDisplayMode(.inline)
    }

    struct Case {
        let label: String
        let entry: InboxEntry
        var row: ActivityRow?
    }

    private static func at(_ seconds: TimeInterval) -> String {
        ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(seconds))
    }

    private static func entry(_ title: String?, _ body: String, read: Bool = false, reminder: Bool = false, steer: Bool = false,
                              machine: String = "studio") -> InboxEntry {
        InboxEntry(hostId: "h", machine: machine, note: InboxNote(
            id: title ?? body, sessionId: "s", kind: steer ? .steer : .info, title: title, body: body,
            reason: reminder ? .reminder : nil, createdAt: at(-1800), readAt: read ? at(-60) : nil))
    }

    private static func row(_ title: String, status: String = "idle") -> ActivityRow {
        let json: [String: JSONValue] = [
            "id": "s", "harness": "claude", "cwd": "/Users/me/outpost", "mode": "ask", "plan": .bool(false),
            "status": .string(status), "backgroundTasks": .array([]), "external": .bool(false),
            "createdAt": .string(at(-3600)), "updatedAt": .string(at(-120)),
        ]
        let session = try! JSONValue.object(json).decode(Session.self)
        return ActivityRow(hostId: "h", machine: "studio", stale: false, session: session, title: title, folder: "~/outpost")
    }

    struct QuestionCase {
        let label: String
        let entry: InboxQuestionEntry
        var row: ActivityRow?
    }

    struct Card {
        let label: String
        let question: Question
    }

    private static let pick = [QuestionOption(id: "tonight", label: "Switch tonight", description: "About 2 minutes of reconnects."),
                               QuestionOption(id: "monday", label: "Wait for Monday"),
                               QuestionOption(id: "never", label: "Keep the old pool")]

    private static func question(_ title: String, state: QuestionState = .open, body: String? = nil,
                                 parts: [QuestionPart]? = nil, delegate: QuestionDelegate? = nil,
                                 resolution: QuestionResolution? = nil, history: [QuestionEvent]? = nil) -> Question {
        Question(id: title, sessionId: "s", agentName: "DevOps", key: title, revision: 1, state: state, title: title, body: body,
                 options: parts == nil ? pick : [], recommended: parts == nil ? "tonight" : nil, freeText: true, questions: parts,
                 askedAt: at(-2400), updatedAt: at(-600), closedAt: state == .open || state == .snoozed ? nil : at(-300),
                 askAgainAt: state == .open ? at(86_400) : nil, snoozedUntil: state == .snoozed ? at(3600) : nil,
                 delegate: delegate, resolution: resolution, history: history)
    }

    private static func asked(_ q: Question, machine: String = "studio") -> InboxQuestionEntry {
        InboxQuestionEntry(hostId: "h", machine: machine, question: q)
    }

    private static let parts = [
        QuestionPart(id: "region", header: "Region", text: "Which region goes first?",
                     options: [QuestionOption(id: "eu", label: "Europe"), QuestionOption(id: "us", label: "US East")], recommended: "eu"),
        QuestionPart(id: "when", header: "When", text: "When should it start?",
                     options: [QuestionOption(id: "now", label: "Now"), QuestionOption(id: "later", label: "After the freeze")]),
    ]

    private static let reviewer = QuestionDelegate(hostId: "h", sessionId: "r", name: "Reviewer", at: at(-900))

    static let questions: [QuestionCase] = [
        QuestionCase(label: "question · open", entry: asked(question("Switch the relay pool tonight?",
                     body: "The new pool passed **load tests**. Switching drops every socket once.")), row: row("DevOps")),
        QuestionCase(label: "question · several", entry: asked(question("Rollout plan", parts: parts)), row: row("DevOps")),
        QuestionCase(label: "question · snoozed", entry: asked(question("Rename the repo?", state: .snoozed))),
        QuestionCase(label: "question · handed over", entry: asked(question("Merge the docs PR?", delegate: reviewer)), row: row("DevOps")),
        QuestionCase(label: "question · answered for you", entry: asked(question("Bump the agent?", state: .answered,
                     resolution: QuestionResolution(option: QuestionChoice(id: "tonight", label: "Switch tonight"), by: "delegate", via: "Reviewer", at: at(-300)))),
                     row: row("DevOps")),
        QuestionCase(label: "question · dropped", entry: asked(question("Drop the cache?", state: .dropped,
                     resolution: QuestionResolution(by: "user", at: at(-300)))), row: row("DevOps")),
    ]

    static let cards: [Card] = [
        Card(label: "card · one question", question: question("Switch the relay pool tonight?")),
        Card(label: "card · several", question: question("Rollout plan", parts: parts)),
        Card(label: "card · answered", question: question("Switch the relay pool tonight?", state: .answered,
             resolution: QuestionResolution(option: QuestionChoice(id: "tonight", label: "Switch tonight"), text: "Keep the old pool for a day.",
                                            by: "user", at: at(-300)),
             history: [QuestionEvent(seq: 1, at: at(-2400), type: "filed", actorKind: "agent", actorName: "DevOps"),
                       QuestionEvent(seq: 2, at: at(-1800), type: "snoozed", actorKind: "user", actorName: "iPhone", detail: "until " + at(-1200)),
                       QuestionEvent(seq: 3, at: at(-1200), type: "resumed", actorKind: "host"),
                       QuestionEvent(seq: 4, at: at(-300), type: "answered", actorKind: "user", actorName: "iPhone"),
                       QuestionEvent(seq: 5, at: at(-290), type: "delivered", actorKind: "host")])),
        Card(label: "card · several, answered", question: question("Rollout plan", state: .answered, parts: parts,
             resolution: QuestionResolution(answers: [QuestionPartAnswer(id: "region", option: QuestionChoice(id: "eu", label: "Europe")),
                                                      QuestionPartAnswer(id: "when", text: "After the holidays")], by: "user", at: at(-300)))),
    ]

    static let cases: [Case] = [
        Case(label: "unread note", entry: entry("Shipped: relay memory guard", "What changed: the relay refuses new sockets near its **memory limit**, so a pod is no longer killed."),
             row: row("Relay memory guard")),
        Case(label: "read note", entry: entry("Design: questions in the Inbox", "The design is up as a draft PR. Nothing is built yet.", read: true),
             row: row("Inbox questions")),
        Case(label: "no title", entry: entry(nil, "Agent v0.1.603 is out to every machine."), row: row("DevOps")),
        Case(label: "still working", entry: entry("Halfway there", "Tests pass; now updating the docs."), row: row("Docs sweep", status: "running")),
        Case(label: "reminder", entry: entry(nil, "Check the rollout", reminder: true), row: row("Check the rollout")),
        Case(label: "needs you", entry: entry("Ready to merge?", "CI passed on all three platforms.", steer: true), row: row("Release 1.1")),
        Case(label: "session gone", entry: entry("Cleanup done", "Removed 4 stale worktrees.", read: true)),
        Case(label: "very long text", entry: entry(String(repeating: "A very long note title ", count: 4),
                                                   String(repeating: "A long preview that keeps going. ", count: 12),
                                                   machine: "a-machine-with-a-very-long-name-indeed"), row: row("Long")),
    ]
}
#endif
