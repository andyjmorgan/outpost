import Foundation
import OutpostTransport

/// A named agent's profile as the editor holds it. A port of web/src/agents/profiles.ts.
public struct AgentProfileForm: Equatable, Sendable {
    public var name: String
    public var job: String
    public var machine: String
    public var harness: String
    public var model: String
    public var mode: String
    public var plan: Bool
    public var iconColor: String?
    public var iconUrl: String
    public var prompt: String
    public var effort: String
    public var cwd: String?

    public init(name: String = "", job: String = "", machine: String = "", harness: String = "codex", model: String = "",
                mode: String = "full-access", plan: Bool = false, iconUrl: String = "", iconColor: String? = nil, prompt: String = "", effort: String = "", cwd: String? = nil) {
        self.name = name
        self.job = job
        self.machine = machine
        self.harness = harness
        self.model = model
        self.mode = mode
        self.plan = plan
        self.iconUrl = iconUrl
        self.iconColor = iconColor
        self.prompt = prompt
        self.effort = effort
        self.cwd = cwd
    }

    /// Earlier hosts return only the definition; their session watch carries the run settings.
    public init(definition: AgentProfile, session: Session, machine: String) {
        self.init(name: definition.name ?? "", job: definition.job ?? "", machine: machine,
                  harness: (definition.harness ?? session.harness).rawValue,
                  model: (definition.mode != nil ? definition.model : session.model) ?? "",
                  mode: (definition.mode ?? session.mode).rawValue, plan: definition.plan ?? session.plan,
                  iconUrl: definition.iconUrl ?? "", iconColor: definition.iconColor, prompt: definition.prompt, effort: session.effort ?? "", cwd: definition.cwd)
    }

    /// The standing prompt is sent byte for byte.
    public var trimmed: AgentProfileForm {
        var form = self
        form.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        form.job = job.trimmingCharacters(in: .whitespacesAndNewlines)
        form.model = model.trimmingCharacters(in: .whitespacesAndNewlines)
        form.iconUrl = iconUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        return form
    }

    public var complete: Bool {
        let t = trimmed
        return !machine.isEmpty && !t.name.isEmpty && !t.job.isEmpty && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    public var iconUrlValid: Bool {
        let url = trimmed.iconUrl
        return url.isEmpty || url.range(of: "^https?://.+", options: [.regularExpression, .caseInsensitive]) != nil
    }

    public func params(id: String, revision: String?) -> AgentProfile {
        AgentProfile(id: id, prompt: prompt, name: name, job: job, iconUrl: iconUrl, iconColor: iconColor, harness: Harness(rawValue: harness),
                     revision: revision, mode: SessionMode(rawValue: mode), plan: plan, model: model, cwd: cwd)
    }

    /// Older machines ignore the run settings on save; any difference goes as one session.configure.
    public static func configure(saved: Session, sent: AgentProfileForm, effort: String?) -> [String: JSONValue] {
        var args: [String: JSONValue] = [:]
        if saved.mode.rawValue != sent.mode || saved.plan != sent.plan || (saved.model ?? "") != sent.model {
            args = ["mode": .string(sent.mode), "plan": .bool(sent.plan), "model": .string(sent.model)]
        }
        if let effort, effort != (saved.effort ?? "") { args["effort"] = .string(effort) }
        return args
    }
}
