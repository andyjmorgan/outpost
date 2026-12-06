import OutpostModel
import OutpostWire
import SwiftUI

extension SessionBackgroundTask: @retroactive Identifiable {}

/// One background command: what ran, how it ended, and the output the machine kept.
struct TaskDetail: View {
    let task: SessionBackgroundTask
    let model: SessionScreenModel
    var ended: Date?
    @State private var output: String?
    @State private var truncated = false
    @State private var status: BackgroundTaskStatus?
    @State private var failed = false
    @State private var stopping = false
    @Environment(\.op) private var c

    private var current: BackgroundTaskStatus? { status ?? task.status }
    private var running: Bool { current == .running || (current == nil && ended == nil) }
    private var text: String { TerminalText.clean(output ?? task.output ?? "") }

    var body: some View {
        List {
            Section {
                if let command = task.command { row("Command", command, mono: true) }
                if let cwd = task.cwd { row("Folder", cwd, mono: true) }
                row("Status", Self.word(current, ended: ended != nil), tint: current == .failed ? c.danger : nil)
                if let start = task.startedAt.flatMap(Timestamp.parse) {
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        let end = task.endedAt.flatMap(Timestamp.parse) ?? ended ?? (running ? context.date : nil)
                        row(running ? "Running for" : "Ran for",
                            end.map { RunSummary.clock($0.timeIntervalSince(start) * 1000) } ?? "—", mono: true)
                    }
                }
                if let code = task.exitCode { row("Exit code", String(code), mono: true, tint: code == 0 ? nil : c.danger) }
            }
            .listRowBackground(c.card)
            Section {
                if text.isEmpty {
                    Text(failed ? "This machine no longer keeps its output." : output == nil ? "Loading…" : "No output yet.")
                        .opFont(.footnote).foregroundStyle(c.mutedForeground)
                } else {
                    Text(text).opFont(.monoSmall).foregroundStyle(c.foreground).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            } header: {
                Text("Output")
            } footer: {
                if truncated { Text("Earlier output wasn't kept.") }
            }
            .listRowBackground(c.card)
        }
        .scrollContentBackground(.hidden)
        .background(c.background)
        .defaultScrollAnchor(.bottom)
        .navigationTitle(task.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .bottomBar) {
                Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
                    .disabled(text.isEmpty)
                ShareLink(item: text, preview: SharePreview(task.title)) { Label("Share", systemImage: "square.and.arrow.up") }
                    .disabled(text.isEmpty)
                Spacer()
                if running, task.canStop ?? true, model.canSteer {
                    if stopping {
                        ProgressView()
                    } else {
                        Button("Stop", role: .destructive) {
                            stopping = true
                            Task { await model.stopTask(task.id); stopping = false }
                        }
                        .tint(c.danger)
                    }
                }
            }
        }
        .task { await follow() }
    }

    private func follow() async {
        while !Task.isCancelled {
            do {
                let kept = try await model.taskOutput(task.id)
                output = kept.text
                truncated = kept.truncated
                status = kept.status
                if kept.status != .running { return }
            } catch {
                guard !(error is CancellationError) else { return }
                failed = true
                return
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    private func row(_ label: String, _ value: String, mono: Bool = false, tint: Color? = nil) -> some View {
        LabeledContent {
            Text(value).opFont(mono ? .monoSmall : .footnote).foregroundStyle(tint ?? c.foreground)
                .multilineTextAlignment(.trailing).textSelection(.enabled)
        } label: {
            Text(label).opFont(.footnote).foregroundStyle(c.mutedForeground)
        }
    }

    static func word(_ status: BackgroundTaskStatus?, ended: Bool) -> String {
        switch status {
        case .running: "Running"
        case .completed: "Done"
        case .failed: "Failed"
        case .stopped: "Stopped"
        case .unknown, .unrecognized: "Outcome unknown"
        case nil: ended ? "Outcome unknown" : "Running"
        }
    }
}
