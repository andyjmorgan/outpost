#if DEBUG
import OutpostTransport
import SwiftUI

/// Debug-only: Preferences on fixed data, for states that are hard to reach against a real account.
struct PreferencesGallery: View {
    let app: AppModel
    @State private var selected = Case.refused
    @Environment(\.op) private var c

    enum Case: String, CaseIterable, Identifiable {
        case refused = "Save refused"
        case steer = "Read and steer"
        case readOnly = "Read only"
        case checking = "Checking"
        case loading = "Loading machines"
        case empty = "No machines"
        case failed = "Machines failed"
        case alternate = "Other values"

        var id: String { rawValue }
    }

    @State private var query = ""

    var body: some View {
        VStack(spacing: 0) {
            Menu {
                Picker("State", selection: $selected) {
                    ForEach(Case.allCases) { Text($0.rawValue).tag($0) }
                }
            } label: {
                HStack(spacing: 4) {
                    Text(selected.rawValue).opFont(.calloutMedium)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                }
                .foregroundStyle(c.foreground)
                .frame(maxWidth: .infinity, minHeight: 36)
            }
            Rectangle().fill(c.border).frame(height: 1)
            GalleryCase(app: app, selected: selected).id(selected)
        }
        .background(c.background)
        .navigationTitle("Preferences gallery")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Find a control")
        .searchSuggestions {
            ForEach(matches) { found in
                Button(found.rawValue) { selected = found; query = "" }
            }
        }
        .onSubmit(of: .search) { if let first = matches.first { selected = first; query = "" } }
    }

    private var matches: [Case] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return [] }
        return Case.allCases.filter { c in words.allSatisfy { c.rawValue.lowercased().contains($0) } }
    }
}

private struct GalleryCase: View {
    let app: AppModel
    let selected: PreferencesGallery.Case
    @State private var preferences: AccountPreferences
    @State private var mcp: MCPAccess

    init(app: AppModel, selected: PreferencesGallery.Case) {
        self.app = app
        self.selected = selected
        let preferences = Self.preferences(selected)
        _preferences = State(initialValue: preferences)
        _mcp = State(initialValue: MCPAccess(preferences: preferences, backend: Self.machines(selected)))
    }

    var body: some View {
        PreferencesContent(preferences: preferences, mcp: mcp, toasts: app.toasts,
                           loadShapes: selected == .alternate ? { Self.shapes } : nil) { EmptyView() }
    }

    private static func preferences(_ selected: PreferencesGallery.Case) -> AccountPreferences {
        var doc: [String: JSONValue] = ["defaultMode": "full-access", "followUp": "steer", "mcp": false, "mcpSteer": false,
                                        "quiet": true, "shapeTelemetry": false, "workPhrases": true]
        switch selected {
        case .steer, .checking: doc["mcp"] = true; doc["mcpSteer"] = true
        case .readOnly, .refused: doc["mcp"] = true
        case .alternate:
            doc.merge(["defaultMode": "ask", "defaultHarness": "lowest-usage", "followUp": "queue", "quiet": false,
                       "workPhrases": false, "shapeTelemetry": true, "palette": "outpost"]) { $1 }
        case .loading, .empty, .failed: break
        }
        let refuses = selected == .refused
        let stored = doc
        return AccountPreferences(backend: .init(
            load: { stored },
            save: { patch in
                try await Task.sleep(for: .milliseconds(400))
                if refuses { throw Refusal(message: "storage error") }
                return stored.merging(patch) { $1 }
            }), values: doc, cached: false)
    }

    private static func machines(_ selected: PreferencesGallery.Case) -> MCPAccess.Backend {
        let hosts: [RelayHost] = [
            host("studio", "Studio", online: true), host("laptop", "Laptop", online: false),
            host("old", "Old box", online: true), host("cloud", "Cloud runner", online: true),
            host("locked", "Shared box", online: true),
        ]
        return MCPAccess.Backend(
            hosts: {
                switch selected {
                case .loading: try await Task.sleep(for: .seconds(3600)); return []
                case .empty: return []
                case .failed: throw Refusal(message: "the relay is restarting")
                case .refused, .readOnly: return [hosts[0]]
                default: return hosts
                }
            },
            apply: { hostId, want in
                if selected == .checking, hostId == "studio" { try await Task.sleep(for: .seconds(3600)) }
                try await Task.sleep(for: .milliseconds(300))
                switch hostId {
                case "old": throw RpcError.fixture("Method not found")
                case "locked": throw RpcError.fixture("This machine refused: not allowed")
                case "cloud": return McpState(enabled: false, steer: false, revision: 0, configured: false)
                default:
                    return McpState(enabled: want?.enabled ?? false, steer: want?.steer ?? false, revision: want?.revision ?? 0,
                                    configured: true)
                }
            })
    }

    private static func host(_ id: String, _ name: String, online: Bool) -> RelayHost {
        let json = #"{"hostId":"\#(id)","name":"\#(name)","enrolledAt":"2026-11-01T00:00:00Z","online":\#(online)}"#
        return try! JSONDecoder().decode(RelayHost.self, from: Data(json.utf8))
    }

    private static let shapes = [
        ReportedShape(id: "1", where: "claude · stream_event", shape: ["type": "string", "event": ["delta": ["kind": "string"]]]),
        ReportedShape(id: "2", where: "codex · item/reasoning", shape: ["id": "string", "summary": ["string"]]),
    ]
}

private struct Refusal: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

private extension RpcError {
    static func fixture(_ message: String) -> RpcError { RpcError(code: -32601, message: message) }
}
#endif
