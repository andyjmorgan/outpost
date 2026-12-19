import Foundation
import OutpostTransport

/// Commands on one session. Each keeps its id until the machine answers, so resending after a dropped
/// connection is the same command, never a second one.
public struct SessionCommands: Sendable {
    public let sessionId: String
    let connection: @Sendable () async throws -> HostConnection

    public init(sessionId: String, connection: @escaping @Sendable () async throws -> HostConnection) {
        self.sessionId = sessionId
        self.connection = connection
    }

    public enum Delivery: String, Sendable { case steer, queue }

    /// A message: a new turn when idle, else steered or queued per `delivery`.
    public func send(_ text: String, messageId: String = SessionCommands.mint("msg"), images: [String] = [],
                     delivery: Delivery = .steer, commandId: String = UUID().uuidString.lowercased()) async throws -> Int {
        try await run("turn.send", id: commandId, [
            "messageId": .string(messageId), "text": .string(text),
            "images": .array(images.map(JSONValue.string)), "delivery": .string(delivery.rawValue),
        ])
    }

    public func reload(commandId: String) async throws -> Int {
        try await run("session.reload", id: commandId, timeout: .seconds(300), [:])
    }

    public func interrupt() async throws -> Int {
        try await run("turn.interrupt", [:])
    }

    /// `answers` goes with `accept` whenever the request has questions, form elicitations included
    /// (the web leaves them out for Codex forms).
    public func answer(_ request: SessionRequest, decision: String, answers: [String: [String]]? = nil,
                       feedback: String? = nil) async throws -> Int {
        var args: [String: JSONValue] = ["requestId": .string(request.id), "decision": .string(decision)]
        if let feedback { args["feedback"] = .string(feedback) }
        if decision == "accept", !request.questions.isEmpty, let answers {
            args["answers"] = .object(answers.mapValues { .array($0.map(JSONValue.string)) })
        }
        return try await run("request.answer", args)
    }

    /// Answers a question this session filed, at the revision the person read.
    public func answerQuestion(_ question: Question, _ answer: InboxAnswer) async throws -> Int {
        try await run("question.answer", answer.args.merging([
            "questionId": .string(question.id), "revision": .number(Double(question.revision)),
        ]) { $1 })
    }

    /// Puts an open question aside until then, or with nil brings a snoozed one back now.
    public func snoozeQuestion(_ id: String, until: Date?) async throws -> Int {
        var args: [String: JSONValue] = ["questionId": .string(id)]
        if let until { args["until"] = .string(Schedules.isoString(until)) }
        return try await run("question.snooze", args)
    }

    /// Hands an open question to another named agent, or with nil takes it back.
    public func delegateQuestion(_ id: String, to: QuestionDelegates.Agent?) async throws -> Int {
        var args: [String: JSONValue] = ["questionId": .string(id)]
        if let to {
            args["to"] = .object(["hostId": .string(to.hostId), "sessionId": .string(to.sessionId), "name": .string(to.name)])
        }
        return try await run("question.delegate", args)
    }

    /// Closes a question unanswered. The agent is told to stop waiting for it.
    public func dropQuestion(_ id: String) async throws -> Int {
        try await run("question.drop", ["questionId": .string(id)])
    }

    public func archive(_ archived: Bool) async throws -> Int {
        try await run("session.archive", ["archived": .bool(archived)])
    }

    public func stopTask(_ taskId: String) async throws -> Int {
        try await run("task.stop", ["taskId": .string(taskId)])
    }

    public func delete() async throws -> Int {
        try await run("session.delete", [:])
    }

    /// The new session's id is minted here so a retried fork cannot make two. Without `fromItemId`, from the conversation as it stands.
    public func fork(newSessionId: String, fromItemId: String?, title: String) async throws -> Int {
        var args: [String: JSONValue] = ["sessionId": .string(newSessionId), "title": .string(title)]
        if let fromItemId { args["fromItemId"] = .string(fromItemId) }
        return try await run("session.fork", args)
    }

    /// Sets or moves the owner's reminder, or with nil clears it, including one that has gone off.
    public func remind(at: Date?) async throws -> Int {
        try await run("session.remind", at.map { ["at": .string(Schedules.isoString($0))] } ?? [:])
    }

    /// Any of `model`, `effort`, `mode`, `plan`; holds from the next turn.
    public func configure(_ args: [String: JSONValue]) async throws -> Int {
        try await run("session.configure", args)
    }

    public func worktreeCancel(attempt: String) async throws -> Int {
        try await run("worktree.cancel", ["attempt": .string(attempt)])
    }

    /// `text` is the edited first prompt, left out when the draft never loaded.
    public func worktreeRetry(attempt: String, branch: String, from: String, text: String?) async throws -> Int {
        var args: [String: JSONValue] = ["attempt": .string(attempt), "branch": .string(branch), "from": .string(from)]
        if let text { args["text"] = .string(text) }
        return try await run("worktree.retry", args)
    }

    public func rename(_ title: String) async throws -> Int {
        try await run("session.rename", ["title": .string(title)])
    }

    public func sendNow(_ messageId: String) async throws -> Int {
        try await run("message.send_now", ["messageId": .string(messageId)])
    }

    public func remove(_ messageId: String) async throws -> Int {
        try await run("message.remove", ["messageId": .string(messageId)])
    }

    /// Resends with the same id across a dropped channel, up to three times; a refusal from the machine is final.
    func run(_ op: String, id: String = UUID().uuidString.lowercased(), timeout: Duration = .seconds(30), _ args: [String: JSONValue]) async throws -> Int {
        let command = Command(id: id, sessionId: sessionId, op: op, args: .object(args))
        var lastError: Error = ChannelClosed(.known(.closed))
        for _ in 0..<3 {
            do {
                let conn = try await connection()
                return try await conn.call(HostMethods.command, command, timeout: timeout).seq
            } catch let error as ChannelClosed {
                lastError = error
                if error.reason.isFinal { throw error }
            } catch is CallTimedOut {
                lastError = CallTimedOut(method: "command")
            }
        }
        throw lastError
    }

    public static func mint(_ prefix: String) -> String {
        "\(prefix)_\(UUID().uuidString.lowercased())"
    }
}

/// What a question's answer is: picked labels then typed text when multi; else the typed text if any, or the pick.
public enum QuestionAnswer {
    public static func values(_ question: SessionQuestion, picked: [String], typed: String) -> [String] {
        let text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        if question.multi { return picked + (text.isEmpty ? [] : [text]) }
        if !text.isEmpty { return [text] }
        return picked.first.map { [$0] } ?? []
    }

    /// Accept is enabled only when every question that needs an answer has one.
    public static func complete(_ questions: [SessionQuestion], _ answers: [String: [String]]) -> Bool {
        questions.allSatisfy { $0.optional == true || !(answers[$0.id] ?? []).isEmpty }
    }
}
